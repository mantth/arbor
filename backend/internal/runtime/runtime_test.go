package runtime

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

func TestRedactTokens(t *testing.T) {
	in := "Authorization: Bearer at_0123456789abcdef0123456789abcdef done"
	got := RedactTokens(in)
	if strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("expected token to be redacted, got: %s", got)
	}
	if !strings.Contains(got, "at_***REDACTED***") {
		t.Fatalf("expected redaction marker, got: %s", got)
	}
}

func TestWriteTempMCPConfig(t *testing.T) {
	path, cleanup, err := WriteTempMCPConfig("Backend Agent", "http://127.0.0.1:18080/mcp", "at_abcdef1234567890abcdef")
	if err != nil {
		t.Fatalf("WriteTempMCPConfig failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat temp config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read temp config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal temp config: %v", err)
	}
	if _, ok := parsed["mcpServers"]; !ok {
		t.Fatalf("expected mcpServers key in %s", string(raw))
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected temp config to be removed after cleanup")
	}
}

func TestCustomCmdAdapterRunAndRedaction(t *testing.T) {
	adapter := NewCustomCmdAdapter()
	var (
		mu   sync.Mutex
		logs []string
	)
	req := RunRequest{
		RunID: "run_test1",
		Agent: domain.Agent{
			ID:         "agt_1",
			TeamID:     "team_1",
			Name:       "worker-1",
			BinaryPath: "/bin/sh",
		},
		DeliveryID:   "del_1",
		Prompt:       "hello world",
		ServerURL:    "http://127.0.0.1:19999",
		MCPServerURL: "http://127.0.0.1:19999/mcp",
		AgentToken:   "at_111122223333444455556666",
		ExtraArgs:    []string{"-c", `echo "prompt=$1 mcp=$ARBOR_MCP_URL tok=$ARBOR_TOKEN"`, "--", "{{prompt}}"},
	}

	res, err := adapter.Run(context.Background(), req, nil, func(c LogChunk) {
		mu.Lock()
		logs = append(logs, c.Text)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", res.ExitCode)
	}
	if !strings.Contains(res.FinalOutput, "prompt=hello world") {
		t.Fatalf("expected prompt in output, got: %s", res.FinalOutput)
	}
	if !strings.Contains(res.FinalOutput, "mcp=http://127.0.0.1:19999/mcp") {
		t.Fatalf("expected mcp url in output, got: %s", res.FinalOutput)
	}
	if strings.Contains(res.FinalOutput, "111122223333444455556666") {
		t.Fatalf("expected token to be redacted in output, got: %s", res.FinalOutput)
	}
}

func TestCustomCmdAdapterCancel(t *testing.T) {
	adapter := NewCustomCmdAdapter()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	req := RunRequest{
		RunID: "run_cancel",
		Agent: domain.Agent{
			ID:         "agt_1",
			TeamID:     "team_1",
			Name:       "sleeper",
			BinaryPath: "/bin/sh",
		},
		ExtraArgs: []string{"-c", "sleep 10"},
	}
	_, err := adapter.Run(ctx, req, nil, nil)
	if err == nil {
		t.Fatalf("expected context deadline/cancel error, got nil")
	}
}

func TestRegistryDetectAll(t *testing.T) {
	reg := NewRegistry()
	list := reg.DetectAll(context.Background())
	if len(list) != 4 {
		t.Fatalf("expected 4 registered runtimes (claude_code, codex, acp, custom_cmd), got %d", len(list))
	}
}

func TestRegistryEvictAgent(t *testing.T) {
	reg := NewRegistry()
	acp := NewACPAdapter()
	reg.Register(acp)

	acp.sessions["agt_test"] = &acpPooledSession{}
	reg.EvictAgent("agt_test")
	if _, ok := acp.sessions["agt_test"]; ok {
		t.Fatal("expected EvictAgent to remove the cached ACP session")
	}
}
