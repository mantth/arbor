package runtime

import (
	"path/filepath"
	"strings"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/arbor/backend/internal/domain"
)

const ACPClientIDClaudeCode = "claude-code-acp"

type claudeCodeACPProfile struct{}

// NewClaudeCodeACPProfile returns the ACP client profile tuned for
// claude-code-acp / claude-agent-acp (@zed-industries/claude-code-acp).
func NewClaudeCodeACPProfile() ACPClientProfile {
	return &claudeCodeACPProfile{}
}

func (p *claudeCodeACPProfile) ID() string    { return ACPClientIDClaudeCode }
func (p *claudeCodeACPProfile) Label() string { return "Claude Code ACP" }

func (p *claudeCodeACPProfile) Capabilities() domain.ACPClientProfileInfo {
	return domain.ACPClientProfileInfo{
		ID:                      p.ID(),
		Label:                   p.Label(),
		SupportsInteractiveChat: true,
		SupportsPermissions:     true,
		SupportsDiff:            true,
		SupportsModes:           true,
	}
}

func (p *claudeCodeACPProfile) DefaultModes() []domain.ACPSessionMode {
	return []domain.ACPSessionMode{
		{ID: "default", Name: "Default", Description: "Ask before edits and commands"},
		{ID: "acceptEdits", Name: "Accept Edits", Description: "Auto-approve file edits"},
		{ID: "plan", Name: "Plan", Description: "Read-only planning mode"},
		{ID: "dontAsk", Name: "Don't Ask", Description: "Deny unapproved tools without prompting"},
		{ID: "bypassPermissions", Name: "Bypass Permissions", Description: "Auto-approve all tool calls"},
	}
}

func (p *claudeCodeACPProfile) NonInteractiveMode() string {
	return "bypassPermissions"
}

func (p *claudeCodeACPProfile) Match(binaryPath string, extraArgs []string, agentInfo *acp.Implementation) bool {
	if isClaudeCodeACPIdentifier(binaryPath) {
		return true
	}
	for _, arg := range extraArgs {
		if isClaudeCodeACPIdentifier(arg) {
			return true
		}
	}
	if agentInfo != nil {
		if isClaudeCodeACPIdentifier(agentInfo.Name) || isClaudeCodeACPIdentifier(agentInfo.Title) {
			return true
		}
	}
	return false
}

func isClaudeCodeACPIdentifier(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(s))
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".cmd")
	base = strings.TrimSuffix(base, ".bat")
	if base == "claude-code-acp" || base == "claude-agent-acp" {
		return true
	}
	return strings.Contains(s, "claude-code-acp") || strings.Contains(s, "claude-agent-acp")
}

func (p *claudeCodeACPProfile) BuildSystemPrompt(req RunRequest, caps *acp.AgentCapabilities, interactive bool) any {
	return buildDefaultACPSystemPrompt(req, caps, interactive)
}

func (p *claudeCodeACPProfile) NormalizeSessionUpdate(u acp.SessionUpdate) ([]LogChunk, string) {
	return normalizeStandardACPSessionUpdate(u, p.enrichToolMeta)
}

func (p *claudeCodeACPProfile) NormalizePermission(req acp.RequestPermissionRequest) ACPPermissionPrompt {
	prompt := normalizeStandardACPPermission(req)
	inputMap := decodeJSONObjectMap(req.ToolCall.RawInput)
	prompt.ToolKind = normalizeClaudeToolKind(prompt.ToolKind, prompt.Title, inputMap)
	if len(prompt.Diffs) == 0 {
		prompt.Diffs = extractClaudeDiffsFromRawInput(prompt.Title, inputMap)
	}
	if len(prompt.Locations) == 0 {
		prompt.Locations = extractClaudeLocationsFromRawInput(inputMap)
	}
	if cmd := extractClaudeCommandFromRawInput(inputMap); cmd != "" {
		prompt.Command = cmd
	}
	if prompt.Title == "" {
		if prompt.Command != "" {
			prompt.Title = "Bash"
		} else if len(prompt.Diffs) > 0 && prompt.Diffs[0].Path != "" {
			prompt.Title = "Edit " + filepath.Base(prompt.Diffs[0].Path)
		} else {
			prompt.Title = "Tool Permission"
		}
	}
	return prompt
}

func (p *claudeCodeACPProfile) DefaultAutoApproveOption(req acp.RequestPermissionRequest) acp.RequestPermissionResponse {
	return defaultAutoApproveACPPermission(req)
}

