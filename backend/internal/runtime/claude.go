package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

type ClaudeCodeAdapter struct{}

func NewClaudeCodeAdapter() *ClaudeCodeAdapter {
	return &ClaudeCodeAdapter{}
}

func (a *ClaudeCodeAdapter) Type() string  { return domain.RuntimeClaudeCode }
func (a *ClaudeCodeAdapter) Label() string { return "Claude Code CLI" }
func (a *ClaudeCodeAdapter) Description() string {
	return "Anthropic Claude Code CLI (headless stream-json with automatic MCP injection)"
}

func (a *ClaudeCodeAdapter) Detect(ctx context.Context, binaryOverride string) domain.DetectedRuntime {
	bin := strings.TrimSpace(binaryOverride)
	if bin == "" {
		bin = "claude"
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

func (a *ClaudeCodeAdapter) Run(ctx context.Context, req RunRequest, onStart func(pid int), onLog func(LogChunk)) (RunResult, error) {
	bin := strings.TrimSpace(req.Agent.BinaryPath)
	if bin == "" {
		bin = "claude"
	}

	mcpPath, cleanup, err := WriteTempMCPConfig(req.Agent.Name, req.MCPServerURL, req.AgentToken)
	if err != nil {
		return RunResult{}, fmt.Errorf("write temp mcp config: %w", err)
	}
	defer cleanup()

	args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--verbose"}
	if mcpPath != "" {
		args = append(args, "--mcp-config", mcpPath)
	}
	if strings.TrimSpace(req.SessionID) != "" {
		args = append(args, "--resume", strings.TrimSpace(req.SessionID))
	}
	for _, extra := range req.ExtraArgs {
		if strings.TrimSpace(extra) != "" {
			args = append(args, extra)
		}
	}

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
				if sid, ok := parsed["session_id"].(string); ok && sid != "" {
					sessionID = sid
				}
				if resStr, ok := parsed["result"].(string); ok && resStr != "" {
					finalOutput.Reset()
					finalOutput.WriteString(RedactTokens(resStr))
					displayLine = "[result] " + RedactTokens(resStr)
				} else if evType, _ := parsed["type"].(string); evType == "assistant" {
					if text := extractClaudeAssistantText(parsed); text != "" {
						finalOutput.WriteString(RedactTokens(text))
						finalOutput.WriteByte('\n')
						displayLine = "[assistant] " + RedactTokens(text)
					}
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

func extractClaudeAssistantText(parsed map[string]any) string {
	msg, ok := parsed["message"].(map[string]any)
	if !ok {
		return ""
	}
	content, ok := msg["content"].([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, item := range content {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == "text" {
			if txt, _ := m["text"].(string); strings.TrimSpace(txt) != "" {
				parts = append(parts, txt)
			}
		}
	}
	return strings.Join(parts, "\n")
}
