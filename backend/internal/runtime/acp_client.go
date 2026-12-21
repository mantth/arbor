package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/arbor/backend/internal/domain"
)

// ACPPermissionPrompt is the client-normalized permission request forwarded to
// the interactive UI when an ACP agent invokes session/request_permission.
type ACPPermissionPrompt struct {
	ToolCallID string                       `json:"tool_call_id,omitempty"`
	Title      string                       `json:"title"`
	ToolKind   string                       `json:"tool_kind,omitempty"`
	Command    string                       `json:"command,omitempty"`
	Locations  []domain.ACPLocation         `json:"locations,omitempty"`
	Diffs      []domain.ACPDiffBlock        `json:"diffs,omitempty"`
	RawInput   any                          `json:"raw_input,omitempty"`
	Options    []domain.ACPPermissionOption `json:"options"`
}

// ACPPermissionDecision represents the user's (or policy's) response to an
// ACPPermissionPrompt.
type ACPPermissionDecision struct {
	Outcome  string // "selected" | "cancelled"
	OptionID string
}

// ACPPermissionHandler handles an interactive permission prompt from an ACP agent.
type ACPPermissionHandler func(ctx context.Context, prompt ACPPermissionPrompt) (ACPPermissionDecision, error)

// ACPClientProfile abstracts client-specific ACP behavior (matching, event
// normalization, file diff extraction, permission formatting, and system prompt)
// so different ACP agents (claude-code-acp, gemini, opencode, codex-acp, etc.)
// can plug in cleanly without polluting the core ACPAdapter lifecycle.
type ACPClientProfile interface {
	ID() string
	Label() string
	Match(binaryPath string, extraArgs []string, agentInfo *acp.Implementation) bool
	Capabilities() domain.ACPClientProfileInfo
	DefaultModes() []domain.ACPSessionMode
	NonInteractiveMode() string
	BuildSystemPrompt(req RunRequest, caps *acp.AgentCapabilities, interactive bool) any
	NormalizeSessionUpdate(update acp.SessionUpdate) (chunks []LogChunk, outputDelta string)
	NormalizePermission(req acp.RequestPermissionRequest) ACPPermissionPrompt
	DefaultAutoApproveOption(req acp.RequestPermissionRequest) acp.RequestPermissionResponse
}

type ACPClientRegistry struct {
	mu       sync.RWMutex
	profiles []ACPClientProfile
	fallback ACPClientProfile
}

func NewACPClientRegistry(profiles ...ACPClientProfile) *ACPClientRegistry {
	return &ACPClientRegistry{
		profiles: append([]ACPClientProfile(nil), profiles...),
		fallback: &genericACPProfile{},
	}
}

func (r *ACPClientRegistry) Register(profile ACPClientProfile) {
	if profile == nil {
		return
	}
	r.mu.Lock()
	r.profiles = append(r.profiles, profile)
	r.mu.Unlock()
}

func (r *ACPClientRegistry) Resolve(binaryPath string, extraArgs []string, agentInfo *acp.Implementation) ACPClientProfile {
	r.mu.RLock()
	profiles := append([]ACPClientProfile(nil), r.profiles...)
	fallback := r.fallback
	r.mu.RUnlock()

	for _, p := range profiles {
		if p.Match(binaryPath, extraArgs, agentInfo) {
			return p
		}
	}
	return fallback
}

func (r *ACPClientRegistry) Profiles() []domain.ACPClientProfileInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.ACPClientProfileInfo, 0, len(r.profiles))
	for _, p := range r.profiles {
		out = append(out, p.Capabilities())
	}
	return out
}

var defaultACPClientRegistry = NewACPClientRegistry(
	NewClaudeCodeACPProfile(),
)

// DefaultACPClientRegistry returns the shared ACP client profile registry.
func DefaultACPClientRegistry() *ACPClientRegistry {
	return defaultACPClientRegistry
}

// ResolveACPClientProfile picks the best-matching ACP client profile for the
// given binary, extra args, and optional initialize agentInfo.
func ResolveACPClientProfile(binaryPath string, extraArgs []string, agentInfo *acp.Implementation) ACPClientProfile {
	return defaultACPClientRegistry.Resolve(binaryPath, extraArgs, agentInfo)
}

// MatchAgentACPProfile returns capability metadata for an agent's configured ACP client.
func MatchAgentACPProfile(agent domain.Agent) domain.ACPClientProfileInfo {
	if agent.RuntimeType != domain.RuntimeACP {
		return domain.ACPClientProfileInfo{
			ID:    "none",
			Label: agent.RuntimeType,
		}
	}
	return ResolveACPClientProfile(agent.BinaryPath, agent.ExtraArgs, nil).Capabilities()
}

// DefaultACPSessionState builds the initial cold-start ACP session state for an
// agent using its matched profile's default permission modes and preferred mode.
func DefaultACPSessionState(agent domain.Agent, preferredMode string) domain.ACPSessionState {
	if agent.RuntimeType != domain.RuntimeACP {
		return domain.ACPSessionState{
			Profile: MatchAgentACPProfile(agent),
		}
	}
	profile := ResolveACPClientProfile(agent.BinaryPath, agent.ExtraArgs, nil)
	modes := profile.DefaultModes()
	current := strings.TrimSpace(preferredMode)
	if current == "" && len(modes) > 0 {
		current = modes[0].ID
	}
	return domain.ACPSessionState{
		Profile:        profile.Capabilities(),
		CurrentModeID:  current,
		AvailableModes: modes,
	}
}

