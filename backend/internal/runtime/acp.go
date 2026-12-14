package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mantth/go-acp/acp"
	"github.com/songsong/ateam/backend/internal/domain"
)

const defaultACPIdleTTL = 15 * time.Minute
const maxACPLogPayloadBytes = 32 * 1024

type acpPooledSession struct {
	key          string
	agentKey     string
	spawned      *acp.SpawnedClient
	cancelProc   context.CancelFunc
	sessionID    string
	supportsHTTP bool
	mcpCount     int

	// Active turn sink (swapped atomically under sinkMu for each Run)
	sinkMu      sync.Mutex
	onLog       func(LogChunk)
	finalOutput *strings.Builder

	// Serializes turns on this persistent ACP process
	turnMu   sync.Mutex
	lastUsed time.Time
}

func (s *acpPooledSession) isAlive() bool {
	if s == nil || s.spawned == nil {
		return false
	}
	select {
	case <-s.spawned.Done():
		return false
	default:
		return true
	}
}

func (s *acpPooledSession) setSink(onLog func(LogChunk), out *strings.Builder) {
	s.sinkMu.Lock()
	s.onLog = onLog
	s.finalOutput = out
	s.sinkMu.Unlock()
}

func (s *acpPooledSession) clearSink() {
	s.sinkMu.Lock()
	s.onLog = nil
	s.finalOutput = nil
	s.sinkMu.Unlock()
}

func (s *acpPooledSession) emitLog(stream, text string) {
	s.emitStructured(stream, domain.NormalizeRunLogKind(stream, ""), text, nil)
}

func (s *acpPooledSession) emitStructured(stream, kind, text string, meta map[string]any) {
	if strings.TrimSpace(text) == "" && len(meta) == 0 {
		return
	}
	s.sinkMu.Lock()
	fn := s.onLog
	s.sinkMu.Unlock()
	if fn == nil {
		return
	}
	fn(LogChunk{
		Stream:    stream,
		Kind:      domain.NormalizeRunLogKind(stream, kind),
		Text:      RedactTokens(text),
		Meta:      RedactLogMeta(meta),
		Timestamp: time.Now().UTC(),
	})
}

func (s *acpPooledSession) appendOutput(text string) {
	s.sinkMu.Lock()
	if s.finalOutput != nil {
		s.finalOutput.WriteString(RedactTokens(text))
	}
	s.sinkMu.Unlock()
}

func (s *acpPooledSession) shutdown() {
	if s == nil {
		return
	}
	s.clearSink()
	if s.cancelProc != nil {
		s.cancelProc()
	}
	if s.spawned != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.spawned.Shutdown(ctx)
	}
}

// ACPAdapter drives any Agent Client Protocol (ACP v1) compatible coding agent
// using github.com/mantth/go-acp, reusing persistent agent processes & sessions
// across messages to avoid cold-start overhead and repeated process spawns.
type ACPAdapter struct {
	mu       sync.Mutex
	sessions map[string]*acpPooledSession
	idleTTL  time.Duration
	stopCh   chan struct{}
	stopOnce sync.Once
}

func NewACPAdapter() *ACPAdapter {
	a := &ACPAdapter{
		sessions: make(map[string]*acpPooledSession),
		idleTTL:  defaultACPIdleTTL,
		stopCh:   make(chan struct{}),
	}
	go a.reapIdleLoop()
	return a
}

func (a *ACPAdapter) Type() string  { return domain.RuntimeACP }
func (a *ACPAdapter) Label() string { return "ACP Agent (Agent Client Protocol)" }
func (a *ACPAdapter) Description() string {
	return "Standard Agent Client Protocol (JSON-RPC 2.0 over stdio: Gemini CLI --acp, OpenCode acp, Claude/Codex ACP)"
}

// Close terminates all warm ACP subprocesses cleanly.
func (a *ACPAdapter) Close() error {
	a.stopOnce.Do(func() {
		close(a.stopCh)
	})
	a.mu.Lock()
	toClose := make([]*acpPooledSession, 0, len(a.sessions))
	for k, s := range a.sessions {
		toClose = append(toClose, s)
		delete(a.sessions, k)
	}
	a.mu.Unlock()

	for _, s := range toClose {
		s.shutdown()
	}
	return nil
}

