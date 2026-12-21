package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/arbor/backend/internal/domain"
)

func TestResolveACPClientProfile(t *testing.T) {
	p1 := ResolveACPClientProfile("/usr/local/bin/claude-code-acp", nil, nil)
	if p1.ID() != ACPClientIDClaudeCode || !p1.Capabilities().SupportsInteractiveChat {
		t.Fatalf("expected claude-code-acp profile for binary path, got %+v", p1.Capabilities())
	}

	p2 := ResolveACPClientProfile("npx", []string{"-y", "@zed-industries/claude-code-acp"}, nil)
	if p2.ID() != ACPClientIDClaudeCode {
		t.Fatalf("expected claude-code-acp profile for npx args, got %s", p2.ID())
	}

	p3 := ResolveACPClientProfile("/usr/bin/custom-wrapper", nil, &acp.Implementation{Name: "claude-agent-acp"})
	if p3.ID() != ACPClientIDClaudeCode {
		t.Fatalf("expected claude-code-acp profile for agentInfo, got %s", p3.ID())
	}

	p4 := ResolveACPClientProfile("gemini", []string{"--acp"}, &acp.Implementation{Name: "gemini-cli"})
	if p4.ID() != "generic" || !p4.Capabilities().SupportsInteractiveChat || len(p4.DefaultModes()) != 0 {
		t.Fatalf("expected generic fallback with interactive chat support for non-claude client, got %+v", p4.Capabilities())
	}
}

func TestClaudeCodeACPProfileNormalizeToolAndPermission(t *testing.T) {
	prof := NewClaudeCodeACPProfile()

	// 1. Standard ACP v1 diff content block + locations
	line := 18
	oldStr := "fmt.Println(\"old\")\n"
	chunks, delta := prof.NormalizeSessionUpdate(acp.SessionUpdate{
		SessionUpdate: acp.SessionUpdateToolCallUpdate,
		ToolCallID:    "tc_1",
		Title:         "Edit main.go",
		Kind:          "edit",
		Status:        "completed",
		Locations:     []acp.ToolCallLocation{{Path: "/repo/main.go", Line: &line}},
		ToolContent: []acp.ToolCallContent{
			{Type: "diff", Path: "/repo/main.go", OldText: &oldStr, NewText: "fmt.Println(\"new\")\n"},
			{Type: "content", Content: &acp.ContentBlock{Type: "text", Text: "Updated main.go"}},
		},
	})
	if delta != "" || len(chunks) != 1 {
		t.Fatalf("expected 1 tool chunk, got %d (delta=%q)", len(chunks), delta)
	}
	diffs, ok := chunks[0].Meta["diffs"].([]domain.ACPDiffBlock)
	if !ok || len(diffs) != 1 || diffs[0].Path != "/repo/main.go" || diffs[0].OldText != oldStr {
		t.Fatalf("unexpected extracted diffs: %#v", chunks[0].Meta["diffs"])
	}
	if chunks[0].Meta["content_text"] != "Updated main.go" {
		t.Fatalf("unexpected content_text: %#v", chunks[0].Meta["content_text"])
	}

	// 2. Fallback extraction from Claude Code Edit rawInput during pending tool call
	rawEdit, _ := json.Marshal(map[string]any{
		"file_path":  "/repo/app.ts",
		"old_string": "const a = 1;",
		"new_string": "const a = 2;",
	})
	editChunks, _ := prof.NormalizeSessionUpdate(acp.SessionUpdate{
		SessionUpdate: acp.SessionUpdateToolCall,
		ToolCallID:    "tc_2",
		Title:         "Edit",
		Status:        "pending",
		RawInput:      rawEdit,
	})
	if len(editChunks) != 1 {
		t.Fatalf("expected 1 chunk for Edit fallback")
	}
	if editChunks[0].Meta["tool_kind"] != "edit" {
		t.Fatalf("expected normalized tool_kind=edit, got %#v", editChunks[0].Meta["tool_kind"])
	}
	fbDiffs, ok := editChunks[0].Meta["diffs"].([]domain.ACPDiffBlock)
	if !ok || len(fbDiffs) != 1 || fbDiffs[0].Path != "/repo/app.ts" || fbDiffs[0].NewText != "const a = 2;" {
		t.Fatalf("unexpected fallback diffs: %#v", editChunks[0].Meta["diffs"])
	}

	// 3. Permission prompt normalization for Bash command
	rawBash, _ := json.Marshal(map[string]any{
		"command":     "go test ./...",
		"description": "Run backend tests",
	})
	perm := prof.NormalizePermission(acp.RequestPermissionRequest{
		SessionID: "sess_1",
		ToolCall: acp.PermissionToolCall{
			ToolCallID: "tc_bash",
			Title:      "Bash",
			RawInput:   rawBash,
		},
		Options: []acp.PermissionOption{
			{OptionID: "allow_once", Name: "Allow once", Kind: acp.PermissionAllowOnce},
			{OptionID: "reject_once", Name: "Reject", Kind: acp.PermissionRejectOnce},
		},
	})
	if perm.ToolKind != "execute" || perm.Command != "go test ./..." || len(perm.Options) != 2 {
		t.Fatalf("unexpected normalized permission prompt: %+v", perm)
	}
}

