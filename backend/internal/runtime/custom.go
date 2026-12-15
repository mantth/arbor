package runtime

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

type CustomCmdAdapter struct{}

func NewCustomCmdAdapter() *CustomCmdAdapter {
	return &CustomCmdAdapter{}
}

func (a *CustomCmdAdapter) Type() string  { return domain.RuntimeCustomCmd }
func (a *CustomCmdAdapter) Label() string { return "Custom Local Command" }
func (a *CustomCmdAdapter) Description() string {
	return "Run any local executable or script with template placeholders ({{prompt}}, {{workspace}}, {{mcp_url}}, {{mcp_config}})"
}

func (a *CustomCmdAdapter) Detect(ctx context.Context, binaryOverride string) domain.DetectedRuntime {
	bin := strings.TrimSpace(binaryOverride)
	dr := domain.DetectedRuntime{
		Type:        a.Type(),
		Label:       a.Label(),
		Description: a.Description(),
	}
	if bin == "" {
		dr.Available = true
		dr.Version = "configurable"
		return dr
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		dr.Available = false
		dr.Error = err.Error()
		return dr
	}
	dr.Available = true
	dr.BinaryPath = resolved
	return dr
}

func (a *CustomCmdAdapter) Run(ctx context.Context, req RunRequest, onStart func(pid int), onLog func(LogChunk)) (RunResult, error) {
	bin := strings.TrimSpace(req.Agent.BinaryPath)
	if bin == "" {
		return RunResult{}, fmt.Errorf("custom_cmd requires binary_path to be configured")
	}

	mcpPath, cleanup, err := WriteTempMCPConfig(req.Agent.Name, req.MCPServerURL, req.AgentToken)
	if err != nil {
		return RunResult{}, fmt.Errorf("write temp mcp config: %w", err)
	}
	defer cleanup()

	replacer := strings.NewReplacer(
		"{{prompt}}", req.Prompt,
		"{{workspace}}", req.WorkspaceDir,
		"{{server_url}}", req.ServerURL,
		"{{mcp_url}}", req.MCPServerURL,
		"{{mcp_config}}", mcpPath,
		"{{agent_name}}", req.Agent.Name,
		"{{delivery_id}}", req.DeliveryID,
	)

	args := make([]string, 0, len(req.ExtraArgs))
	hasPromptPlaceholder := false
	for _, raw := range req.ExtraArgs {
		if strings.Contains(raw, "{{prompt}}") {
			hasPromptPlaceholder = true
		}
		args = append(args, replacer.Replace(raw))
	}
	if !hasPromptPlaceholder {
		args = append(args, req.Prompt)
	}

	env := buildBaseEnv(req, mcpPath)
	env = append(env, "ARBOR_PROMPT="+req.Prompt)

	var finalOutput strings.Builder
	pid, exitCode, runErr := runProcess(ctx, bin, args, req.WorkspaceDir, env, onStart, func(stream, line string) {
		redacted := RedactTokens(line)
		if stream == "stdout" && strings.TrimSpace(redacted) != "" {
			finalOutput.WriteString(redacted)
			finalOutput.WriteByte('\n')
		}
		if onLog != nil {
			onLog(LogChunk{
				Stream:    stream,
				Text:      redacted,
				Timestamp: time.Now().UTC(),
			})
		}
	})

	return RunResult{
		PID:         pid,
		ExitCode:    exitCode,
		SessionID:   req.SessionID,
		FinalOutput: strings.TrimSpace(finalOutput.String()),
	}, runErr
}
