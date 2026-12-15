package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-pty"
	"github.com/google/uuid"
	"github.com/songsong/arbor/backend/internal/domain"
)

const (
	defaultTerminalCols  = 120
	defaultTerminalRows  = 32
	terminalHistoryLimit = 512 * 1024
	terminalHistoryKeep  = 384 * 1024
	terminalIdleMarker   = 120 * time.Second
	terminalIdleCustom   = 30 * time.Second
)

var (
	// ErrTerminalNotRunning is returned when a terminal operation requires a live process.
	ErrTerminalNotRunning = errors.New("terminal session is not running")
	// ErrTerminalUnsupported is returned for runtimes that cannot be driven through a PTY terminal.
	ErrTerminalUnsupported = errors.New("terminal is only available for claude_code, codex, and custom_cmd runtimes")

	terminalAnsiRegexp = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(?:\x07|\x1b\\)|\x1b[@-_]`)
)

// IsTerminalRuntime reports whether the runtime can be hosted in a persistent PTY terminal.
func IsTerminalRuntime(runtimeType string) bool {
	switch runtimeType {
	case domain.RuntimeClaudeCode, domain.RuntimeCodex, domain.RuntimeCustomCmd:
		return true
	default:
		return false
	}
}

// IsTerminalAgent reports whether the agent has a runnable persistent terminal.
// A dedicated terminal_command takes precedence and allows ACP/remote agents to
// expose a manual CLI terminal without changing their chat runtime.
func IsTerminalAgent(agent domain.Agent) bool {
	return strings.TrimSpace(agent.TerminalCommand) != "" || IsTerminalRuntime(agent.RuntimeType)
}

// TerminalStatus is the externally visible state of one agent's terminal process.
type TerminalStatus struct {
	AgentID   string     `json:"agent_id"`
	Running   bool       `json:"running"`
	PID       int        `json:"pid,omitempty"`
	Command   string     `json:"command,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	ExitedAt  *time.Time `json:"exited_at,omitempty"`
	ExitCode  int        `json:"exit_code"`
	Cols      int        `json:"cols,omitempty"`
	Rows      int        `json:"rows,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// TerminalEvent is broadcast to raw terminal websocket subscribers.
type TerminalEvent struct {
	Type     string          `json:"type"` // state | output | history | exit | error
	Data     []byte          `json:"-"`
	Status   *TerminalStatus `json:"status,omitempty"`
	ExitCode int             `json:"exit_code"`
	Error    string          `json:"error,omitempty"`
}

type terminalAgentState struct {
	mu          sync.Mutex
	startMu     sync.Mutex
	session     *terminalSession
	status      TerminalStatus
	history     []byte
	subscribers map[int]chan TerminalEvent
	nextSubID   int
}

type terminalSession struct {
	st      *terminalAgentState
	pty     pty.Pty
	cmd     *pty.Cmd
	cleanup func()
	done    chan struct{}

	turnMu sync.Mutex

	sinkMu   sync.Mutex
	turnSink func([]byte)

	exitCode int
}

// TerminalManager owns one reusable PTY process per agent.
type TerminalManager struct {
	mu           sync.Mutex
	serverURL    string
	mcpServerURL string
	agents       map[string]*terminalAgentState

	// idleCustom/idleMarker control the fallback turn-completion heuristics.
	idleCustom time.Duration
	idleMarker time.Duration
}

func NewTerminalManager() *TerminalManager {
	return &TerminalManager{
		agents:     make(map[string]*terminalAgentState),
		idleCustom: terminalIdleCustom,
		idleMarker: terminalIdleMarker,
	}
}

// SetServerURL is used to inject Arbor MCP connection details into terminal processes.
func (m *TerminalManager) SetServerURL(baseURL string) {
	m.mu.Lock()
	m.serverURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	m.mu.Unlock()
}

func (m *TerminalManager) ServerURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.serverURL
}

func (m *TerminalManager) SetMCPServerURL(mcpURL string) {
	m.mu.Lock()
	m.mcpServerURL = strings.TrimRight(strings.TrimSpace(mcpURL), "/")
	m.mu.Unlock()
}

func (m *TerminalManager) MCPServerURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mcpServerURL != "" {
		return m.mcpServerURL
	}
	if m.serverURL != "" {
		return m.serverURL + "/mcp"
	}
	return ""
}

func (m *TerminalManager) state(agentID string) *terminalAgentState {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.agents[agentID]
	if !ok {
		st = &terminalAgentState{
			status:      TerminalStatus{AgentID: agentID},
			subscribers: make(map[int]chan TerminalEvent),
		}
		m.agents[agentID] = st
	}
	return st
}

func (m *TerminalManager) existingState(agentID string) *terminalAgentState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agents[agentID]
}

func copyTerminalStatus(st TerminalStatus) *TerminalStatus {
	cp := st
	return &cp
}

func clampTerminalSize(cols, rows int) (int, int) {
	if cols < 20 || cols > 400 {
		cols = defaultTerminalCols
	}
	if rows < 5 || rows > 200 {
		rows = defaultTerminalRows
	}
	return cols, rows
}

func appendTerminalHistory(dst, data []byte) []byte {
	dst = append(dst, data...)
	if len(dst) <= terminalHistoryLimit {
		return dst
	}
	trimmed := dst[len(dst)-terminalHistoryKeep:]
	out := make([]byte, len(trimmed))
	copy(out, trimmed)
	return out
}

func stripTerminalANSI(text string) string {
	text = terminalAnsiRegexp.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return text
}

func (st *terminalAgentState) broadcastLocked(ev TerminalEvent) {
	for _, ch := range st.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (st *terminalAgentState) closeSubscribersLocked() {
	for id, ch := range st.subscribers {
		delete(st.subscribers, id)
		close(ch)
	}
}

func (s *terminalSession) setSink(fn func([]byte)) {
	s.sinkMu.Lock()
	s.turnSink = fn
	s.sinkMu.Unlock()
}

func (s *terminalSession) notifySink(data []byte) {
	s.sinkMu.Lock()
	fn := s.turnSink
	s.sinkMu.Unlock()
	if fn != nil {
		fn(data)
	}
}

func (s *terminalSession) kill() {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return
	}
	killTerminalProcess(s.cmd.Process)
}

// Status returns the latest known state for an agent's terminal.
func (m *TerminalManager) Status(agentID string) TerminalStatus {
	st := m.existingState(agentID)
	if st == nil {
		return TerminalStatus{AgentID: agentID}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return *copyTerminalStatus(st.status)
}

// Running reports whether the agent currently has a live terminal process.
func (m *TerminalManager) Running(agentID string) bool {
	return m.Status(agentID).Running
}

// Start launches the agent terminal if needed, otherwise resizes and returns the live one.
func (m *TerminalManager) Start(agent domain.Agent, cols, rows int) (TerminalStatus, error) {
	if !IsTerminalAgent(agent) {
		return TerminalStatus{AgentID: agent.ID}, ErrTerminalUnsupported
	}
	cols, rows = clampTerminalSize(cols, rows)
	st := m.state(agent.ID)

	st.startMu.Lock()
	defer st.startMu.Unlock()

	st.mu.Lock()
	if st.session != nil && st.status.Running {
		sess := st.session
		st.mu.Unlock()
		_ = sess.pty.Resize(cols, rows)
		return m.Status(agent.ID), nil
	}
	st.session = nil
	st.status = TerminalStatus{AgentID: agent.ID, Cols: cols, Rows: rows}
	st.mu.Unlock()

	sess, status, err := m.spawn(agent, cols, rows)
	if err != nil {
		st.mu.Lock()
		st.status.Running = false
		st.status.Error = err.Error()
		st.broadcastLocked(TerminalEvent{
			Type:   "error",
			Error:  err.Error(),
			Status: copyTerminalStatus(st.status),
		})
		st.mu.Unlock()
		return TerminalStatus{AgentID: agent.ID, Error: err.Error()}, err
	}

	sess.st = st
	st.mu.Lock()
	st.session = sess
	st.status = status
	st.history = []byte("\r\n\x1b[90m[arbor] terminal started · " + status.Command + "\x1b[0m\r\n")
	st.broadcastLocked(TerminalEvent{
		Type:   "state",
		Status: copyTerminalStatus(st.status),
	})
	st.mu.Unlock()

	sess.startPumps(m)
	return status, nil
}

func shellTerminalAgent(sessionID, teamID, workDir, shellID string) domain.Agent {
	return domain.Agent{
		ID:              sessionID,
		TeamID:          teamID,
		Name:            "local-terminal",
		RuntimeType:     runtimeTerminalShell,
		TerminalCommand: shellID,
		WorkingDir:      strings.TrimSpace(workDir),
	}
}

// StartShell launches a plain local shell for the generic terminal panel.
// It deliberately ignores every agent runtime/terminal-command setting.
func (m *TerminalManager) StartShell(sessionID, teamID, workDir, shellID string, cols, rows int) (TerminalStatus, error) {
	shell, err := ResolveTerminalShell(shellID)
	if err != nil {
		return TerminalStatus{AgentID: sessionID}, err
	}
	m.evictTeamShellSessions(teamID, sessionID)
	return m.Start(shellTerminalAgent(sessionID, teamID, workDir, shell.ID), cols, rows)
}

// RestartShell restarts the generic local shell session.
func (m *TerminalManager) RestartShell(sessionID, teamID, workDir, shellID string, cols, rows int) (TerminalStatus, error) {
	if st := m.existingState(sessionID); st != nil {
		st.mu.Lock()
		sess := st.session
		st.mu.Unlock()
		if sess != nil {
			sess.kill()
			select {
			case <-sess.done:
			case <-time.After(4 * time.Second):
			}
		}
	}
	return m.StartShell(sessionID, teamID, workDir, shellID, cols, rows)
}

// evictTeamShellSessions stops other generic-shell sessions for the same team
// so switching shells does not leave orphaned processes behind.
func (m *TerminalManager) evictTeamShellSessions(teamID, keep string) {
	prefix := "shell:" + teamID + ":"
	legacy := "shell:" + teamID
	m.mu.Lock()
	ids := make([]string, 0, 2)
	for id := range m.agents {
		if id == keep {
			continue
		}
		if id == legacy || strings.HasPrefix(id, prefix) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Evict(id)
	}
}

// Restart stops the current terminal process and starts a fresh one.
func (m *TerminalManager) Restart(agent domain.Agent, cols, rows int) (TerminalStatus, error) {
	if st := m.existingState(agent.ID); st != nil {
		st.mu.Lock()
		sess := st.session
		st.mu.Unlock()
		if sess != nil {
			sess.kill()
			select {
			case <-sess.done:
			case <-time.After(4 * time.Second):
			}
		}
	}
	return m.Start(agent, cols, rows)
}

// Stop terminates the agent terminal process but keeps its scrollback/status.
func (m *TerminalManager) Stop(agentID string) {
	st := m.existingState(agentID)
	if st == nil {
		return
	}
	st.mu.Lock()
	sess := st.session
	st.mu.Unlock()
	if sess != nil {
		sess.kill()
	}
}

// Evict removes an agent terminal and terminates its process.
func (m *TerminalManager) Evict(agentID string) {
	m.mu.Lock()
	st := m.agents[agentID]
	delete(m.agents, agentID)
	m.mu.Unlock()
	if st != nil {
		st.mu.Lock()
		sess := st.session
		st.session = nil
		st.status.Running = false
		st.closeSubscribersLocked()
		st.mu.Unlock()
		if sess != nil {
			sess.kill()
		}
	}
}

// Write sends raw keyboard input to the terminal.
func (m *TerminalManager) Write(agentID string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	st := m.existingState(agentID)
	if st == nil {
		return ErrTerminalNotRunning
	}
	st.mu.Lock()
	sess := st.session
	running := st.status.Running
	st.mu.Unlock()
	if sess == nil || !running {
		return ErrTerminalNotRunning
	}
	_, err := sess.pty.Write(data)
	return err
}

// Resize updates the PTY window size.
func (m *TerminalManager) Resize(agentID string, cols, rows int) error {
	cols, rows = clampTerminalSize(cols, rows)
	st := m.existingState(agentID)
	if st == nil {
		return ErrTerminalNotRunning
	}
	st.mu.Lock()
	sess := st.session
	running := st.status.Running
	st.mu.Unlock()
	if sess == nil || !running {
		return ErrTerminalNotRunning
	}
	if err := sess.pty.Resize(cols, rows); err != nil {
		return err
	}
	st.mu.Lock()
	if st.session == sess {
		st.status.Cols = cols
		st.status.Rows = rows
	}
	st.mu.Unlock()
	return nil
}

// Subscribe registers a terminal event listener and returns current scrollback.
func (m *TerminalManager) Subscribe(agentID string) ([]byte, <-chan TerminalEvent, func()) {
	st := m.state(agentID)
	st.mu.Lock()
	id := st.nextSubID
	st.nextSubID++
	ch := make(chan TerminalEvent, 512)
	st.subscribers[id] = ch
	history := append([]byte(nil), st.history...)
	st.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			st.mu.Lock()
			if _, ok := st.subscribers[id]; ok {
				delete(st.subscribers, id)
				close(ch)
			}
			st.mu.Unlock()
		})
	}
	return history, ch, cancel
}

// Close terminates every terminal process known to the manager.
func (m *TerminalManager) Close() error {
	m.mu.Lock()
	states := make([]*terminalAgentState, 0, len(m.agents))
	for id, st := range m.agents {
		delete(m.agents, id)
		states = append(states, st)
	}
	m.mu.Unlock()

	for _, st := range states {
		st.mu.Lock()
		sess := st.session
		st.session = nil
		st.status.Running = false
		st.closeSubscribersLocked()
		st.mu.Unlock()
		if sess != nil {
			sess.kill()
		}
	}
	return nil
}

func (s *terminalSession) startPumps(m *TerminalManager) {
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := s.pty.Read(buf)
			if n > 0 {
				m.emitTerminalOutput(s, append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()

	go func() {
		_ = s.cmd.Wait()
		code := -1
		if s.cmd.ProcessState != nil {
			code = s.cmd.ProcessState.ExitCode()
		}
		if s.cleanup != nil {
			s.cleanup()
		}
		_ = s.pty.Close()
		m.finishTerminalSession(s, code)
	}()
}

func (m *TerminalManager) emitTerminalOutput(sess *terminalSession, data []byte) {
	if len(data) == 0 {
		return
	}
	sess.notifySink(data)
	st := sess.st
	st.mu.Lock()
	st.history = appendTerminalHistory(st.history, data)
	st.broadcastLocked(TerminalEvent{Type: "output", Data: data})
	st.mu.Unlock()
}

func (m *TerminalManager) finishTerminalSession(sess *terminalSession, code int) {
	st := sess.st
	st.mu.Lock()
	sess.exitCode = code
	if st.session == sess {
		now := time.Now().UTC()
		st.session = nil
		st.status.Running = false
		st.status.ExitedAt = &now
		st.status.ExitCode = code
		st.broadcastLocked(TerminalEvent{
			Type:     "exit",
			ExitCode: code,
			Status:   copyTerminalStatus(st.status),
		})
	}
	st.mu.Unlock()
	close(sess.done)
}

func (m *TerminalManager) spawn(agent domain.Agent, cols, rows int) (*terminalSession, TerminalStatus, error) {
	bin, args, env, workDir, cleanup, err := m.terminalCommand(agent)
	if err != nil {
		return nil, TerminalStatus{}, err
	}

	p, err := pty.New()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, TerminalStatus{}, fmt.Errorf("open pty: %w", err)
	}
	_ = p.Resize(cols, rows)

	cmd, err := preparePTYCommand(p, workDir, bin, args)
	if err != nil {
		_ = p.Close()
		if cleanup != nil {
			cleanup()
		}
		return nil, TerminalStatus{}, fmt.Errorf("start terminal process: %w", err)
	}
	cmd.Env = ensureTerminalEnv(env)
	cmd.Dir = workDir
	if err := cmd.Start(); err != nil {
		_ = p.Close()
		if cleanup != nil {
			cleanup()
		}
		return nil, TerminalStatus{}, fmt.Errorf("start terminal process: %w", err)
	}

	now := time.Now().UTC()
	command := strings.Join(append([]string{bin}, args...), " ")
	status := TerminalStatus{
		AgentID:   agent.ID,
		Running:   true,
		PID:       cmd.Process.Pid,
		Command:   command,
		StartedAt: &now,
		Cols:      cols,
		Rows:      rows,
	}
	sess := &terminalSession{
		pty:     p,
		cmd:     cmd,
		cleanup: cleanup,
		done:    make(chan struct{}),
	}
	return sess, status, nil
}

func (m *TerminalManager) terminalCommand(agent domain.Agent) (string, []string, []string, string, func(), error) {
	baseURL := m.ServerURL()
	mcpURL := m.MCPServerURL()
	req := RunRequest{
		Agent:        agent,
		ServerURL:    baseURL,
		MCPServerURL: mcpURL,
		AgentToken:   agent.Token,
		ExtraArgs:    agent.ExtraArgs,
		EnvOverrides: agent.EnvOverrides,
		WorkspaceDir: agent.WorkingDir,
	}

	workDir := strings.TrimSpace(agent.WorkingDir)
	if workDir != "" && agent.WorktreeEnabled {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		wt, _, err := EnsureWorktree(ctx, workDir, agent.Name)
		cancel()
		if err != nil {
			return "", nil, nil, "", nil, fmt.Errorf("prepare worktree: %w", err)
		}
		workDir = wt
	}
	if workDir != "" {
		if abs, err := filepath.Abs(workDir); err == nil {
			workDir = abs
		}
	}
	req.WorkspaceDir = workDir

	if agent.RuntimeType == runtimeTerminalShell {
		shell, err := ResolveTerminalShell(agent.TerminalCommand)
		if err != nil {
			return "", nil, nil, "", nil, err
		}
		return shell.Path, shell.Args, buildBaseEnv(req, ""), workDir, nil, nil
	}

	if custom := strings.TrimSpace(agent.TerminalCommand); custom != "" {
		mcpPath := ""
		cleanup := func() {}
		if strings.Contains(custom, "{{mcp_config}}") {
			path, cl, err := WriteTempMCPConfig(agent.Name, req.MCPServerURL, req.AgentToken)
			if err != nil {
				return "", nil, nil, "", nil, fmt.Errorf("write temp mcp config: %w", err)
			}
			mcpPath, cleanup = path, cl
		}
		replacer := strings.NewReplacer(
			"{{workspace}}", workDir,
			"{{server_url}}", baseURL,
			"{{mcp_url}}", mcpURL,
			"{{mcp_config}}", mcpPath,
			"{{agent_name}}", agent.Name,
			"{{agent_token}}", agent.Token,
			"{{binary_path}}", agent.BinaryPath,
		)
		commandLine := replacer.Replace(custom)
		bin, args := terminalShellCommand(commandLine)
		return bin, args, buildBaseEnv(req, mcpPath), workDir, cleanup, nil
	}

	bin := strings.TrimSpace(agent.BinaryPath)
	args := make([]string, 0, len(agent.ExtraArgs)+4)
	cleanup := func() {}
	var env []string

	switch agent.RuntimeType {
	case domain.RuntimeClaudeCode:
		if bin == "" {
			bin = "claude"
		}
		mcpPath, cl, err := WriteTempMCPConfig(agent.Name, req.MCPServerURL, req.AgentToken)
		if err != nil {
			return "", nil, nil, "", nil, fmt.Errorf("write temp mcp config: %w", err)
		}
		cleanup = cl
		if mcpPath != "" {
			args = append(args, "--mcp-config", mcpPath)
		}
		args = append(args, agent.ExtraArgs...)
		env = buildBaseEnv(req, mcpPath)
	case domain.RuntimeCodex:
		if bin == "" {
			bin = "codex"
		}
		if req.MCPServerURL != "" {
			serverKey := "arbor_" + strings.ReplaceAll(sanitizeServerKey(agent.Name), "-", "_")
			args = append(args,
				"-c", fmt.Sprintf(`mcp_servers.%s.url="%s"`, serverKey, req.MCPServerURL),
				"-c", fmt.Sprintf(`mcp_servers.%s.bearer_token_env_var="ARBOR_TOKEN"`, serverKey),
			)
		}
		args = append(args, agent.ExtraArgs...)
		env = buildBaseEnv(req, "")
	case domain.RuntimeCustomCmd:
		if bin == "" {
			return "", nil, nil, "", nil, fmt.Errorf("custom_cmd requires binary_path to be configured")
		}
		mcpPath, cl, err := WriteTempMCPConfig(agent.Name, req.MCPServerURL, req.AgentToken)
		if err != nil {
			return "", nil, nil, "", nil, fmt.Errorf("write temp mcp config: %w", err)
		}
		cleanup = cl
		replacer := strings.NewReplacer(
			"{{prompt}}", "",
			"{{workspace}}", workDir,
			"{{server_url}}", baseURL,
			"{{mcp_url}}", mcpURL,
			"{{mcp_config}}", mcpPath,
			"{{agent_name}}", agent.Name,
			"{{delivery_id}}", "",
		)
		for _, raw := range agent.ExtraArgs {
			args = append(args, replacer.Replace(raw))
		}
		env = buildBaseEnv(req, mcpPath)
	default:
		return "", nil, nil, "", nil, ErrTerminalUnsupported
	}

	return bin, args, env, workDir, cleanup, nil
}

func ensureTerminalEnv(env []string) []string {
	hasTerm := false
	hasColorTerm := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "TERM=") {
			hasTerm = true
		}
		if strings.HasPrefix(kv, "COLORTERM=") {
			hasColorTerm = true
		}
	}
	if !hasTerm {
		env = append(env, "TERM=xterm-256color")
	}
	if !hasColorTerm {
		env = append(env, "COLORTERM=truecolor")
	}
	return env
}

// SubmitPrompt injects a collaboration prompt into the live terminal and waits for the turn to finish.
func (m *TerminalManager) SubmitPrompt(
	ctx context.Context,
	agent domain.Agent,
	prompt string,
	onStart func(pid int),
	onLog func(LogChunk),
) (RunResult, error) {
	if !IsTerminalAgent(agent) {
		return RunResult{ExitCode: -1}, ErrTerminalUnsupported
	}
	st := m.existingState(agent.ID)
	if st == nil {
		return RunResult{ExitCode: -1}, ErrTerminalNotRunning
	}
	st.mu.Lock()
	sess := st.session
	status := *copyTerminalStatus(st.status)
	st.mu.Unlock()
	if sess == nil || !status.Running {
		return RunResult{ExitCode: -1}, ErrTerminalNotRunning
	}

	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()

	st.mu.Lock()
	stillLive := st.session == sess && st.status.Running
	st.mu.Unlock()
	if !stillLive {
		return RunResult{ExitCode: -1}, ErrTerminalNotRunning
	}

	if onStart != nil {
		onStart(status.PID)
	}

	marker := ""
	text := prompt
	if agent.RuntimeType != domain.RuntimeCustomCmd {
		suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
		marker = "__ARBOR_DONE_" + suffix + "__"
		text = prompt + "\n\n[Arbor control] When this turn is completely finished, print the completion token formed by concatenating `__ARBOR_DONE_` and `" +
			suffix + "__` on its own line. Do not print it before all work is done."
	}

	var outMu sync.Mutex
	var raw []byte
	var captured strings.Builder
	lastOutput := time.Now()
	wake := make(chan struct{}, 1)
	markerBytes := []byte(marker)

	sess.setSink(func(data []byte) {
		// Run logs are broadcast team-wide, so never persist agent tokens there.
		plain := stripTerminalANSI(RedactTokens(string(data)))
		outMu.Lock()
		raw = append(raw, data...)
		if len(raw) > 2*1024*1024 {
			raw = append([]byte(nil), raw[len(raw)-1024*1024:]...)
		}
		if plain != "" {
			captured.WriteString(plain)
		}
		lastOutput = time.Now()
		outMu.Unlock()
		if onLog != nil && strings.TrimSpace(plain) != "" {
			onLog(LogChunk{Stream: "stdout", Text: plain, Timestamp: time.Now().UTC()})
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer sess.setSink(nil)

	if onLog != nil {
		onLog(LogChunk{
			Stream:    "system",
			Text:      fmt.Sprintf("Injecting prompt into persistent terminal (pid=%d)", status.PID),
			Timestamp: time.Now().UTC(),
		})
	}

	var payload []byte
	if agent.RuntimeType == domain.RuntimeCustomCmd {
		payload = []byte(text + "\n")
	} else {
		// Bracketed paste keeps multi-line prompts in one piece for TUI agents.
		payload = []byte("\x1b[200~" + text + "\x1b[201~\r")
	}
	if _, err := sess.pty.Write(payload); err != nil {
		return RunResult{PID: status.PID, ExitCode: -1}, err
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	currentOutput := func() string {
		outMu.Lock()
		defer outMu.Unlock()
		return strings.TrimSpace(captured.String())
	}
	idleFor := func() time.Duration {
		outMu.Lock()
		defer outMu.Unlock()
		return time.Since(lastOutput)
	}
	markerSeen := func() bool {
		if len(markerBytes) == 0 {
			return false
		}
		outMu.Lock()
		defer outMu.Unlock()
		return bytes.Contains(raw, markerBytes)
	}
	finishSuccess := func(inferred bool) (RunResult, error) {
		out := currentOutput()
		if marker != "" {
			out = strings.TrimSpace(strings.ReplaceAll(out, marker, ""))
		}
		if onLog != nil {
			msg := "Terminal turn completed (completion marker observed)"
			if inferred {
				msg = "Terminal turn completed (inferred from output idle; completion marker not observed)"
			}
			onLog(LogChunk{Stream: "system", Text: msg, Timestamp: time.Now().UTC()})
		}
		return RunResult{
			PID:         status.PID,
			ExitCode:    0,
			FinalOutput: out,
		}, nil
	}

	for {
		select {
		case <-wake:
			if markerSeen() {
				return finishSuccess(false)
			}
		case <-ticker.C:
			if markerSeen() {
				return finishSuccess(false)
			}
			idle := idleFor()
			if agent.RuntimeType == domain.RuntimeCustomCmd {
				if m.idleCustom > 0 && idle > m.idleCustom {
					return finishSuccess(true)
				}
			} else if m.idleMarker > 0 && idle > m.idleMarker {
				return finishSuccess(true)
			}
		case <-sess.done:
			return RunResult{PID: status.PID, ExitCode: sess.exitCode, FinalOutput: currentOutput()},
				fmt.Errorf("terminal process exited (code %d)", sess.exitCode)
		case <-ctx.Done():
			_, _ = sess.pty.Write([]byte{0x03})
			return RunResult{PID: status.PID, ExitCode: -1, FinalOutput: currentOutput()}, ctx.Err()
		}
	}
}