func TestACPAdapterInteractivePermissionHandler(t *testing.T) {
	// Verify MatchAgentACPProfile identifies claude-code-acp agents cleanly.
	claudeAgent := domain.Agent{
		ID:          "agt_claude",
		Name:        "claude-dev",
		RuntimeType: domain.RuntimeACP,
		BinaryPath:  "claude-code-acp",
	}
	info := MatchAgentACPProfile(claudeAgent)
	if info.ID != ACPClientIDClaudeCode || !info.SupportsInteractiveChat || !info.SupportsPermissions {
		t.Fatalf("unexpected agent ACP profile info: %+v", info)
	}

	adapter := NewACPAdapter()
	defer adapter.Close()

	state := adapter.GetSessionState(claudeAgent, "dm:dms_1", "")
	if state.Profile.ID != ACPClientIDClaudeCode {
		t.Fatalf("expected claude-code-acp state profile, got %+v", state)
	}
	if len(state.AvailableModes) < 4 || state.CurrentModeID != "default" {
		t.Fatalf("expected claude-code-acp default modes on cold start, got %+v", state)
	}
	applied, nextState, err := adapter.SetSessionMode(context.Background(), claudeAgent, "dm:dms_1", "acceptEdits")
	if err != nil {
		t.Fatalf("expected cold-start SetSessionMode to succeed without error, got: %v", err)
	}
	if applied || nextState.CurrentModeID != "acceptEdits" {
		t.Fatalf("expected applied=false and CurrentModeID=acceptEdits on cold start, got applied=%v state=%+v", applied, nextState)
	}
}

const mockClaudeACPAgentPy = `
import json, sys

current_mode = "default"
available_modes = [
    {"id": "default", "name": "Default"},
    {"id": "acceptEdits", "name": "Accept Edits"},
    {"id": "plan", "name": "Plan"},
    {"id": "dontAsk", "name": "Don't Ask"},
    {"id": "bypassPermissions", "name": "Bypass Permissions"},
]
last_system_prompt = ""

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    params = msg.get("params") or {}

    if method == "initialize":
        print(json.dumps({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "protocolVersion": 1,
                "agentInfo": {"name": "claude-code-acp", "version": "1.0.0"},
                "agentCapabilities": {
                    "loadSession": False,
                    "mcpCapabilities": {"http": True},
                    "sessionCapabilities": {"systemPrompt": True}
                }
            }
        }), flush=True)
    elif method == "session/new":
        sp = params.get("systemPrompt") or {}
        contents = sp.get("content") or []
        if contents and isinstance(contents[0], dict):
            last_system_prompt = contents[0].get("text", "")
        print(json.dumps({
            "jsonrpc": "2.0",
            "id": mid,
            "result": {
                "sessionId": "sess_claude_1",
                "modes": {
                    "currentModeId": current_mode,
                    "availableModes": available_modes,
                }
            }
        }), flush=True)
    elif method == "session/set_mode":
        current_mode = params.get("modeId", current_mode)
        print(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {}}), flush=True)
    elif method == "session/prompt":
        is_interactive_prompt = "interactive ACP chat view" in last_system_prompt
        print(json.dumps({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": params.get("sessionId"),
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": {
                        "type": "text",
                        "text": f"mode={current_mode} interactive_prompt={is_interactive_prompt}"
                    }
                }
            }
        }), flush=True)
        print(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}}), flush=True)
`

func TestACPAdapterNonInteractiveClaudeModeAndIsolation(t *testing.T) {
	adapter := NewACPAdapter()
	defer adapter.Close()

	ws := t.TempDir()
	agent := domain.Agent{
		ID:          "agt_claude_mode",
		TeamID:      "team_1",
		Name:        "claude-worker",
		Role:        domain.RoleDeveloper,
		RuntimeType: domain.RuntimeACP,
		BinaryPath:  acpMockAgentPython(),
	}
	baseReq := RunRequest{
		RunID:        "run_1",
		Agent:        agent,
		Prompt:       "hello",
		WorkspaceDir: ws,
		ServerURL:    "http://127.0.0.1:19999",
		MCPServerURL: "http://127.0.0.1:19999/mcp",
		AgentToken:   "at_test_token",
		SessionKey:   "dm:dms_1",
		ExtraArgs:    []string{"-u", "-c", mockClaudeACPAgentPy},
	}

	// 1. Interactive turn explicitly sets plan mode.
	interactiveReq := baseReq
	interactiveReq.Interactive = true
	interactiveReq.ACPMode = "plan"
	res1, err := adapter.Run(context.Background(), interactiveReq, nil, nil)
	if err != nil {
		t.Fatalf("interactive Run failed: %v", err)
	}
	if res1.FinalOutput != "mode=plan interactive_prompt=True" {
		t.Fatalf("unexpected interactive output: %q", res1.FinalOutput)
	}
	if st := adapter.GetSessionState(agent, "dm:dms_1", "plan"); st.CurrentModeID != "plan" {
		t.Fatalf("expected interactive session state mode=plan, got %+v", st)
	}

	// 2. Switching to normal chat on the same DM session must NOT reuse the
	// interactive session/prompt or keep plan mode; it switches to bypassPermissions.
	normalReq := baseReq
	normalReq.RunID = "run_2"
	normalReq.Interactive = false
	normalReq.ACPMode = ""
	res2, err := adapter.Run(context.Background(), normalReq, nil, nil)
	if err != nil {
		t.Fatalf("normal chat Run failed: %v", err)
	}
	if res2.FinalOutput != "mode=bypassPermissions interactive_prompt=False" {
		t.Fatalf("unexpected normal chat output: %q", res2.FinalOutput)
	}

	// 3. Querying interactive session state must not leak bypassPermissions from
	// the non-interactive warm session.
	if st := adapter.GetSessionState(agent, "dm:dms_1", "plan"); st.CurrentModeID != "plan" {
		t.Fatalf("expected persisted interactive mode=plan to remain intact, got %+v", st)
	}
}