// EvictAgent closes and removes all cached ACP processes for the given agent ID.
func (a *ACPAdapter) EvictAgent(agentID string) {
	a.mu.Lock()
	var evicted []*acpPooledSession
	for k, s := range a.sessions {
		if s.agentKey == agentID || k == agentID {
			delete(a.sessions, k)
			evicted = append(evicted, s)
		}
	}
	a.mu.Unlock()
	for _, s := range evicted {
		if s != nil {
			s.shutdown()
		}
	}
}

// EvictAgentSession closes and removes the cached ACP process for a specific
// session scope of an agent ("" for the shared session, or e.g. "dm:<id>").
func (a *ACPAdapter) EvictAgentSession(agentID, sessionKey string) {
	slotKey := acpSlotKey(agentID, sessionKey)
	a.mu.Lock()
	s, ok := a.sessions[slotKey]
	if ok {
		delete(a.sessions, slotKey)
	}
	a.mu.Unlock()
	if ok && s != nil {
		s.shutdown()
	}
}

func acpSlotKey(agentKey, sessionKey string) string {
	scope := strings.TrimSpace(sessionKey)
	if scope == "" {
		return agentKey
	}
	return agentKey + "|" + scope
}

func (a *ACPAdapter) reapIdleLoop() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			var expired []*acpPooledSession
			a.mu.Lock()
			for k, s := range a.sessions {
				if !s.isAlive() {
					delete(a.sessions, k)
					continue
				}
				if s.turnMu.TryLock() {
					idle := now.Sub(s.lastUsed) > a.idleTTL
					s.turnMu.Unlock()
					if idle {
						delete(a.sessions, k)
						expired = append(expired, s)
					}
				}
			}
			a.mu.Unlock()
			for _, s := range expired {
				s.shutdown()
			}
		}
	}
}

func (a *ACPAdapter) Detect(ctx context.Context, binaryOverride string) domain.DetectedRuntime {
	bin := strings.TrimSpace(binaryOverride)
	dr := domain.DetectedRuntime{
		Type:        a.Type(),
		Label:       a.Label(),
		Description: a.Description(),
	}
	if bin != "" {
		resolved, version, err := detectBinaryVersion(ctx, bin, "--version")
		if err != nil {
			dr.Available = false
			dr.Error = err.Error()
			return dr
		}
		dr.Available = true
		dr.BinaryPath = resolved
		dr.Version = version
		return dr
	}

	candidates := []string{"gemini", "opencode", "claude-code-acp", "codex-acp"}
	for _, cand := range candidates {
		if resolved, ver, err := detectBinaryVersion(ctx, cand, "--version"); err == nil {
			dr.Available = true
			dr.BinaryPath = resolved
			dr.Version = ver
			return dr
		}
	}
	dr.Available = true
	dr.Version = "protocol-ready"
	return dr
}

