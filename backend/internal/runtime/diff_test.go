package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/songsong/ateam/backend/internal/domain"
)

func runGitAt(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ATeamTest",
		"GIT_AUTHOR_EMAIL=test@ateam.local",
		"GIT_COMMITTER_NAME=ATeamTest",
		"GIT_COMMITTER_EMAIL=test@ateam.local",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
	}
}

func findDiffFile(files []domain.FileDiffFile, path string) *domain.FileDiffFile {
	for i := range files {
		if files[i].Path == path {
			return &files[i]
		}
	}
	return nil
}

func TestAgentDiffWorkingTreeAndUntracked(t *testing.T) {
	ctx := context.Background()
	repo := initTempGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# test\nmore\n"), 0o644); err != nil {
		t.Fatalf("modify README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatalf("write new.txt: %v", err)
	}

	agent := domain.Agent{ID: "agt_test", Name: "dev-agent", WorkingDir: repo}
	summary, err := GetAgentDiffSummary(ctx, agent)
	if err != nil {
		t.Fatalf("GetAgentDiffSummary: %v", err)
	}
	if !summary.IsGitRepo || summary.WorkspacePath == "" {
		t.Fatalf("expected git workspace, got %+v", summary)
	}
	readme := findDiffFile(summary.Files, "README.md")
	if readme == nil || readme.Status != "modified" || readme.Additions == 0 {
		t.Fatalf("expected modified README with stats, got %+v", readme)
	}
	newFile := findDiffFile(summary.Files, "new.txt")
	if newFile == nil || newFile.Status != "untracked" || newFile.Additions != 2 {
		t.Fatalf("expected untracked new.txt with 2 additions, got %+v", newFile)
	}

	readmeDiff, err := GetAgentFileDiff(ctx, agent, "README.md")
	if err != nil {
		t.Fatalf("README diff: %v", err)
	}
	if !strings.Contains(readmeDiff.Patch, "diff --git a/README.md b/README.md") || !strings.Contains(readmeDiff.Patch, "+more") {
		t.Fatalf("unexpected README patch:\n%s", readmeDiff.Patch)
	}
	newDiff, err := GetAgentFileDiff(ctx, agent, "new.txt")
	if err != nil {
		t.Fatalf("new.txt diff: %v", err)
	}
	if !strings.Contains(newDiff.Patch, "new file mode") || !strings.Contains(newDiff.Patch, "+hello") {
		t.Fatalf("unexpected untracked patch:\n%s", newDiff.Patch)
	}

	if _, err := GetAgentFileDiff(ctx, agent, "../outside.txt"); err == nil {
		t.Fatalf("expected path outside the change set to be rejected")
	}
}

func TestAgentDiffIncludesWorktreeCommits(t *testing.T) {
	ctx := context.Background()
	repo := initTempGitRepo(t)
	wtPath, _, err := EnsureWorktree(ctx, repo, "worktree-agent")
	if err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("# test\ncommitted change\n"), 0o644); err != nil {
		t.Fatalf("modify worktree README: %v", err)
	}
	runGitAt(t, wtPath, "add", "README.md")
	runGitAt(t, wtPath, "commit", "-m", "agent commit")
	if err := os.WriteFile(filepath.Join(wtPath, "pending.txt"), []byte("pending\n"), 0o644); err != nil {
		t.Fatalf("write pending.txt: %v", err)
	}

	agent := domain.Agent{
		ID:              "agt_wt",
		Name:            "worktree-agent",
		WorkingDir:      repo,
		WorktreeEnabled: true,
	}
	summary, err := GetAgentDiffSummary(ctx, agent)
	if err != nil {
		t.Fatalf("GetAgentDiffSummary: %v", err)
	}
	if !summary.WorktreeExists || summary.WorkspacePath != wtPath {
		t.Fatalf("expected worktree workspace %s, got %+v", wtPath, summary)
	}
	if summary.CommitsAhead != 1 {
		t.Fatalf("expected 1 commit ahead, got %d", summary.CommitsAhead)
	}
	readme := findDiffFile(summary.Files, "README.md")
	if readme == nil || readme.Status != "modified" {
		t.Fatalf("expected committed README change in diff, got %+v", readme)
	}
	pending := findDiffFile(summary.Files, "pending.txt")
	if pending == nil || pending.Status != "untracked" {
		t.Fatalf("expected uncommitted pending.txt in diff, got %+v", pending)
	}
	readmeDiff, err := GetAgentFileDiff(ctx, agent, "README.md")
	if err != nil {
		t.Fatalf("README diff: %v", err)
	}
	if !strings.Contains(readmeDiff.Patch, "+committed change") {
		t.Fatalf("expected committed change in patch:\n%s", readmeDiff.Patch)
	}
}

func TestAgentDiffPendingWorktreeDoesNotLeakMainChanges(t *testing.T) {
	ctx := context.Background()
	repo := initTempGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# test\nmain dirty\n"), 0o644); err != nil {
		t.Fatalf("modify main README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "main-only.txt"), []byte("main untracked\n"), 0o644); err != nil {
		t.Fatalf("write main-only.txt: %v", err)
	}

	agent := domain.Agent{
		ID:              "agt_wt_pending",
		Name:            "pending-agent",
		WorkingDir:      repo,
		WorktreeEnabled: true,
	}
	summary, err := GetAgentDiffSummary(ctx, agent)
	if err != nil {
		t.Fatalf("GetAgentDiffSummary: %v", err)
	}
	if !summary.IsGitRepo || !summary.WorktreeEnabled || summary.WorktreeExists {
		t.Fatalf("expected pending worktree summary, got %+v", summary)
	}
	wantPath := filepath.Join(repo, worktreeDirName, "pending-agent")
	if summary.WorkspacePath != wantPath {
		t.Fatalf("expected workspace path %q, got %q", wantPath, summary.WorkspacePath)
	}
	if summary.Branch != "ateam/pending-agent" {
		t.Fatalf("expected branch ateam/pending-agent, got %q", summary.Branch)
	}
	if len(summary.Files) != 0 || summary.Additions != 0 || summary.Deletions != 0 {
		t.Fatalf("expected no leaked main workspace changes, got %+v", summary)
	}
	if _, err := GetAgentFileDiff(ctx, agent, "README.md"); err == nil {
		t.Fatalf("expected main workspace file diff to be rejected when worktree does not exist")
	}
}
