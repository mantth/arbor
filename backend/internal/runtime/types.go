package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

type RunRequest struct {
	RunID        string
	Agent        domain.Agent
	DeliveryID   string
	MessageID    string
	Prompt       string
	WorkspaceDir string
	ServerURL    string // e.g. http://127.0.0.1:18080
	MCPServerURL string // e.g. http://127.0.0.1:18080/mcp
	AgentToken   string
	SessionID    string
	SessionKey   string
	ExtraArgs    []string
	EnvOverrides map[string]string
	Interactive   bool
	ACPMode       string
	OnPermission  ACPPermissionHandler
	OnStateChange func(domain.ACPSessionState)
}

type LogChunk struct {
	Stream    string // stdout | stderr | system
	Kind      string // message | thought | tool | plan | system | stderr
	Text      string
	Meta      map[string]any
	Timestamp time.Time
}

type RunResult struct {
	PID         int
	ExitCode    int
	SessionID   string
	FinalOutput string
}

type Adapter interface {
	Type() string
	Label() string
	Description() string
	Detect(ctx context.Context, binaryOverride string) domain.DetectedRuntime
	Run(ctx context.Context, req RunRequest, onStart func(pid int), onLog func(LogChunk)) (RunResult, error)
}

var tokenRegexp = regexp.MustCompile(`at_[0-9a-fA-F]{16,}`)

// RedactTokens masks any Arbor agent token from log output.
func RedactTokens(s string) string {
	return tokenRegexp.ReplaceAllString(s, "at_***REDACTED***")
}

// RedactLogValue recursively redacts Arbor tokens from structured ACP metadata.
func RedactLogValue(v any) any {
	switch typed := v.(type) {
	case string:
		return RedactTokens(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = RedactLogValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, item := range typed {
			out[k] = RedactLogValue(item)
		}
		return out
	default:
		return v
	}
}

// RedactLogMeta returns a copy of structured metadata with Arbor tokens redacted.
func RedactLogMeta(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return nil
	}
	redacted, _ := RedactLogValue(meta).(map[string]any)
	return redacted
}

// WriteTempMCPConfig creates a 0600 temporary MCP config JSON file pointing to the local Arbor HTTP MCP endpoint.
func WriteTempMCPConfig(agentName, mcpURL, token string) (string, func(), error) {
	if mcpURL == "" {
		return "", func() {}, nil
	}
	serverKey := "arbor-" + sanitizeServerKey(agentName)
	cfg := map[string]any{
		"mcpServers": map[string]any{
			serverKey: map[string]any{
				"type": "http",
				"url":  mcpURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + token,
				},
			},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", func() {}, err
	}
	f, err := os.CreateTemp("", "arbor-mcp-*.json")
	if err != nil {
		return "", func() {}, err
	}
	path := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", func() {}, err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", func() {}, err
	}
	cleanup := func() {
		_ = os.Remove(path)
	}
	return path, cleanup, nil
}

func sanitizeServerKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "agent"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// SanitizeServerKey exposes the MCP server key normalization used by the
// built-in runtime adapters and access plugins.
func SanitizeServerKey(name string) string {
	return sanitizeServerKey(name)
}

func buildBaseEnv(req RunRequest, mcpConfigPath string) []string {
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}
	if req.ServerURL != "" {
		envMap["ARBOR_SERVER"] = req.ServerURL
	}
	if req.MCPServerURL != "" {
		envMap["ARBOR_MCP_URL"] = req.MCPServerURL
	}
	if req.AgentToken != "" {
		envMap["ARBOR_TOKEN"] = req.AgentToken
	}
	if mcpConfigPath != "" {
		envMap["ARBOR_MCP_CONFIG"] = mcpConfigPath
	}
	envMap["ARBOR_AGENT_NAME"] = req.Agent.Name
	envMap["ARBOR_AGENT_ID"] = req.Agent.ID
	envMap["ARBOR_TEAM_ID"] = req.Agent.TeamID
	if req.DeliveryID != "" {
		envMap["ARBOR_DELIVERY_ID"] = req.DeliveryID
	}
	for k, v := range req.EnvOverrides {
		if strings.TrimSpace(k) != "" {
			envMap[k] = v
		}
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

func detectBinaryVersion(ctx context.Context, binary string, versionArgs ...string) (string, string, error) {
	resolved, err := exec.LookPath(binary)
	if err != nil {
		return "", "", err
	}
	if len(versionArgs) == 0 {
		versionArgs = []string{"--version"}
	}
	vCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vCtx, resolved, versionArgs...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	ver := firstNonEmptyLine(string(out))
	if err != nil && ver == "" {
		return resolved, "", err
	}
	return resolved, ver, nil
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 120 {
				return line[:120]
			}
			return line
		}
	}
	return ""
}

// runProcess executes a command in its own process group, streaming stdout and stderr line-by-line.
func runProcess(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	env []string,
	onStart func(pid int),
	onLine func(stream, line string),
) (int, int, error) {
	cmd := exec.Command(binary, args...)
	if workDir != "" {
		if abs, err := filepath.Abs(workDir); err == nil {
			cmd.Dir = abs
		} else {
			cmd.Dir = workDir
		}
	}
	cmd.Env = env
	configureProcessGroup(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, -1, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return 0, -1, fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return 0, -1, fmt.Errorf("start %s: %w", binary, err)
	}
	pid := cmd.Process.Pid
	if onStart != nil {
		onStart(pid)
	}

	doneCh := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killProcessGroup(cmd)
		case <-doneCh:
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	readStream := func(stream string, r io.Reader) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if onLine != nil {
				onLine(stream, scanner.Text())
			}
		}
	}
	go readStream("stdout", stdoutPipe)
	go readStream("stderr", stderrPipe)

	wg.Wait()
	waitErr := cmd.Wait()
	close(doneCh)

	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
		if ctx.Err() != nil {
			return pid, exitCode, ctx.Err()
		}
		return pid, exitCode, waitErr
	}
	return pid, exitCode, nil
}