func (p *claudeCodeACPProfile) enrichToolMeta(u acp.SessionUpdate, meta map[string]any) {
	inputMap := decodeJSONObjectMap(u.RawInput)
	title, _ := meta["title"].(string)
	toolKind, _ := meta["tool_kind"].(string)
	normalizedKind := normalizeClaudeToolKind(toolKind, title, inputMap)
	if normalizedKind != "" {
		meta["tool_kind"] = normalizedKind
	}

	if _, hasDiffs := meta["diffs"]; !hasDiffs {
		if diffs := extractClaudeDiffsFromRawInput(title, inputMap); len(diffs) > 0 {
			meta["diffs"] = diffs
		}
	}
	if _, hasLocs := meta["locations"]; !hasLocs {
		if locs := extractClaudeLocationsFromRawInput(inputMap); len(locs) > 0 {
			meta["locations"] = locs
		}
	}
	if cmd := extractClaudeCommandFromRawInput(inputMap); cmd != "" {
		meta["command"] = cmd
	}
	if desc := stringField(inputMap, "description"); desc != "" {
		meta["command_description"] = desc
	}
}

func normalizeClaudeToolKind(kind, title string, input map[string]any) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k != "" && k != "other" {
		return k
	}
	t := strings.ToLower(strings.TrimSpace(title))
	switch {
	case strings.HasPrefix(t, "edit"), strings.HasPrefix(t, "write"), strings.HasPrefix(t, "multiedit"), strings.HasPrefix(t, "notebookedit"):
		return "edit"
	case strings.HasPrefix(t, "read"):
		return "read"
	case strings.HasPrefix(t, "bash"), strings.HasPrefix(t, "run "):
		return "execute"
	case strings.HasPrefix(t, "grep"), strings.HasPrefix(t, "glob"), strings.HasPrefix(t, "search"), strings.HasPrefix(t, "ls"):
		return "search"
	case strings.HasPrefix(t, "webfetch"), strings.HasPrefix(t, "websearch"):
		return "fetch"
	case strings.HasPrefix(t, "todowrite"), strings.HasPrefix(t, "think"):
		return "think"
	}
	if input != nil {
		if stringField(input, "command") != "" {
			return "execute"
		}
		if stringField(input, "old_string") != "" || stringField(input, "new_string") != "" || input["edits"] != nil {
			return "edit"
		}
		if stringField(input, "file_path") != "" && stringField(input, "content") != "" {
			return "edit"
		}
	}
	return k
}

func extractClaudeCommandFromRawInput(input map[string]any) string {
	if input == nil {
		return ""
	}
	return strings.TrimSpace(stringField(input, "command", "cmd"))
}

func extractClaudeLocationsFromRawInput(input map[string]any) []domain.ACPLocation {
	if input == nil {
		return nil
	}
	path := strings.TrimSpace(stringField(input, "file_path", "path", "notebook_path"))
	if path == "" {
		return nil
	}
	var linePtr *int
	if offset, ok := intField(input, "offset", "line"); ok && offset > 0 {
		linePtr = &offset
	}
	return []domain.ACPLocation{{Path: path, Line: linePtr}}
}

func extractClaudeDiffsFromRawInput(title string, input map[string]any) []domain.ACPDiffBlock {
	if input == nil {
		return nil
	}
	path := strings.TrimSpace(stringField(input, "file_path", "path", "notebook_path"))

	// MultiEdit: { file_path, edits: [{ old_string, new_string }, ...] }
	if rawEdits, ok := input["edits"].([]any); ok && len(rawEdits) > 0 {
		var diffs []domain.ACPDiffBlock
		for _, item := range rawEdits {
			em, ok := item.(map[string]any)
			if !ok {
				continue
			}
			oldStr := stringField(em, "old_string", "oldText")
			newStr := stringField(em, "new_string", "newText")
			if oldStr == "" && newStr == "" {
				continue
			}
			diffs = append(diffs, domain.ACPDiffBlock{
				Path:    path,
				OldText: truncateACPPayloadString(oldStr),
				NewText: truncateACPPayloadString(newStr),
			})
		}
		if len(diffs) > 0 {
			return diffs
		}
	}

	// Edit: { file_path, old_string, new_string }
	_, hasOld := input["old_string"]
	_, hasNew := input["new_string"]
	if hasOld || hasNew {
		oldStr := stringField(input, "old_string")
		newStr := stringField(input, "new_string")
		return []domain.ACPDiffBlock{{
			Path:    path,
			OldText: truncateACPPayloadString(oldStr),
			NewText: truncateACPPayloadString(newStr),
			IsNew:   oldStr == "",
		}}
	}

	// Write: { file_path, content }
	if _, hasContent := input["content"]; hasContent && path != "" {
		t := strings.ToLower(strings.TrimSpace(title))
		if t == "" || strings.Contains(t, "write") || strings.Contains(t, "edit") || strings.Contains(t, "create") {
			return []domain.ACPDiffBlock{{
				Path:    path,
				NewText: truncateACPPayloadString(stringField(input, "content")),
				IsNew:   true,
			}}
		}
	}

	return nil
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func intField(m map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch n := v.(type) {
			case float64:
				return int(n), true
			case int:
				return n, true
			}
		}
	}
	return 0, false
}
