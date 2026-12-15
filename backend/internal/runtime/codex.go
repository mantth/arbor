package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

type CodexAdapter struct{}

func NewCodexAdapter() *CodexAdapter {
	return &CodexAdapter{}
}

func (a *CodexAdapter) Type() string  { return domain.RuntimeCodex }
func (a *CodexAdapter) Label() string { return "OpenAI Codex CLI" }
func (a *CodexAdapter) Description() string {
	return "OpenAI Codex CLI (codex exec with JSON streaming and Arbor MCP/env injection)"
}

func (a *CodexAdapter) Detect(ctx context.Context, binaryOverride string) domain.DetectedRuntime {
	bin := strings.TrimSpace(binaryOverride)
	if bin == "" {
		bin = "codex"
	}
	resolved, version, err := detectBinaryVersion(ctx, bin, "--version")
	dr := domain.DetectedRuntime{
		Type:        a.Type(),
		Label:       a.Label(),
		Description: a.Description(),
		BinaryPath:  resolved,
		Version:     version,
	}
	if err != nil {
		dr.Available = false
		dr.Error = err.Error()
		return dr
	}
	dr.Available = true
	return dr
}

func (a *CodexAdapter) Run(ctx context.Context, req RunRequest, onStart func(pid int), onLog func(LogChunk)) (RunResult, error) {
	bin := strings.TrimSpace(req.Agent.BinaryPath)
	if bin == "" {
		bin = "codex"
	}

	mcpPath, cleanup, err := WriteTempMCPConfig(req.Agent.Name, req.MCPServerURL, req.AgentToken)
	if err != nil {
		return RunResult{}, fmt.Errorf("write temp mcp config: %w", err)
	}
	defer cleanup()

	args := []string{"exec", "--json"}
	if req.WorkspaceDir != "" {
		args = append(args, "-C", req.WorkspaceDir)
	}
	// Pass inline Codex MCP server override if MCPServerURL is available.
	if req.MCPServerURL != "" {
		serverKey := "arbor_" + strings.ReplaceAll(sanitizeServerKey(req.Agent.Name), "-", "_")
		args = append(args,
			"-c", fmt.Sprintf(`mcp_servers.%s.url="%s"`, serverKey, req.MCPServerURL),
			"-c", fmt.Sprintf(`mcp_servers.%s.bearer_token_env_var="ARBOR_TOKEN"`, serverKey),
		)
	}
	for _, extra := range req.ExtraArgs {
		if strings.TrimSpace(extra) != "" {
			args = append(args, extra)
		}
	}
	args = append(args, req.Prompt)

	env := buildBaseEnv(req, mcpPath)
	var (
		sessionID   = req.SessionID
		finalOutput strings.Builder
	)

	pid, exitCode, runErr := runProcess(ctx, bin, args, req.WorkspaceDir, env, onStart, func(stream, line string) {
		redacted := RedactTokens(line)
		displayLine := redacted

		if stream == "stdout" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(line), &parsed); err == nil {
				if tid, ok := parsed["thread_id"].(string); ok && tid != "" {
					sessionID = tid
				}
				if item, ok := parsed["item"].(map[string]any); ok {
					if txt, ok := item["text"].(string); ok && strings.TrimSpace(txt) != "" {
						finalOutput.WriteString(RedactTokens(txt))
						finalOutput.WriteByte('\n')
						displayLine = "[codex] " + RedactTokens(txt)
					}
				} else if msg, ok := parsed["message"].(string); ok && strings.TrimSpace(msg) != "" {
					finalOutput.WriteString(RedactTokens(msg))
					finalOutput.WriteByte('\n')
					displayLine = "[codex] " + RedactTokens(msg)
				}
			} else if strings.TrimSpace(redacted) != "" {
				finalOutput.WriteString(redacted)
				finalOutput.WriteByte('\n')
			}
		}

		if onLog != nil {
			onLog(LogChunk{
				Stream:    stream,
				Text:      displayLine,
				Timestamp: time.Now().UTC(),
			})
		}
	})

	return RunResult{
		PID:         pid,
		ExitCode:    exitCode,
		SessionID:   sessionID,
		FinalOutput: strings.TrimSpace(finalOutput.String()),
	}, runErr
}
