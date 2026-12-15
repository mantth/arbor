package runtime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/songsong/arbor/backend/internal/domain"
)

const worktreeDirName = ".arbor-worktrees"

// EnsureWorktree creates or reuses an isolated git worktree for the given agent inside repoDir.
func EnsureWorktree(ctx context.Context, repoDir, agentName string) (string, string, error) {
	repoRoot, err := gitRepoRoot(ctx, repoDir)
	if err != nil {
		return "", "", fmt.Errorf("not a git repository (%s): %w", repoDir, err)
	}

	safeName := sanitizeServerKey(agentName)
	wtRoot := filepath.Join(repoRoot, worktreeDirName)
	wtPath := filepath.Join(wtRoot, safeName)
	branch := "arbor/" + safeName

	// Ensure .arbor-worktrees/ is ignored locally via .git/info/exclude so the repo stays clean.
	_ = ensureGitExclude(ctx, repoRoot, worktreeDirName+"/")

	// Reuse if worktree directory already exists and has a .git marker.
	if _, err := os.Stat(filepath.Join(wtPath, ".git")); err == nil {
		return wtPath, branch, nil
	}

	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree parent dir: %w", err)
	}

	// Prune stale worktree metadata first.
	_ = gitCommand(ctx, "-C", repoRoot, "worktree", "prune").Run()

	// Check if branch already exists.
	branchExists := gitCommand(ctx, "-C", repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil

	var cmd *exec.Cmd
	if branchExists {
		cmd = gitCommand(ctx, "-C", repoRoot, "worktree", "add", wtPath, branch)
	} else {
		cmd = gitCommand(ctx, "-C", repoRoot, "worktree", "add", "-b", branch, wtPath, "HEAD")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("git worktree add failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return wtPath, branch, nil
}

// GetWorktreeStatus inspects the agent's isolated worktree if present.
func GetWorktreeStatus(ctx context.Context, repoDir, agentName string) (domain.WorktreeStatus, error) {
	if strings.TrimSpace(repoDir) == "" {
		return domain.WorktreeStatus{}, nil
	}
	repoRoot, err := gitRepoRoot(ctx, repoDir)
	if err != nil {
		return domain.WorktreeStatus{}, err
	}
	safeName := sanitizeServerKey(agentName)
	wtPath := filepath.Join(repoRoot, worktreeDirName, safeName)
	branch := "arbor/" + safeName
	st := domain.WorktreeStatus{
		RepoRoot:     repoRoot,
		WorktreePath: wtPath,
		Branch:       branch,
	}
	if _, err := os.Stat(filepath.Join(wtPath, ".git")); err != nil {
		return st, nil
	}
	st.Exists = true
	if out, err := gitCommand(ctx, "-C", wtPath, "status", "--porcelain").Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if strings.TrimSpace(line) != "" {
				st.DirtyFiles++
			}
		}
	}
	return st, nil
}

// RemoveWorktree removes the agent's isolated git worktree (preserving the git branch by default).
func RemoveWorktree(ctx context.Context, repoDir, agentName string) error {
	repoRoot, err := gitRepoRoot(ctx, repoDir)
	if err != nil {
		return err
	}
	safeName := sanitizeServerKey(agentName)
	wtPath := filepath.Join(repoRoot, worktreeDirName, safeName)
	if _, err := os.Stat(wtPath); os.IsNotExist(err) {
		return nil
	}
	cmd := gitCommand(ctx, "-C", repoRoot, "worktree", "remove", "--force", wtPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree remove failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	hideWindow(cmd)
	return cmd
}

func gitRepoRoot(ctx context.Context, dir string) (string, error) {
	cmd := gitCommand(ctx, "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func ensureGitExclude(ctx context.Context, repoRoot, pattern string) error {
	cmd := gitCommand(ctx, "-C", repoRoot, "rev-parse", "--git-path", "info/exclude")
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	excludePath := strings.TrimSpace(string(out))
	if !filepath.IsAbs(excludePath) {
		excludePath = filepath.Join(repoRoot, excludePath)
	}
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return err
	}
	existing, _ := os.ReadFile(excludePath)
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		_, _ = f.WriteString("\n")
	}
	_, err = f.WriteString(pattern + "\n")
	return err
}
