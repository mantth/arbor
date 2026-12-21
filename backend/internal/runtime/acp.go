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
	"github.com/songsong/arbor/backend/internal/domain"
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
	interactive  bool
	profile      ACPClientProfile

	// Active turn sink (swapped atomically under sinkMu for each Run)
	sinkMu        sync.Mutex
	onLog         func(LogChunk)
	finalOutput   *strings.Builder
	onPermission  ACPPermissionHandler
	onStateChange func(domain.ACPSessionState)
	turnCtx       context.Context

	// Session state reported by the ACP agent (modes, slash commands)
	stateMu           sync.RWMutex
	currentModeID     string
	availableModes    []domain.ACPSessionMode
	availableCommands []domain.ACPAvailableCommand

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

func (s *acpPooledSession) setSink(
	ctx context.Context,
	onLog func(LogChunk),
	out *strings.Builder,
	onPermission ACPPermissionHandler,
	onStateChange func(domain.ACPSessionState),
) {
	s.sinkMu.Lock()
	s.turnCtx = ctx
	s.onLog = onLog
	s.finalOutput = out
	s.onPermission = onPermission
	s.onStateChange = onStateChange
	s.sinkMu.Unlock()
}

func (s *acpPooledSession) clearSink() {
	s.sinkMu.Lock()
	s.turnCtx = nil
	s.onLog = nil
	s.finalOutput = nil
	s.onPermission = nil
	s.onStateChange = nil
	s.sinkMu.Unlock()
}

func (s *acpPooledSession) emitStateChange() {
	s.sinkMu.Lock()
	fn := s.onStateChange
	s.sinkMu.Unlock()
	if fn != nil {
		fn(s.snapshotState())
	}
}

func (s *acpPooledSession) setModes(state *acp.SessionModeState) {
	if state == nil {
		return
	}
	modes := make([]domain.ACPSessionMode, 0, len(state.AvailableModes))
	for _, m := range state.AvailableModes {
		modes = append(modes, domain.ACPSessionMode{
			ID:          m.ID,
			Name:        m.Name,
			Description: m.Description,
		})
	}
	s.stateMu.Lock()
	if state.CurrentModeID != "" {
		s.currentModeID = state.CurrentModeID
	}
	if len(modes) > 0 {
		s.availableModes = modes
	}
	s.stateMu.Unlock()
}

func (s *acpPooledSession) setCurrentModeID(modeID string) {
	if strings.TrimSpace(modeID) == "" {
		return
	}
	s.stateMu.Lock()
	s.currentModeID = strings.TrimSpace(modeID)
	s.stateMu.Unlock()
}

func (s *acpPooledSession) getCurrentModeID() string {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.currentModeID
}

func (s *acpPooledSession) getProfile() ACPClientProfile {
	s.stateMu.RLock()
	p := s.profile
	s.stateMu.RUnlock()
	if p == nil {
		return &genericACPProfile{}
	}
	return p
}

func (s *acpPooledSession) hasKnownModes() bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return len(s.availableModes) > 0
}

func (s *acpPooledSession) hasMode(modeID string) bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	for _, m := range s.availableModes {
		if m.ID == modeID {
			return true
		}
	}
	return false
}

func (s *acpPooledSession) setAvailableCommands(cmds []acp.AvailableCommand) {
	out := make([]domain.ACPAvailableCommand, 0, len(cmds))
	for _, c := range cmds {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		hint := ""
		if c.Input != nil {
			hint = c.Input.Hint
		}
		out = append(out, domain.ACPAvailableCommand{
			Name:        c.Name,
			Description: c.Description,
			Hint:        hint,
		})
	}
	s.stateMu.Lock()
	s.availableCommands = out
	s.stateMu.Unlock()
}

