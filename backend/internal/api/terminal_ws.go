package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/songsong/arbor/backend/internal/runtime"
)

type terminalWSMessage struct {
	Type     string                  `json:"type"`
	Data     string                  `json:"data,omitempty"`
	Cols     int                     `json:"cols,omitempty"`
	Rows     int                     `json:"rows,omitempty"`
	Status   *runtime.TerminalStatus `json:"status,omitempty"`
	ExitCode int                     `json:"exit_code"`
	Error    string                  `json:"error,omitempty"`
}

// handleListTerminalShells probes the interactive shells installed on the host.
func (s *Server) handleListTerminalShells(c *gin.Context) {
	if !actorFromGin(c).IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "terminal access is restricted to the Human Commander"})
		return
	}
	c.JSON(http.StatusOK, runtime.ListTerminalShells())
}

// handleListAgentTerminals returns PTY status for every CLI agent in the team.
func (s *Server) handleListAgentTerminals(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "terminal access is restricted to the Human Commander"})
		return
	}
	if s.terminals == nil {
		c.JSON(http.StatusOK, gin.H{"terminals": []runtime.TerminalStatus{}})
		return
	}
	agents, err := s.hub.ListAgents(c.Request.Context(), actor, c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	out := make([]runtime.TerminalStatus, 0, len(agents))
	for _, a := range agents {
		if runtime.IsTerminalAgent(a) {
			out = append(out, s.terminals.Status(a.ID))
		}
	}
	c.JSON(http.StatusOK, gin.H{"terminals": out})
}

// handleAgentTerminalWS attaches a browser xterm.js client to an agent's persistent PTY.
func (s *Server) handleAgentTerminalWS(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "terminal access is restricted to the Human Commander"})
		return
	}
	if s.terminals == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local terminal manager is disabled on this server"})
		return
	}

	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	ctx := c.Request.Context()
	agent, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if !runtime.IsTerminalAgent(*agent) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "terminal is only available for CLI agents or agents with terminal_command configured"})
		return
	}
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}

	// Reload the agent on every start/restart so runtime and terminal-command
	// edits saved while this websocket is connected take effect immediately.
	start := func(cols, rows int) (runtime.TerminalStatus, error) {
		fresh, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
		if err != nil {
			return runtime.TerminalStatus{AgentID: agentID}, err
		}
		return s.terminals.Start(*fresh, cols, rows)
	}
	restart := func(cols, rows int) (runtime.TerminalStatus, error) {
		fresh, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
		if err != nil {
			return runtime.TerminalStatus{AgentID: agentID}, err
		}
		return s.terminals.Restart(*fresh, cols, rows)
	}
	s.serveTerminalWS(c, agentID, start, restart)
}

// handleTeamTerminalWS attaches xterm.js to a generic local shell independent
// of any agent. It never reads agent runtime or terminal-command settings.
func (s *Server) handleTeamTerminalWS(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "terminal access is restricted to the Human Commander"})
		return
	}
	if s.terminals == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local terminal manager is disabled on this server"})
		return
	}
	teamID := c.Param("teamID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	shell, err := runtime.ResolveTerminalShell(c.Query("shell"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sessionID := "shell:" + teamID + ":" + shell.ID
	start := func(cols, rows int) (runtime.TerminalStatus, error) {
		return s.terminals.StartShell(sessionID, teamID, "", shell.ID, cols, rows)
	}
	restart := func(cols, rows int) (runtime.TerminalStatus, error) {
		return s.terminals.RestartShell(sessionID, teamID, "", shell.ID, cols, rows)
	}
	s.serveTerminalWS(c, sessionID, start, restart)
}

type terminalLauncher func(cols, rows int) (runtime.TerminalStatus, error)

func (s *Server) serveTerminalWS(c *gin.Context, sessionID string, start, restart terminalLauncher) {
	conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	history, events, unsubscribe := s.terminals.Subscribe(sessionID)
	defer unsubscribe()

	writeJSON := func(msg terminalWSMessage) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteJSON(msg); err != nil {
			return false
		}
		return true
	}

	// Initial state + scrollback replay.
	if !writeJSON(terminalWSMessage{Type: "state", Status: statusPtr(s.terminals.Status(sessionID))}) {
		return
	}
	if len(history) > 0 {
		if !writeJSON(terminalWSMessage{Type: "history", Data: base64.StdEncoding.EncodeToString(history)}) {
			return
		}
	}

	cmdCh := make(chan terminalWSMessage, 16)
	doneCh := make(chan struct{})
	defer close(doneCh)

	go func() {
		for {
			var msg terminalWSMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			select {
			case cmdCh <- msg:
			case <-doneCh:
				return
			}
		}
	}()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	sendErr := func(err error) {
		if err == nil {
			return
		}
		writeJSON(terminalWSMessage{Type: "error", Error: err.Error()})
	}
	// Input/resize are expected before the PTY has been started and after it exits.
	sendIOErr := func(err error) {
		if err == nil || errors.Is(err, runtime.ErrTerminalNotRunning) {
			return
		}
		writeJSON(terminalWSMessage{Type: "error", Error: err.Error()})
	}

	for {
		select {
		case <-doneCh:
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			out := terminalWSMessage{Type: ev.Type, ExitCode: ev.ExitCode, Error: ev.Error, Status: ev.Status}
			if len(ev.Data) > 0 {
				out.Data = base64.StdEncoding.EncodeToString(ev.Data)
			}
			if !writeJSON(out) {
				return
			}
		case msg := <-cmdCh:
			switch msg.Type {
			case "start":
				status, err := start(msg.Cols, msg.Rows)
				sendErr(err)
				if err == nil {
					writeJSON(terminalWSMessage{Type: "state", Status: statusPtr(status)})
				}
			case "restart":
				status, err := restart(msg.Cols, msg.Rows)
				sendErr(err)
				if err == nil {
					writeJSON(terminalWSMessage{Type: "state", Status: statusPtr(status)})
				}
			case "stop":
				s.terminals.Stop(sessionID)
			case "input":
				data, err := base64.StdEncoding.DecodeString(msg.Data)
				if err != nil {
					sendErr(err)
					continue
				}
				sendIOErr(s.terminals.Write(sessionID, data))
			case "resize":
				sendIOErr(s.terminals.Resize(sessionID, msg.Cols, msg.Rows))
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func statusPtr(st runtime.TerminalStatus) *runtime.TerminalStatus {
	return &st
}
