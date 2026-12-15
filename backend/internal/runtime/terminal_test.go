package runtime

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

func TestTerminalManagerStartInputAndStop(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("posix shell probe is not portable to windows")
	}
	m := NewTerminalManager()
	defer m.Close()

	agent := domain.Agent{
		ID:          "agent_terminal_test",
		TeamID:      "team_terminal_test",
		Name:        "terminal-test",
		RuntimeType: domain.RuntimeCustomCmd,
		BinaryPath:  "/bin/sh",
	}
	status, err := m.Start(agent, 80, 24)
	if err != nil {
		t.Fatalf("start terminal: %v", err)
	}
	if !status.Running || status.PID <= 0 {
		t.Fatalf("expected running terminal status, got %+v", status)
	}

	_, events, cancel := m.Subscribe(agent.ID)
	defer cancel()

	if err := m.Write(agent.ID, []byte("echo ArborTerminalProbe\n")); err != nil {
		t.Fatalf("write terminal: %v", err)
	}

	deadline := time.After(5 * time.Second)
	found := false
	for !found {
		select {
		case ev := <-events:
			if ev.Type == "output" && strings.Contains(string(ev.Data), "ArborTerminalProbe") {
				found = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for terminal output")
		}
	}

	if err := m.Resize(agent.ID, 100, 30); err != nil {
		t.Fatalf("resize terminal: %v", err)
	}
	if got := m.Status(agent.ID); got.Cols != 100 || got.Rows != 30 {
		t.Fatalf("expected resized status 100x30, got %+v", got)
	}

	m.Stop(agent.ID)
	stopDeadline := time.Now().Add(5 * time.Second)
	for m.Status(agent.ID).Running && time.Now().Before(stopDeadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if m.Status(agent.ID).Running {
		t.Fatalf("terminal did not stop")
	}
}

func TestTerminalManagerSubmitPromptCustomCommand(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("posix shell probe is not portable to windows")
	}
	m := NewTerminalManager()
	m.idleCustom = 300 * time.Millisecond
	defer m.Close()

	agent := domain.Agent{
		ID:          "agent_terminal_submit",
		TeamID:      "team_terminal_test",
		Name:        "terminal-submit",
		RuntimeType: domain.RuntimeCustomCmd,
		BinaryPath:  "/bin/sh",
	}
	if _, err := m.Start(agent, 80, 24); err != nil {
		t.Fatalf("start terminal: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := m.SubmitPrompt(ctx, agent, "echo SUBMIT_PROBE", nil, nil)
	if err != nil {
		t.Fatalf("submit prompt: %v", err)
	}
	if !strings.Contains(res.FinalOutput, "SUBMIT_PROBE") {
		t.Fatalf("expected captured output to contain probe, got %q", res.FinalOutput)
	}
}

func TestTerminalManagerSubmitPromptCompletionMarker(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("posix shell probe is not portable to windows")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-agent.sh")
	body := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *ARBOR_DONE_*)
      suffix=$(printf '%s\n' "$line" | sed -n 's/.*` + "`" + `\([a-f0-9]\{10\}__\)` + "`" + `.*/\1/p')
      if [ -n "$suffix" ]; then
        printf '__ARBOR_DONE_%s\n' "$suffix"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake agent: %v", err)
	}

	m := NewTerminalManager()
	defer m.Close()
	agent := domain.Agent{
		ID:          "agent_terminal_marker",
		TeamID:      "team_terminal_test",
		Name:        "terminal-marker",
		RuntimeType: domain.RuntimeClaudeCode,
		BinaryPath:  script,
	}
	if _, err := m.Start(agent, 80, 24); err != nil {
		t.Fatalf("start terminal: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := m.SubmitPrompt(ctx, agent, "do the thing", nil, nil)
	if err != nil {
		t.Fatalf("submit prompt: %v", err)
	}
	if regexp.MustCompile(`(?m)^__ARBOR_DONE_[0-9a-f]{10}__$`).MatchString(res.FinalOutput) {
		t.Fatalf("completion marker leaked into final output: %q", res.FinalOutput)
	}
}

func TestTerminalManagerCustomTerminalCommandForACP(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("posix shell probe is not portable to windows")
	}
	m := NewTerminalManager()
	defer m.Close()

	agent := domain.Agent{
		ID:              "agent_terminal_custom",
		TeamID:          "team_terminal_test",
		Name:            "terminal-custom",
		RuntimeType:     domain.RuntimeACP,
		TerminalCommand: "printf 'CUSTOM_TERMINAL_PROBE\\n'; exec /bin/sh",
	}
	status, err := m.Start(agent, 80, 24)
	if err != nil {
		t.Fatalf("start terminal with custom command: %v", err)
	}
	if !status.Running || status.PID <= 0 {
		t.Fatalf("expected running terminal status, got %+v", status)
	}

	_, events, cancel := m.Subscribe(agent.ID)
	defer cancel()

	deadline := time.After(5 * time.Second)
	found := false
	for !found {
		select {
		case ev := <-events:
			if ev.Type == "output" && strings.Contains(string(ev.Data), "CUSTOM_TERMINAL_PROBE") {
				found = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for custom terminal command output")
		}
	}
}

func TestTerminalManagerRejectsUnsupportedRuntime(t *testing.T) {
	m := NewTerminalManager()
	defer m.Close()

	_, err := m.Start(domain.Agent{
		ID:          "agent_acp_test",
		TeamID:      "team_terminal_test",
		Name:        "acp-test",
		RuntimeType: domain.RuntimeACP,
	}, 80, 24)
	if err == nil {
		t.Fatal("expected unsupported runtime error")
	}
}
