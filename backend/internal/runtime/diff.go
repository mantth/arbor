package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

const (
	maxDiffFiles       = 500
	maxDiffPatchBytes  = 512 * 1024
	maxUntrackedRead   = 1024 * 1024
	maxUntrackedBinary = 8192
)

type diffWorkspace struct {
	root            string
	mainRoot        string
	branch          string
	baseRef         string
	worktreeEnabled bool
	worktreeExists  bool
}

type fileStats struct {
	additions int
	deletions int
	binary    bool
}

// GetAgentDiffSummary returns a git diff overview for an agent workspace.
// For worktree-isolated agents the comparison baseline is the merge base with
// the main workspace, so both committed branch work and uncommitted changes are
// included. Plain workspaces are compared against HEAD plus untracked files.
func GetAgentDiffSummary(ctx context.Context, agent domain.Agent) (domain.AgentDiffSummary, error) {
	summary := domain.AgentDiffSummary{
		AgentID:         agent.ID,
		AgentName:       agent.Name,
		WorkingDir:      agent.WorkingDir,
		WorktreeEnabled: agent.WorktreeEnabled,
		Files:           make([]domain.FileDiffFile, 0),
		GeneratedAt:     time.Now().UTC(),
	}
	ws, err := resolveDiffWorkspace(ctx, agent)
	if err != nil {
		return summary, err
	}
	summary.WorkspacePath = ws.root
	summary.RepoRoot = ws.mainRoot
	summary.Branch = ws.branch
	summary.BaseRef = ws.baseRef
	summary.WorktreeExists = ws.worktreeExists
	summary.IsGitRepo = true

	if ws.worktreeEnabled && !ws.worktreeExists {
		return summary, nil
	}

	files, additions, deletions, truncated, err := collectChangedFiles(ctx, ws)
	if err != nil {
		return summary, err
	}
	summary.Files = files
	summary.Additions = additions
	summary.Deletions = deletions
	summary.Truncated = truncated
	if ws.baseRef != "" && ws.baseRef != "HEAD" {
		if out, err := gitOutput(ctx, ws.root, "rev-list", "--count", ws.baseRef+"..HEAD"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil && n > 0 {
				summary.CommitsAhead = n
			}
		}
	}
	return summary, nil
}

// GetAgentFileDiff returns the unified patch for one changed file.
// Only paths that currently appear in the workspace diff are accepted.
func GetAgentFileDiff(ctx context.Context, agent domain.Agent, path string) (domain.AgentFileDiff, error) {
	result := domain.AgentFileDiff{Path: path}
	summary, err := GetAgentDiffSummary(ctx, agent)
	if err != nil {
		return result, err
	}
	var target *domain.FileDiffFile
	for i := range summary.Files {
		if summary.Files[i].Path == path {
			target = &summary.Files[i]
			break
		}
	}
	if target == nil {
		return result, fmt.Errorf("file %q is not part of the current workspace changes", path)
	}
	result.OldPath = target.OldPath
	result.Status = target.Status
	result.Additions = target.Additions
	result.Deletions = target.Deletions
	result.Binary = target.Binary

	if target.Status == "untracked" {
		patch, binary, additions, truncated := buildUntrackedPatch(ctx, summary.WorkspacePath, target.Path)
		result.Patch = patch
		result.Binary = binary
		result.Additions = additions
		result.Truncated = truncated
		return result, nil
	}

	args := []string{
		"diff", "--no-ext-diff", "--no-textconv", "--no-color",
		"--unified=3", summary.BaseRef,
	}
	if target.OldPath != "" && target.OldPath != target.Path {
		args = append(args, "--", target.OldPath, target.Path)
	} else {
		args = append(args, "--", target.Path)
	}
	out, err := gitOutputRaw(ctx, summary.WorkspacePath, args...)
	if err != nil {
		return result, err
	}
	patch := string(out)
	if strings.Contains(patch, "Binary files ") || strings.Contains(patch, "GIT binary patch") {
		result.Binary = true
	}
	if len(patch) > maxDiffPatchBytes {
		patch = patch[:maxDiffPatchBytes]
		if idx := strings.LastIndexByte(patch, '\n'); idx > 0 {
			patch = patch[:idx+1]
		}
		result.Truncated = true
	}
	result.Patch = patch
	return result, nil
}