func (a *ACPAdapter) Run(ctx context.Context, req RunRequest, onStart func(pid int), onLog func(LogChunk)) (RunResult, error) {
	bin := strings.TrimSpace(req.Agent.BinaryPath)
	if bin == "" {
		return RunResult{}, fmt.Errorf("acp runtime requires binary_path (e.g. gemini, opencode, claude-code-acp)")
	}

	cwd := strings.TrimSpace(req.WorkspaceDir)
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}

	args := make([]string, 0, len(req.ExtraArgs))
	for _, arg := range req.ExtraArgs {
		if strings.TrimSpace(arg) != "" {
			args = append(args, arg)
		}
	}

	agentKey := strings.TrimSpace(req.Agent.ID)
	if agentKey == "" {
		agentKey = "anon:" + bin + "|" + cwd
	}
	slotKey := acpSlotKey(agentKey, req.SessionKey)
	poolKey := slotKey + "|" + bin + "|" + cwd + "|" + strings.Join(args, "\x00")

	var finalOutput strings.Builder

	sess, reused, err := a.acquireSession(ctx, req, agentKey, slotKey, poolKey, bin, cwd, args, onLog, &finalOutput)
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}

	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()

	// Re-check liveness after acquiring turnMu in case process died while waiting.
	if !sess.isAlive() {
		a.evictIfSame(slotKey, sess)
		sess, reused, err = a.acquireSession(ctx, req, agentKey, slotKey, poolKey, bin, cwd, args, onLog, &finalOutput)
		if err != nil {
			return RunResult{ExitCode: -1}, err
		}
	}

	sess.setSink(onLog, &finalOutput)
	defer func() {
		sess.lastUsed = time.Now()
		sess.clearSink()
	}()

	pid := sess.spawned.PID()
	if onStart != nil {
		onStart(pid)
	}

	if reused {
		sess.emitLog("system", fmt.Sprintf("Reusing warm ACP session (pid=%d, sessionId=%s)", pid, sess.sessionID))
	} else {
		sess.emitLog("system", fmt.Sprintf("ACP session established (pid=%d, sessionId=%s, mcp_http=%v, mcp_servers=%d)",
			pid, sess.sessionID, sess.supportsHTTP, sess.mcpCount))
	}

	// Graceful session/cancel watcher
	promptDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if sess.sessionID != "" {
				_ = sess.spawned.Cancel(sess.sessionID)
			}
		case <-promptDone:
		}
	}()

	// Send session/prompt on the persistent ACP session.
	promptResp, promptErr := sess.spawned.PromptText(ctx, sess.sessionID, req.Prompt)
	close(promptDone)

	sess.sinkMu.Lock()
	outText := strings.TrimSpace(finalOutput.String())
	sess.sinkMu.Unlock()

	if promptErr != nil {
		// Evict broken or canceled session so the next turn starts cleanly.
		if !sess.isAlive() || ctx.Err() != nil {
			a.evictIfSame(slotKey, sess)
			go sess.shutdown()
		}
		if ctx.Err() != nil {
			return RunResult{PID: pid, ExitCode: -1, SessionID: sess.sessionID, FinalOutput: outText}, ctx.Err()
		}
		return RunResult{PID: pid, ExitCode: -1, SessionID: sess.sessionID, FinalOutput: outText}, promptErr
	}

	if promptResp != nil && promptResp.StopReason != "" {
		sess.emitLog("system", fmt.Sprintf("ACP turn finished (stopReason=%s)", promptResp.StopReason))
		if promptResp.StopReason == acp.StopReasonCancelled {
			return RunResult{PID: pid, ExitCode: -1, SessionID: sess.sessionID, FinalOutput: outText}, context.Canceled
		}
		if promptResp.StopReason == acp.StopReasonRefusal {
			return RunResult{PID: pid, ExitCode: -1, SessionID: sess.sessionID, FinalOutput: outText}, fmt.Errorf("acp agent refused prompt (stopReason=refusal)")
		}
	}

	return RunResult{
		PID:         pid,
		ExitCode:    0,
		SessionID:   sess.sessionID,
		FinalOutput: outText,
	}, nil
}

func (a *ACPAdapter) evictIfSame(slotKey string, target *acpPooledSession) {
	a.mu.Lock()
	if cur, ok := a.sessions[slotKey]; ok && cur == target {
		delete(a.sessions, slotKey)
	}
	a.mu.Unlock()
}