// ---------- Generic Fallback ACP Profile ----------

type genericACPProfile struct{}

func (g *genericACPProfile) ID() string    { return "generic" }
func (g *genericACPProfile) Label() string { return "Generic ACP Agent" }
func (g *genericACPProfile) Match(_ string, _ []string, _ *acp.Implementation) bool {
	return true
}
func (g *genericACPProfile) Capabilities() domain.ACPClientProfileInfo {
	return domain.ACPClientProfileInfo{
		ID:                      g.ID(),
		Label:                   g.Label(),
		SupportsInteractiveChat: false,
		SupportsPermissions:     false,
		SupportsDiff:            false,
		SupportsModes:           false,
	}
}
func (g *genericACPProfile) DefaultModes() []domain.ACPSessionMode { return nil }
func (g *genericACPProfile) NonInteractiveMode() string            { return "" }

func (g *genericACPProfile) BuildSystemPrompt(req RunRequest, caps *acp.AgentCapabilities, interactive bool) any {
	return buildDefaultACPSystemPrompt(req, caps, interactive)
}

func (g *genericACPProfile) NormalizeSessionUpdate(u acp.SessionUpdate) ([]LogChunk, string) {
	return normalizeStandardACPSessionUpdate(u, nil)
}

func (g *genericACPProfile) NormalizePermission(req acp.RequestPermissionRequest) ACPPermissionPrompt {
	return normalizeStandardACPPermission(req)
}

func (g *genericACPProfile) DefaultAutoApproveOption(req acp.RequestPermissionRequest) acp.RequestPermissionResponse {
	return defaultAutoApproveACPPermission(req)
}

// ---------- Shared ACP Normalization Helpers ----------

func buildDefaultACPSystemPrompt(req RunRequest, caps *acp.AgentCapabilities, interactive bool) any {
	if !caps.SupportsSystemPrompt() {
		return nil
	}
	text := fmt.Sprintf(
		"You are %s (role: %s) collaborating inside Arbor. Use your Arbor MCP tools (send_message, upload_file, ack_message) to coordinate with teammates. To reply publicly to a chatroom message, call send_message with target_type=team and parent_id set to that message; use target_type=human only for an intentionally private reply to the Human Commander. In team/group conversations, use delivery_policy=mentioned with mention_agent_ids for agents who must act, none for share-only updates, and all only for intentional broadcasts.",
		req.Agent.Name, req.Agent.Role,
	)
	if interactive {
		text = fmt.Sprintf(
			"You are %s (role: %s) chatting directly with the Human Commander in Arbor's interactive ACP chat view. Respond directly in your normal assistant output stream; you do not need to call Arbor send_message or ack_message to answer the user unless explicitly asked to coordinate with other teammates.",
			req.Agent.Name, req.Agent.Role,
		)
	}
	return map[string]any{
		"mode": "append",
		"content": []map[string]any{{
			"type": "text",
			"text": text,
		}},
	}
}

type toolMetaEnricher func(u acp.SessionUpdate, meta map[string]any)

func normalizeStandardACPSessionUpdate(u acp.SessionUpdate, enrichTool toolMetaEnricher) ([]LogChunk, string) {
	now := time.Now().UTC()
	switch u.SessionUpdate {
	case acp.SessionUpdateAgentMessageChunk:
		if u.Content != nil {
			if u.Content.Text != "" {
				return []LogChunk{{
					Stream:    "stdout",
					Kind:      domain.RunLogKindMessage,
					Text:      u.Content.Text,
					Meta:      map[string]any{"delta": true},
					Timestamp: now,
				}}, u.Content.Text
			}
			if u.Content.Type != "" && u.Content.Type != "text" {
				return []LogChunk{{
					Stream:    "stdout",
					Kind:      domain.RunLogKindMessage,
					Text:      fmt.Sprintf("[%s]", u.Content.Type),
					Meta:      map[string]any{"delta": true},
					Timestamp: now,
				}}, ""
			}
		}

	case acp.SessionUpdateAgentThoughtChunk:
		if u.Content != nil && u.Content.Text != "" {
			return []LogChunk{{
				Stream:    "stdout",
				Kind:      domain.RunLogKindThought,
				Text:      u.Content.Text,
				Meta:      map[string]any{"delta": true},
				Timestamp: now,
			}}, ""
		}

	case acp.SessionUpdateToolCall, acp.SessionUpdateToolCallUpdate:
		meta := map[string]any{
			"tool_call_id": u.ToolCallID,
			"title":        u.Title,
			"tool_kind":    u.Kind,
			"status":       u.Status,
		}
		if len(u.RawInput) > 0 {
			meta["raw_input"] = decodeACPLogJSON(u.RawInput)
		}
		if len(u.RawOutput) > 0 {
			meta["raw_output"] = decodeACPLogJSON(u.RawOutput)
		}
		if locs := extractACPLocations(u.Locations); len(locs) > 0 {
			meta["locations"] = locs
		}
		if diffs := extractACPDiffsFromToolContent(u.ToolContent); len(diffs) > 0 {
			meta["diffs"] = diffs
		}
		if contentText := extractACPTextFromToolContent(u.ToolContent); contentText != "" {
			meta["content_text"] = contentText
		}
		if enrichTool != nil {
			enrichTool(u, meta)
		}
		label, _ := meta["title"].(string)
		if label == "" {
			label = u.Title
		}
		return []LogChunk{{
			Stream:    "stdout",
			Kind:      domain.RunLogKindTool,
			Text:      label,
			Meta:      meta,
			Timestamp: now,
		}}, ""

	case acp.SessionUpdatePlan:
		entries := make([]map[string]any, 0, len(u.Entries))
		for _, entry := range u.Entries {
			entries = append(entries, map[string]any{
				"content":  entry.Content,
				"priority": entry.Priority,
				"status":   entry.Status,
			})
		}
		return []LogChunk{{
			Stream:    "stdout",
			Kind:      domain.RunLogKindPlan,
			Text:      "updated execution plan",
			Meta:      map[string]any{"entries": entries},
			Timestamp: now,
		}}, ""

	case acp.SessionUpdateCurrentModeUpdate:
		if u.CurrentModeID != "" {
			return []LogChunk{{
				Stream:    "system",
				Kind:      domain.RunLogKindSystem,
				Text:      fmt.Sprintf("ACP mode changed to %s", u.CurrentModeID),
				Meta:      map[string]any{"mode_id": u.CurrentModeID},
				Timestamp: now,
			}}, ""
		}
	}
	return nil, ""
}

