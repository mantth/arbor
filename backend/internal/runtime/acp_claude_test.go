package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/ateam/backend/internal/domain"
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
	if p4.ID() != "generic" || p4.Capabilities().SupportsInteractiveChat {
		t.Fatalf("expected generic fallback for non-claude client, got %+v", p4.Capabilities())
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