func resolveDiffWorkspace(ctx context.Context, agent domain.Agent) (diffWorkspace, error) {
	ws := diffWorkspace{worktreeEnabled: agent.WorktreeEnabled}
	workingDir := strings.TrimSpace(agent.WorkingDir)
	if workingDir == "" {
		return ws, fmt.Errorf("agent %q has no working directory configured", agent.Name)
	}
	info, err := os.Stat(workingDir)
	if err != nil {
		return ws, fmt.Errorf("working directory is unavailable: %w", err)
	}
	if !info.IsDir() {
		return ws, fmt.Errorf("working directory is not a directory: %s", workingDir)
	}

	workspaceDir := workingDir
	if agent.WorktreeEnabled {
		mainRoot, err := gitRepoRoot(ctx, workingDir)
		if err != nil {
			return ws, fmt.Errorf("not a git repository: %w", err)
		}
		safeName := sanitizeServerKey(agent.Name)
		wtPath := filepath.Join(mainRoot, worktreeDirName, safeName)
		ws.mainRoot = mainRoot
		if _, err := os.Stat(filepath.Join(wtPath, ".git")); err != nil {
			ws.root = wtPath
			ws.branch = "arbor/" + safeName
			ws.worktreeExists = false
			return ws, nil
		}
		workspaceDir = wtPath
		ws.worktreeExists = true
	}

	root, err := gitRepoRoot(ctx, workspaceDir)
	if err != nil {
		return ws, fmt.Errorf("not a git repository: %w", err)
	}
	ws.root = root
	if ws.mainRoot == "" {
		ws.mainRoot = root
	}
	if branch, err := gitOutput(ctx, root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		ws.branch = branch
	}

	if _, err := gitOutput(ctx, root, "rev-parse", "--verify", "HEAD"); err == nil {
		ws.baseRef = "HEAD"
		if ws.worktreeExists && ws.mainRoot != root {
			if mainHead, err := gitOutput(ctx, ws.mainRoot, "rev-parse", "--verify", "HEAD"); err == nil && mainHead != "" {
				if mergeBase, err := gitOutput(ctx, root, "merge-base", "HEAD", mainHead); err == nil && mergeBase != "" {
					ws.baseRef = mergeBase
				}
			}
		}
	} else {
		emptyTree, err := emptyTreeHash(ctx, root)
		if err != nil {
			return ws, fmt.Errorf("resolve empty tree: %w", err)
		}
		ws.baseRef = emptyTree
	}
	return ws, nil
}