func normalizeStandardACPPermission(req acp.RequestPermissionRequest) ACPPermissionPrompt {
	opts := make([]domain.ACPPermissionOption, 0, len(req.Options))
	for _, opt := range req.Options {
		opts = append(opts, domain.ACPPermissionOption{
			OptionID: opt.OptionID,
			Name:     opt.Name,
			Kind:     string(opt.Kind),
		})
	}
	var rawInput any
	if len(req.ToolCall.RawInput) > 0 {
		rawInput = decodeACPLogJSON(req.ToolCall.RawInput)
	}
	return ACPPermissionPrompt{
		ToolCallID: req.ToolCall.ToolCallID,
		Title:      strings.TrimSpace(req.ToolCall.Title),
		ToolKind:   strings.TrimSpace(req.ToolCall.Kind),
		Locations:  extractACPLocations(req.ToolCall.Locations),
		Diffs:      extractACPDiffsFromToolContent(req.ToolCall.Content),
		RawInput:   rawInput,
		Options:    opts,
	}
}

func defaultAutoApproveACPPermission(req acp.RequestPermissionRequest) acp.RequestPermissionResponse {
	for _, opt := range req.Options {
		if opt.Kind == acp.PermissionAllowOnce || opt.Kind == acp.PermissionAllowAlways {
			return acp.SelectPermission(opt.OptionID)
		}
	}
	if len(req.Options) > 0 {
		return acp.SelectPermission(req.Options[0].OptionID)
	}
	return acp.CancelPermission()
}

func extractACPLocations(locs []acp.ToolCallLocation) []domain.ACPLocation {
	if len(locs) == 0 {
		return nil
	}
	out := make([]domain.ACPLocation, 0, len(locs))
	for _, l := range locs {
		path := strings.TrimSpace(l.Path)
		if path == "" {
			continue
		}
		var lineCopy *int
		if l.Line != nil {
			v := *l.Line
			lineCopy = &v
		}
		out = append(out, domain.ACPLocation{Path: path, Line: lineCopy})
	}
	return out
}

func extractACPDiffsFromToolContent(items []acp.ToolCallContent) []domain.ACPDiffBlock {
	if len(items) == 0 {
		return nil
	}
	var out []domain.ACPDiffBlock
	for _, item := range items {
		if item.Type != "diff" {
			continue
		}
		oldText := ""
		isNew := item.OldText == nil
		if item.OldText != nil {
			oldText = truncateACPPayloadString(*item.OldText)
		}
		out = append(out, domain.ACPDiffBlock{
			Path:    strings.TrimSpace(item.Path),
			OldText: oldText,
			NewText: truncateACPPayloadString(item.NewText),
			IsNew:   isNew,
		})
	}
	return out
}

func extractACPTextFromToolContent(items []acp.ToolCallContent) string {
	if len(items) == 0 {
		return ""
	}
	var parts []string
	for _, item := range items {
		if item.Type == "content" && item.Content != nil && strings.TrimSpace(item.Content.Text) != "" {
			parts = append(parts, item.Content.Text)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncateACPPayloadString(strings.Join(parts, "\n"))
}

func truncateACPPayloadString(s string) string {
	if len(s) <= maxACPLogPayloadBytes {
		return s
	}
	return strings.ToValidUTF8(s[:maxACPLogPayloadBytes], "") + "\n… (truncated)"
}

func decodeJSONObjectMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}
