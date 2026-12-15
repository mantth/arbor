package runtime

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/arbor/backend/internal/domain"
)

const mockACPAgentPy = `
import json, sys

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    params = msg.get("params") or {}

    if method == "initialize":
        resp = {
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "protocolVersion": 1,
                "agentCapabilities": {
                    "loadSession": True,
                    "mcpCapabilities": {"http": True},
                    "sessionCapabilities": {"systemPrompt": True}
                }
            }
        }
        print(json.dumps(resp), flush=True)
    elif method == "session/new":
        mcps = params.get("mcpServers") or []
        has_mcp = len(mcps) == 1 and mcps[0].get("type") == "http" and mcps[0].get("url") == "http://127.0.0.1:19999/mcp"
        # emulate strict schema validation: required keys must be present even when empty
        if has_mcp and not (isinstance(mcps[0].get("headers"), list)):
            print(json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "Invalid params", "data": {"mcpServers": {"0": {"headers": {"_errors": ["expected array, received undefined"]}}}}}}), flush=True)
            continue
        sp = params.get("systemPrompt")
        # ACP v1: systemPrompt must be an object {mode, content[]} when present
        has_sp = bool(sp) and isinstance(sp, dict) and sp.get("mode") == "append" and isinstance(sp.get("content"), list) and any(c.get("type") == "text" for c in sp["content"])
        sid = "sess_acp_ok" if (has_mcp and has_sp) else "sess_acp_mismatch"
        print(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": sid}}), flush=True)
    elif method == "session/prompt":
        # 1. Stream a thought chunk
        print(json.dumps({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": params.get("sessionId"),
                "update": {
                    "sessionUpdate": "agent_thought_chunk",
                    "content": {"type": "text", "text": "analyzing task"}
                }
            }
        }), flush=True)
        # 2. Stream tool call + update with structured metadata
        print(json.dumps({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": params.get("sessionId"),
                "update": {
                    "sessionUpdate": "tool_call",
                    "toolCallId": "tool_1",
                    "title": "Run tests",
                    "kind": "execute",
                    "status": "pending",
                    "rawInput": {"command": "pytest -q"}
                }
            }
        }), flush=True)
        print(json.dumps({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": params.get("sessionId"),
                "update": {
                    "sessionUpdate": "tool_call_update",
                    "toolCallId": "tool_1",
                    "status": "completed",
                    "rawOutput": {"exit_code": 0}
                }
            }
        }), flush=True)
        # 3. Send a permission request and read client's response
        print(json.dumps({
            "jsonrpc": "2.0",
            "id": 99,
            "method": "session/request_permission",
            "params": {
                "toolCall": {"title": "Run tests"},
                "options": [
                    {"optionId": "opt_allow", "name": "Allow once", "kind": "allow_once"}
                ]
            }
        }), flush=True)
        perm_raw = sys.stdin.readline().strip()
        perm_resp = json.loads(perm_raw)
        approved = perm_resp.get("result", {}).get("outcome", {}).get("optionId") == "opt_allow"
        # 3. Stream agent message chunk
        prompt_text = (params.get("prompt") or [{}])[0].get("text", "")
        print(json.dumps({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": params.get("sessionId"),
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": {
                        "type": "text",
                        "text": f"ACP_OK approved={approved} prompt={prompt_text} tok=at_111122223333444455556666"
                    }
                }
            }
        }), flush=True)
        # 4. Complete prompt turn
        print(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}}), flush=True)
`