func (s *acpPooledSession) snapshotState() domain.ACPSessionState {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	st := domain.ACPSessionState{
		CurrentModeID: s.currentModeID,
	}
	if s.profile != nil {
		st.Profile = s.profile.Capabilities()
	}
	if len(s.availableModes) > 0 {
		st.AvailableModes = append([]domain.ACPSessionMode(nil), s.availableModes...)
	} else if s.profile != nil {
		st.AvailableModes = s.profile.DefaultModes()
	}
	if st.CurrentModeID == "" && len(st.AvailableModes) > 0 {
		st.CurrentModeID = st.AvailableModes[0].ID
	}
	if len(s.availableCommands) > 0 {
		st.AvailableCommands = append([]domain.ACPAvailableCommand(nil), s.availableCommands...)
	}
	return st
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
	poolKey := fmt.Sprintf("%s|%s|%s|%s|interactive=%t", slotKey, bin, cwd, strings.Join(args, "\x00"), req.Interactive)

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

	sess.setSink(ctx, onLog, &finalOutput, req.OnPermission, req.OnStateChange)
	defer func() {
		sess.lastUsed = time.Now()
		sess.clearSink()
	}()

	// Apply requested permission mode. In non-interactive collaboration runs
	// (normal chatroom/group/DM chat without a permission approval UI), switch
	// to the profile's non-interactive mode (e.g. bypassPermissions for Claude
	// Code ACP) so collaboration MCP calls are never blocked by restrictive
	// modes such as plan or dontAsk.
	desiredMode := strings.TrimSpace(req.ACPMode)
	if !req.Interactive && desiredMode == "" {
		if candidate := strings.TrimSpace(sess.getProfile().NonInteractiveMode()); candidate != "" {
			if !sess.hasKnownModes() || sess.hasMode(candidate) {
				desiredMode = candidate
			} else if isRestrictiveACPMode(sess.getCurrentModeID()) && sess.hasMode("default") {
				desiredMode = "default"
			}
		}
	}
	if desiredMode != "" && sess.getCurrentModeID() != desiredMode {
		modeCtx, modeCancel := context.WithTimeout(ctx, 10*time.Second)
		if modeErr := sess.spawned.SetSessionMode(modeCtx, sess.sessionID, desiredMode); modeErr != nil {
			sess.emitLog("system", fmt.Sprintf("ACP set mode %q warning: %v", desiredMode, modeErr))
			if !req.Interactive && desiredMode != "default" && isRestrictiveACPMode(sess.getCurrentModeID()) {
				fallbackCtx, fallbackCancel := context.WithTimeout(ctx, 10*time.Second)
				if fbErr := sess.spawned.SetSessionMode(fallbackCtx, sess.sessionID, "default"); fbErr == nil {
					sess.setCurrentModeID("default")
				}
				fallbackCancel()
			}
		} else {
			sess.setCurrentModeID(desiredMode)
		}
		modeCancel()
	}
	sess.emitStateChange()

	pid := sess.spawned.PID()
	if onStart != nil {
		onStart(pid)
	}

	profileID := "generic"
	if sess.profile != nil {
		profileID = sess.profile.ID()
	}
	if reused {
		sess.emitLog("system", fmt.Sprintf("Reusing warm ACP session (profile=%s, pid=%d, sessionId=%s)", profileID, pid, sess.sessionID))
	} else {
		sess.emitLog("system", fmt.Sprintf("ACP session established (profile=%s, pid=%d, sessionId=%s, mcp_http=%v, mcp_servers=%d)",
			profileID, pid, sess.sessionID, sess.supportsHTTP, sess.mcpCount))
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

func isRestrictiveACPMode(modeID string) bool {
	switch strings.TrimSpace(modeID) {
	case "plan", "dontAsk":
		return true
	default:
		return false
	}
}

// GetSessionState returns the resolved ACP client capabilities and session
// modes/commands. If no warm interactive ACP process is running yet, it returns
// the profile's default permission modes with preferredMode selected.
func (a *ACPAdapter) GetSessionState(agent domain.Agent, sessionKey, preferredMode string) domain.ACPSessionState {
	slotKey := acpSlotKey(strings.TrimSpace(agent.ID), sessionKey)
	a.mu.Lock()
	sess, ok := a.sessions[slotKey]
	a.mu.Unlock()
	if ok && sess != nil && sess.isAlive() && sess.interactive {
		return sess.snapshotState()
	}
	return DefaultACPSessionState(agent, preferredMode)
}

// SetSessionMode switches the ACP session mode on an active warm interactive
// session if one is running. When no interactive session is running yet,
// applied=false is returned without error so the caller can persist the desired
// mode for the next interactive turn.
func (a *ACPAdapter) SetSessionMode(ctx context.Context, agent domain.Agent, sessionKey, modeID string) (bool, domain.ACPSessionState, error) {
	modeID = strings.TrimSpace(modeID)
	if modeID == "" {
		return false, domain.ACPSessionState{}, fmt.Errorf("mode_id is required")
	}
	slotKey := acpSlotKey(strings.TrimSpace(agent.ID), sessionKey)
	a.mu.Lock()
	sess, ok := a.sessions[slotKey]
	a.mu.Unlock()
	if !ok || sess == nil || !sess.isAlive() || !sess.interactive || sess.sessionID == "" {
		return false, DefaultACPSessionState(agent, modeID), nil
	}
	if err := sess.spawned.SetSessionMode(ctx, sess.sessionID, modeID); err != nil {
		return false, domain.ACPSessionState{}, err
	}
	sess.setCurrentModeID(modeID)
	sess.emitStateChange()
	return true, sess.snapshotState(), nil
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

	profile := ResolveACPClientProfile(bin, args, nil)
	sess := &acpPooledSession{
		key:         poolKey,
		agentKey:    agentKey,
		interactive: req.Interactive,
		profile:     profile,
		lastUsed:    time.Now(),
	}
	sess.setSink(ctx, onLog, finalOutput, req.OnPermission, req.OnStateChange)

	getProfile := sess.getProfile

	handler := acp.FuncClientHandler{
		SessionUpdate: func(_ context.Context, note acp.SessionNotification) {
			u := note.Update
			switch u.SessionUpdate {
			case acp.SessionUpdateCurrentModeUpdate:
				sess.setCurrentModeID(u.CurrentModeID)
				sess.emitStateChange()
			case acp.SessionUpdateAvailableCommands:
				sess.setAvailableCommands(u.AvailableCommands)
				sess.emitStateChange()
			}
			chunks, outputDelta := getProfile().NormalizeSessionUpdate(u)
			if outputDelta != "" {
				sess.appendOutput(outputDelta)
			}
			for _, chunk := range chunks {
				sess.emitStructured(chunk.Stream, chunk.Kind, chunk.Text, chunk.Meta)
			}
		},
		RequestPermission: func(cbCtx context.Context, permReq acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
			prof := getProfile()
			sess.sinkMu.Lock()
			permHandler := sess.onPermission
			tCtx := sess.turnCtx
			sess.sinkMu.Unlock()

			if permHandler != nil {
				waitCtx := cbCtx
				if tCtx != nil {
					waitCtx = tCtx
				}
				prompt := prof.NormalizePermission(permReq)
				decision, err := permHandler(waitCtx, prompt)
				if err != nil {
					return acp.CancelPermission(), nil
				}
				if decision.Outcome == "selected" && strings.TrimSpace(decision.OptionID) != "" {
					return acp.SelectPermission(strings.TrimSpace(decision.OptionID)), nil
				}
				return acp.CancelPermission(), nil
			}

			resp := prof.DefaultAutoApproveOption(permReq)
			if resp.Outcome.Outcome == "selected" {
				optName := resp.Outcome.OptionID
				for _, opt := range permReq.Options {
					if opt.OptionID == resp.Outcome.OptionID && opt.Name != "" {
						optName = opt.Name
						break
					}
				}
				sess.emitLog("system", fmt.Sprintf("ACP permission auto-approved: %s (%s)", permReq.ToolCall.Title, optName))
			}
			return resp, nil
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
		ClientInfo:      &acp.Implementation{Name: "arbor", Version: "0.1.0"},
	})
	initCancel()
	if err != nil {
		sess.shutdown()
		return nil, false, fmt.Errorf("acp initialize failed: %w", err)
	}

	// Refine profile using the agent's reported AgentInfo (e.g. npx wrappers).
	resolvedProfile := ResolveACPClientProfile(bin, args, initResp.AgentInfo)
	sess.stateMu.Lock()
	sess.profile = resolvedProfile
	sess.stateMu.Unlock()

	supportsHTTPMCP := initResp.AgentCapabilities.SupportsHTTPMCP()
	mcpServers := buildACPMCPServers(req, supportsHTTPMCP)
	sess.supportsHTTP = supportsHTTPMCP
	sess.mcpCount = len(mcpServers)

	systemPromptVal := resolvedProfile.BuildSystemPrompt(req, initResp.AgentCapabilities, req.Interactive)

	// 2. session/load (if resuming & supported) or session/new
	sessionID := strings.TrimSpace(req.SessionID)
	sessCtx, sessCancel := context.WithTimeout(ctx, 15*time.Second)
	var sessErr error
	if sessionID != "" && initResp.AgentCapabilities != nil && initResp.AgentCapabilities.LoadSession {
		loadResp, err := spawned.LoadSession(sessCtx, acp.LoadSessionRequest{
			SessionID:    sessionID,
			Cwd:          cwd,
			MCPServers:   mcpServers,
			SystemPrompt: systemPromptVal,
		})
		sessErr = err
		if sessErr != nil {
			sessionID = ""
		} else if loadResp != nil {
			sess.setModes(loadResp.Modes)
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
			sess.setModes(newResp.Modes)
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
	serverName := "arbor-" + sanitizeServerKey(req.Agent.Name)

	if supportsHTTP && req.MCPServerURL != "" {
		return []acp.MCPServer{
			acp.NewHTTPMCPServer(serverName, req.MCPServerURL, acp.HTTPHeader{
				Name:  "Authorization",
				Value: "Bearer " + req.AgentToken,
			}),
		}
	}

	if req.ServerURL != "" {
		if arborBin := resolveArborCLIBinary(); arborBin != "" {
			return []acp.MCPServer{
				acp.NewStdioMCPServer(
					serverName,
					arborBin,
					[]string{"mcp", "--server", req.ServerURL, "--token", req.AgentToken},
				),
			}
		}
	}
	return []acp.MCPServer{}
}

func resolveArborCLIBinary() string {
	if envBin := strings.TrimSpace(os.Getenv("ARBOR_CLI_BIN")); envBin != "" {
		if abs, err := filepath.Abs(envBin); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}
	if resolved, err := exec.LookPath("arbor"); err == nil {
		if abs, err := filepath.Abs(resolved); err == nil {
			return abs
		}
		return resolved
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{"arbor", "arbor.exe"} {
			cand := filepath.Join(dir, name)
			if _, err := os.Stat(cand); err == nil {
				return cand
			}
		}
	}
	return ""
}