func (a *ACPAdapter) acquireSession(
	ctx context.Context,
	req RunRequest,
	agentKey, slotKey, poolKey, bin, cwd string,
	args []string,
	onLog func(LogChunk),
	finalOutput *strings.Builder,
) (*acpPooledSession, bool, error) {
	reqSessionID := strings.TrimSpace(req.SessionID)
	a.mu.Lock()
	if existing, ok := a.sessions[slotKey]; ok {
		if existing.key == poolKey && existing.isAlive() && (reqSessionID == "" || existing.sessionID == reqSessionID) {
			a.mu.Unlock()
			return existing, true, nil
		}
		// Config changed, session ID changed, or process exited -> evict stale entry.
		delete(a.sessions, slotKey)
		go existing.shutdown()
	}
	a.mu.Unlock()

	sess := &acpPooledSession{
		key:      poolKey,
		agentKey: agentKey,
		lastUsed: time.Now(),
	}
	sess.setSink(onLog, finalOutput)

	handler := acp.FuncClientHandler{
		SessionUpdate: func(_ context.Context, note acp.SessionNotification) {
			u := note.Update
			switch u.SessionUpdate {
			case acp.SessionUpdateAgentMessageChunk:
				if u.Content != nil {
					if u.Content.Text != "" {
						sess.appendOutput(u.Content.Text)
						sess.emitStructured("stdout", domain.RunLogKindMessage, u.Content.Text, map[string]any{
							"delta": true,
						})
					} else if u.Content.Type != "" && u.Content.Type != "text" {
						sess.emitStructured("stdout", domain.RunLogKindMessage, fmt.Sprintf("[%s]", u.Content.Type), map[string]any{
							"delta": true,
						})
					}
				}
			case acp.SessionUpdateAgentThoughtChunk:
				if u.Content != nil && u.Content.Text != "" {
					sess.emitStructured("stdout", domain.RunLogKindThought, u.Content.Text, map[string]any{
						"delta": true,
					})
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
				label := u.Title
				sess.emitStructured("stdout", domain.RunLogKindTool, label, meta)
			case acp.SessionUpdatePlan:
				entries := make([]map[string]any, 0, len(u.Entries))
				for _, entry := range u.Entries {
					entries = append(entries, map[string]any{
						"content":  entry.Content,
						"priority": entry.Priority,
						"status":   entry.Status,
					})
				}
				sess.emitStructured("stdout", domain.RunLogKindPlan, "updated execution plan", map[string]any{
					"entries": entries,
				})
			case acp.SessionUpdateCurrentModeUpdate:
				if u.CurrentModeID != "" {
					sess.emitStructured("system", domain.RunLogKindSystem,
						fmt.Sprintf("ACP mode changed to %s", u.CurrentModeID), nil)
				}
			}
		},
		RequestPermission: func(_ context.Context, permReq acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
			for _, opt := range permReq.Options {
				if opt.Kind == acp.PermissionAllowOnce || opt.Kind == acp.PermissionAllowAlways {
					sess.emitLog("system", fmt.Sprintf("ACP permission auto-approved: %s (%s)", permReq.ToolCall.Title, opt.Name))
					return acp.SelectPermission(opt.OptionID), nil
				}
			}
			if len(permReq.Options) > 0 {
				return acp.SelectPermission(permReq.Options[0].OptionID), nil
			}
			return acp.CancelPermission(), nil
		},
	}

	// Subprocess lifetime is managed by the pool (not the per-message ctx).
	procCtx, procCancel := context.WithCancel(context.Background())
	spawned, err := acp.SpawnClient(procCtx, acp.SpawnOptions{
		Command:  bin,
		Args:     args,
		Dir:      cwd,
		Env:      buildBaseEnv(req, ""),
		OnStderr: func(line string) { sess.emitLog("stderr", line) },
	}, handler)
	if err != nil {
		procCancel()
		return nil, false, err
	}
	sess.spawned = spawned
	sess.cancelProc = procCancel

	// 1. Initialize handshake
	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	initResp, err := spawned.Initialize(initCtx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersion,
		ClientInfo:      &acp.Implementation{Name: "ateam", Version: "0.1.0"},
	})
	initCancel()
	if err != nil {
		sess.shutdown()
		return nil, false, fmt.Errorf("acp initialize failed: %w", err)
	}

	supportsHTTPMCP := initResp.AgentCapabilities.SupportsHTTPMCP()
	mcpServers := buildACPMCPServers(req, supportsHTTPMCP)
	sess.supportsHTTP = supportsHTTPMCP
	sess.mcpCount = len(mcpServers)

	var systemPromptVal any
	if initResp.AgentCapabilities.SupportsSystemPrompt() {
		// ACP v1 schema requires systemPrompt as an object {mode, content[]},
		// not a plain string; strict agents (e.g. @agentclientprotocol/sdk)
		// reject strings with -32602 Invalid params.
		systemPromptVal = map[string]any{
			"mode": "append",
			"content": []map[string]any{{
				"type": "text",
				"text": fmt.Sprintf(
					"You are %s (role: %s) collaborating inside ATeam. Use your ATeam MCP tools (send_message, upload_file, ack_message) to coordinate with teammates. To reply publicly to a chatroom message, call send_message with target_type=team and parent_id set to that message; use target_type=human only for an intentionally private reply to the Human Commander. In team/group conversations, use delivery_policy=mentioned with mention_agent_ids for agents who must act, none for share-only updates, and all only for intentional broadcasts.",
					req.Agent.Name, req.Agent.Role,
				),
			}},
		}
	}

	// 2. session/load (if resuming & supported) or session/new
	sessionID := strings.TrimSpace(req.SessionID)
	sessCtx, sessCancel := context.WithTimeout(ctx, 15*time.Second)
	var sessErr error
	if sessionID != "" && initResp.AgentCapabilities != nil && initResp.AgentCapabilities.LoadSession {
		_, sessErr = spawned.LoadSession(sessCtx, acp.LoadSessionRequest{
			SessionID:    sessionID,
			Cwd:          cwd,
			MCPServers:   mcpServers,
			SystemPrompt: systemPromptVal,
		})
		if sessErr != nil {
			sessionID = ""
		}
	}
	if sessionID == "" {
		newResp, err := spawned.NewSession(sessCtx, acp.NewSessionRequest{
			Cwd:          cwd,
			MCPServers:   mcpServers,
			SystemPrompt: systemPromptVal,
		})
		if err != nil {
			sessErr = err
		} else {
			sessionID = newResp.SessionID
			sessErr = nil
		}
	}
	sessCancel()
	if sessErr != nil {
		sess.shutdown()
		return nil, false, fmt.Errorf("acp session setup failed: %w", sessErr)
	}
	sess.sessionID = sessionID

	a.mu.Lock()
	if prev, ok := a.sessions[slotKey]; ok && prev != sess {
		go prev.shutdown()
	}
	a.sessions[slotKey] = sess
	a.mu.Unlock()

	return sess, false, nil
}