func TestACPAdapterFullProtocolFlow(t *testing.T) {
	adapter := NewACPAdapter()
	defer adapter.Close()
	var (
		mu      sync.Mutex
		entries []LogChunk
	)

	req := RunRequest{
		RunID: "run_acp_1",
		Agent: domain.Agent{
			ID:         "agt_acp",
			TeamID:     "team_1",
			Name:       "acp-worker",
			BinaryPath: acpMockAgentPython(),
		},
		DeliveryID:   "dlv_acp",
		Prompt:       "fix bug #42",
		WorkspaceDir: t.TempDir(),
		ServerURL:    "http://127.0.0.1:19999",
		MCPServerURL: "http://127.0.0.1:19999/mcp",
		AgentToken:   "at_111122223333444455556666",
		ExtraArgs:    []string{"-u", "-c", mockACPAgentPy},
	}

	res, err := adapter.Run(context.Background(), req, nil, func(c LogChunk) {
		mu.Lock()
		entries = append(entries, c)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("ACPAdapter.Run failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", res.ExitCode)
	}
	if res.SessionID != "sess_acp_ok" {
		t.Fatalf("expected sessionId sess_acp_ok (verifying mcpServers injection), got %q", res.SessionID)
	}
	if !strings.Contains(res.FinalOutput, "ACP_OK approved=True prompt=fix bug #42") {
		t.Fatalf("unexpected final output: %q", res.FinalOutput)
	}
	if strings.Contains(res.FinalOutput, "111122223333444455556666") {
		t.Fatalf("expected agent token to be redacted in final output: %q", res.FinalOutput)
	}

	joinedLogs := make([]string, 0, len(entries))
	thoughtSeen := false
	messageSeen := false
	toolInputSeen := false
	toolOutputSeen := false
	toolUpdates := 0
	for _, entry := range entries {
		joinedLogs = append(joinedLogs, entry.Text)
		if entry.Kind == domain.RunLogKindThought && strings.TrimSpace(entry.Text) == "analyzing task" {
			thoughtSeen = true
		}
		if entry.Kind == domain.RunLogKindMessage && strings.Contains(entry.Text, "ACP_OK") {
			messageSeen = true
		}
		if entry.Kind == domain.RunLogKindTool {
			toolUpdates++
			if entry.Text == "Run tests" && entry.Meta["tool_call_id"] == "tool_1" && entry.Meta["tool_kind"] == "execute" {
				if input, ok := entry.Meta["raw_input"].(map[string]any); ok && input["command"] == "pytest -q" {
					toolInputSeen = true
				}
			}
			if status, _ := entry.Meta["status"].(string); status == "completed" {
				if output, ok := entry.Meta["raw_output"].(map[string]any); ok && output["exit_code"] == float64(0) {
					toolOutputSeen = true
				}
			}
		}
	}
	if !thoughtSeen {
		t.Fatalf("expected structured thought chunk in logs, got: %+v", entries)
	}
	if !messageSeen {
		t.Fatalf("expected structured message chunk in logs, got: %+v", entries)
	}
	if !toolInputSeen || !toolOutputSeen || toolUpdates < 2 {
		t.Fatalf("expected structured tool call and update in logs, got: %+v", entries)
	}
	joined := strings.Join(joinedLogs, "\n")
	if !strings.Contains(joined, "ACP permission auto-approved") {
		t.Fatalf("expected permission approval log, got: %s", joined)
	}
	if !strings.Contains(joined, "stopReason=end_turn") {
		t.Fatalf("expected stopReason log, got: %s", joined)
	}

	// Second turn on the same agent must reuse the warm ACP subprocess (identical PID & sessionId).
	var logs2 []string
	req2 := req
	req2.RunID = "run_acp_2"
	req2.Prompt = "follow-up check #43"
	res2, err := adapter.Run(context.Background(), req2, nil, func(c LogChunk) {
		mu.Lock()
		logs2 = append(logs2, c.Text)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("ACPAdapter.Run (2nd turn) failed: %v", err)
	}
	if res2.PID != res.PID || res2.PID == 0 {
		t.Fatalf("expected warm ACP subprocess reuse with same PID (%d), got %d", res.PID, res2.PID)
	}
	if res2.SessionID != res.SessionID {
		t.Fatalf("expected same sessionId %q, got %q", res.SessionID, res2.SessionID)
	}
	if !strings.Contains(res2.FinalOutput, "prompt=follow-up check #43") || strings.Contains(res2.FinalOutput, "fix bug #42") {
		t.Fatalf("unexpected 2nd turn final output: %q", res2.FinalOutput)
	}
	if !strings.Contains(strings.Join(logs2, "\n"), "Reusing warm ACP session") {
		t.Fatalf("expected warm session reuse log, got: %v", logs2)
	}
}

func TestBuildACPMCPServersStdioFallback(t *testing.T) {
	// Use an interpreter that exists on every platform so the stdio fallback
	// path is exercised on Windows too (/bin/sh does not exist there).
	binary := "/bin/sh"
	if runtime.GOOS == "windows" {
		binary = os.Getenv("ComSpec")
		if binary == "" {
			binary = `C:\Windows\System32\cmd.exe`
		}
	}
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("skipping: shell binary %q not available", binary)
	}
	t.Setenv("ARBOR_CLI_BIN", binary)
	req := RunRequest{
		Agent:        domain.Agent{Name: "stdio-agent"},
		ServerURL:    "http://127.0.0.1:18080",
		MCPServerURL: "http://127.0.0.1:18080/mcp",
		AgentToken:   "at_111122223333444455556666",
	}
	servers := buildACPMCPServers(req, false)
	if len(servers) != 1 {
		t.Fatalf("expected 1 stdio MCP server, got %d", len(servers))
	}
	if servers[0].Type != "" {
		t.Fatalf("McpServerStdio must not include 'type' field per ACP v1 schema, got %q", servers[0].Type)
	}
	if servers[0].Command != binary {
		t.Fatalf("unexpected command: %v", servers[0].Command)
	}
	// Regression guard: go-acp < v0.1.2 serialized MCPServer with omitempty,
	// dropping required keys (args/env for stdio, headers for http) and causing
	// strict agents to reject session/new with -32602 Invalid params.
	verifyMCPServerRequiredKeys(t, servers[0])

	httpServers := buildACPMCPServers(req, true)
	if len(httpServers) != 1 {
		t.Fatalf("expected 1 http MCP server, got %d", len(httpServers))
	}
	verifyMCPServerRequiredKeys(t, httpServers[0])
}

// verifyMCPServerRequiredKeys asserts that the wire encoding of an MCP server
// entry always contains the keys required by the ACP v1 schema discriminated
// union, even when collections are empty: stdio needs name/command/args/env,
// http/sse needs type/name/url/headers.
func verifyMCPServerRequiredKeys(t *testing.T, server acp.MCPServer) {
	t.Helper()
	data, err := json.Marshal(server)
	if err != nil {
		t.Fatalf("failed to marshal MCPServer: %v", err)
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatalf("failed to unmarshal marshaled MCPServer: %v", err)
	}
	required := []string{"name"}
	if server.Type == "http" || server.Type == "sse" {
		required = append(required, "type", "url", "headers")
	} else {
		required = append(required, "command", "args", "env")
	}
	for _, key := range required {
		if _, ok := entry[key]; !ok {
			t.Fatalf("marshaled MCPServer %s is missing required key %q (wire: %s); strict agents reject this with -32602", server.Name, key, data)
		}
	}
}

// acpMockAgentPython returns a python interpreter binary available on this
// machine ("python3" on unix, "python" on Windows where python3 is usually
// only a Store alias stub).
func acpMockAgentPython() string {
	if runtime.GOOS == "windows" {
		return "python"
	}
	return "python3"
}
