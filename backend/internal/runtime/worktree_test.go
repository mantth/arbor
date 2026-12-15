package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=ArborTest",
			"GIT_AUTHOR_EMAIL=test@arbor.local",
			"GIT_COMMITTER_NAME=ArborTest",
			"GIT_COMMITTER_EMAIL=test@arbor.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	return dir
}

func TestWorktreeLifecycle(t *testing.T) {
	ctx := context.Background()
	repoDir := initTempGitRepo(t)

	wtPath, branch, err := EnsureWorktree(ctx, repoDir, "backend-agent")
	if err != nil {
		t.Fatalf("EnsureWorktree failed: %v", err)
	}
	if branch != "arbor/backend-agent" {
		t.Fatalf("unexpected branch: %s", branch)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "README.md")); err != nil {
		t.Fatalf("expected README.md in worktree: %v", err)
	}

	// Verify idempotent reuse.
	wtPath2, branch2, err := EnsureWorktree(ctx, repoDir, "backend-agent")
	if err != nil {
		t.Fatalf("second EnsureWorktree failed: %v", err)
	}
	if wtPath2 != wtPath || branch2 != branch {
		t.Fatalf("expected identical worktree on reuse")
	}

	// Verify .arbor-worktrees/ does not dirty main repo status.
	statusOut, err := exec.Command("git", "-C", repoDir, "status", "--porcelain").Output()
	if err != nil {
		t.Fatalf("git status failed: %v", err)
	}
	if strings.TrimSpace(string(statusOut)) != "" {
		t.Fatalf("expected clean main repo status, got: %s", string(statusOut))
	}

	// Dirty a file inside worktree and verify GetWorktreeStatus reports DirtyFiles == 1.
	if err := os.WriteFile(filepath.Join(wtPath, "change.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write change.txt: %v", err)
	}
	st, err := GetWorktreeStatus(ctx, repoDir, "backend-agent")
	if err != nil {
		t.Fatalf("GetWorktreeStatus failed: %v", err)
	}
	if !st.Exists || st.DirtyFiles != 1 {
		t.Fatalf("expected Exists=true, DirtyFiles=1, got %+v", st)
	}

	// Remove worktree and verify cleanup.
	if err := RemoveWorktree(ctx, repoDir, "backend-agent"); err != nil {
		t.Fatalf("RemoveWorktree failed: %v", err)
	}
	stAfter, err := GetWorktreeStatus(ctx, repoDir, "backend-agent")
	if err != nil {
		t.Fatalf("GetWorktreeStatus after remove failed: %v", err)
	}
	if stAfter.Exists {
		t.Fatalf("expected worktree to be removed")
	}
}