func decodeACPLogJSON(raw json.RawMessage) any {
	if len(raw) > maxACPLogPayloadBytes {
		return strings.ToValidUTF8(string(raw[:maxACPLogPayloadBytes]), "") + "\n… (truncated)"
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	return value
}

func buildACPMCPServers(req RunRequest, supportsHTTP bool) []acp.MCPServer {
	serverName := "ateam-" + sanitizeServerKey(req.Agent.Name)

	if supportsHTTP && req.MCPServerURL != "" {
		return []acp.MCPServer{
			acp.NewHTTPMCPServer(serverName, req.MCPServerURL, acp.HTTPHeader{
				Name:  "Authorization",
				Value: "Bearer " + req.AgentToken,
			}),
		}
	}

	if req.ServerURL != "" {
		if ateamBin := resolveATeamCLIBinary(); ateamBin != "" {
			return []acp.MCPServer{
				acp.NewStdioMCPServer(
					serverName,
					ateamBin,
					[]string{"mcp", "--server", req.ServerURL, "--token", req.AgentToken},
				),
			}
		}
	}
	return []acp.MCPServer{}
}

func resolveATeamCLIBinary() string {
	if envBin := strings.TrimSpace(os.Getenv("ATEAM_CLI_BIN")); envBin != "" {
		if abs, err := filepath.Abs(envBin); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}
	if resolved, err := exec.LookPath("ateam"); err == nil {
		if abs, err := filepath.Abs(resolved); err == nil {
			return abs
		}
		return resolved
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{"ateam", "ateam.exe"} {
			cand := filepath.Join(dir, name)
			if _, err := os.Stat(cand); err == nil {
				return cand
			}
		}
	}
	return ""
}