func collectChangedFiles(ctx context.Context, ws diffWorkspace) ([]domain.FileDiffFile, int, int, bool, error) {
	files := make([]domain.FileDiffFile, 0)
	seen := make(map[string]struct{})

	out, err := gitOutputRaw(ctx, ws.root, "diff", "--name-status", "-z", "--no-ext-diff", ws.baseRef)
	if err != nil {
		return nil, 0, 0, false, err
	}
	stats := collectNumstat(ctx, ws.root, ws.baseRef)
	files = append(files, parseNameStatus(out, stats)...)

	untrackedOut, err := gitOutputRaw(ctx, ws.root, "ls-files", "--others", "--exclude-standard", "-z")
	if err == nil {
		for _, path := range splitNUL(untrackedOut) {
			if path == "" {
				continue
			}
			additions, binary := inspectUntrackedFile(ws.root, path)
			files = append(files, domain.FileDiffFile{
				Path:      path,
				Status:    "untracked",
				Additions: additions,
				Binary:    binary,
			})
		}
	}

	unique := files[:0]
	for _, file := range files {
		if _, ok := seen[file.Path]; ok {
			continue
		}
		seen[file.Path] = struct{}{}
		unique = append(unique, file)
	}
	files = unique
	sort.SliceStable(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	totalAdditions, totalDeletions := 0, 0
	for _, file := range files {
		totalAdditions += file.Additions
		totalDeletions += file.Deletions
	}
	truncated := false
	if len(files) > maxDiffFiles {
		files = files[:maxDiffFiles]
		truncated = true
	}
	return files, totalAdditions, totalDeletions, truncated, nil
}

func parseNameStatus(out []byte, stats map[string]fileStats) []domain.FileDiffFile {
	tokens := splitNUL(out)
	files := make([]domain.FileDiffFile, 0, len(tokens)/2)
	for i := 0; i < len(tokens); {
		statusToken := tokens[i]
		i++
		if statusToken == "" {
			continue
		}
		letter := statusToken[0]
		if letter == 'R' || letter == 'C' {
			if i+1 >= len(tokens) {
				break
			}
			oldPath := tokens[i]
			newPath := tokens[i+1]
			i += 2
			file := domain.FileDiffFile{Path: newPath, OldPath: oldPath}
			if letter == 'R' {
				file.Status = "renamed"
			} else {
				file.Status = "copied"
			}
			applyFileStats(&file, stats)
			files = append(files, file)
			continue
		}
		if i >= len(tokens) {
			break
		}
		path := tokens[i]
		i++
		file := domain.FileDiffFile{Path: path, Status: statusFromLetter(letter)}
		applyFileStats(&file, stats)
		files = append(files, file)
	}
	return files
}

func statusFromLetter(letter byte) string {
	switch letter {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	case 'T':
		return "type_changed"
	case 'U':
		return "conflicted"
	default:
		return "modified"
	}
}

func collectNumstat(ctx context.Context, root, baseRef string) map[string]fileStats {
	out, err := gitOutputRaw(ctx, root, "diff", "--numstat", "-z", "--no-ext-diff", baseRef)
	if err != nil {
		return map[string]fileStats{}
	}
	stats := make(map[string]fileStats)
	tokens := splitNUL(out)
	for i := 0; i < len(tokens); {
		token := tokens[i]
		i++
		if token == "" {
			continue
		}
		parts := strings.SplitN(token, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		path := parts[2]
		if path == "" {
			if i+1 >= len(tokens) {
				break
			}
			i++ // old path
			path = tokens[i]
			i++
		}
		additions, addErr := strconv.Atoi(parts[0])
		deletions, delErr := strconv.Atoi(parts[1])
		st := fileStats{additions: additions, deletions: deletions}
		if addErr != nil || delErr != nil {
			st = fileStats{binary: true}
		}
		stats[path] = st
	}
	return stats
}

func applyFileStats(file *domain.FileDiffFile, stats map[string]fileStats) {
	st, ok := stats[file.Path]
	if !ok && file.OldPath != "" {
		st, ok = stats[file.OldPath]
	}
	if !ok {
		return
	}
	file.Additions = st.additions
	file.Deletions = st.deletions
	file.Binary = st.binary
}

func inspectUntrackedFile(root, path string) (int, bool) {
	fullPath := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(fullPath)
	if err != nil || info.IsDir() {
		return 0, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 1, false
	}
	file, err := os.Open(fullPath)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxUntrackedRead))
	if err != nil {
		return 0, false
	}
	if bytes.IndexByte(data[:minInt(len(data), maxUntrackedBinary)], 0) >= 0 {
		return 0, true
	}
	additions := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		additions++
	}
	return additions, false
}

func buildUntrackedPatch(ctx context.Context, root, path string) (string, bool, int, bool) {
	fullPath := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(fullPath)
	if err != nil || info.IsDir() {
		return "", false, 0, false
	}

	var data []byte
	var truncated bool
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(fullPath)
		if err != nil {
			return "", false, 0, false
		}
		data = []byte(target + "\n")
	} else {
		file, err := os.Open(fullPath)
		if err != nil {
			return "", false, 0, false
		}
		defer file.Close()
		data, err = io.ReadAll(io.LimitReader(file, maxUntrackedRead))
		if err != nil {
			return "", false, 0, false
		}
	}

	if bytes.IndexByte(data[:minInt(len(data), maxUntrackedBinary)], 0) >= 0 {
		return "", true, 0, false
	}
	additions := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		additions++
	}

	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", path, path)
	b.WriteString("new file mode 100644\n")
	b.WriteString("--- /dev/null\n")
	_, _ = fmt.Fprintf(&b, "+++ b/%s\n", path)
	_, _ = fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", additions)
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		b.WriteString("+")
		b.WriteString(line)
		b.WriteString("\n")
	}
	patch := b.String()
	if len(patch) > maxDiffPatchBytes {
		patch = patch[:maxDiffPatchBytes]
		if idx := strings.LastIndexByte(patch, '\n'); idx > 0 {
			patch = patch[:idx+1]
		}
		truncated = true
	}
	return patch, false, additions, truncated
}

func emptyTreeHash(ctx context.Context, root string) (string, error) {
	cmd := gitCommand(ctx, "-C", root, "hash-object", "-t", "tree", "--stdin")
	cmd.Stdin = strings.NewReader("")
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitOutputRaw(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitOutputRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-C", dir}, args...)
	cmd := gitCommand(ctx, fullArgs...)
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func gitEnv() []string {
	return append(os.Environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
}

func splitNUL(data []byte) []string {
	parts := bytes.Split(data, []byte{0})
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) > 0 {
			out = append(out, string(part))
		}
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
