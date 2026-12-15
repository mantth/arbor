package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/songsong/ateam/backend/internal/access"
	"github.com/songsong/ateam/backend/internal/runtime"
)

func (s *Server) handleListLocalRuntimes(c *gin.Context) {
	reg := runtime.NewRegistry()
	if s.supervisor != nil && s.supervisor.Registry() != nil {
		reg = s.supervisor.Registry()
	}
	runtimes := reg.DetectAll(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"runtimes": runtimes})
}

func (s *Server) handleTestLocalRuntime(c *gin.Context) {
	var body struct {
		RuntimeType string `json:"runtime_type"`
		BinaryPath  string `json:"binary_path"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	reg := runtime.NewRegistry()
	if s.supervisor != nil && s.supervisor.Registry() != nil {
		reg = s.supervisor.Registry()
	}
	res, err := reg.Test(c.Request.Context(), body.RuntimeType, body.BinaryPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"runtime": res})
}

func (s *Server) handleListAgentRuns(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Query("agent_id")
	status := c.Query("status")
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))

	runs, err := s.hub.ListAgentRuns(c.Request.Context(), actor, teamID, agentID, status, limit, offset)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs})
}

func (s *Server) handleDeleteAgentRun(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	runID := c.Param("runID")

	if err := s.hub.DeleteAgentRun(c.Request.Context(), actor, teamID, runID); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "run_id": runID})
}

func (s *Server) handleClearAgentRuns(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Query("agent_id")
	status := c.Query("status")

	deleted, err := s.hub.ClearAgentRuns(c.Request.Context(), actor, teamID, agentID, status)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted": deleted})
}

func (s *Server) handleGetAgentRunLogs(c *gin.Context) {
	if s.supervisor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local dispatcher is not enabled"})
		return
	}
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	runID := c.Param("runID")

	logs, entries, err := s.supervisor.ReadRunLogBundle(c.Request.Context(), actor, teamID, runID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"run_id": runID, "logs": logs, "entries": entries})
}

func (s *Server) handleCancelAgentRun(c *gin.Context) {
	if s.supervisor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local dispatcher is not enabled"})
		return
	}
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	runID := c.Param("runID")

	if err := s.supervisor.CancelRun(c.Request.Context(), actor, teamID, runID); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "run_id": runID})
}

func (s *Server) handleDispatchAgent(c *gin.Context) {
	if s.supervisor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local dispatcher is not enabled"})
		return
	}
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")

	if err := s.supervisor.TriggerAgent(c.Request.Context(), actor, teamID, agentID); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"ok": true, "agent_id": agentID})
}

func (s *Server) handleListIDEClients(c *gin.Context) {
	if s.accessPlugins != nil {
		c.JSON(http.StatusOK, gin.H{"clients": s.accessPlugins.SyncTargets()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"clients": runtime.ListIDEClients()})
}

func (s *Server) handleSyncIDEConfig(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can sync local IDE configs"})
		return
	}
	var body struct {
		ClientType string `json:"client_type"`
		TeamID     string `json:"team_id"`
		AgentID    string `json:"agent_id"`
		ServerURL  string `json:"server_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	if err := s.hub.AssertTeamAccess(actor, body.TeamID); err != nil {
		writeServiceError(c, err)
		return
	}
	res, err := s.syncAgentAccess(c, body.TeamID, body.AgentID, body.ClientType, body.ServerURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Server) handleGetAgentAccess(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can view agent access configs"})
		return
	}
	if s.accessPlugins == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "access plugins are not available"})
		return
	}
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	team, err := s.hub.Store().GetTeam(c.Request.Context(), teamID)
	if err != nil {
		writeServiceError(c, err)
		return
	}

	serverURL := s.accessServerURL(c, "")
	mcpURL := s.accessMCPURL(c, "", serverURL)
	plugins, err := s.accessPlugins.Render(access.RenderContext{
		Agent:      *agent,
		Team:       *team,
		ServerURL:  serverURL,
		MCPURL:     mcpURL,
		BinaryPath: access.AteamBinaryPath(),
		Lang:       accessLang(c),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"plugins":      plugins,
		"sync_targets": s.accessPlugins.SyncTargets(),
	})
}

func (s *Server) handleSyncAgentAccess(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can sync local configs"})
		return
	}
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	var body struct {
		TargetID  string `json:"target_id"`
		ServerURL string `json:"server_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	res, err := s.syncAgentAccess(c, teamID, agentID, body.TargetID, body.ServerURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Server) syncAgentAccess(c *gin.Context, teamID, agentID, targetID, serverOverride string) (runtime.SyncResult, error) {
	if s.accessPlugins == nil {
		return runtime.SyncResult{}, errors.New("access plugins are not available")
	}
	targetID = strings.TrimSpace(targetID)
	target, ok := s.accessPlugins.SyncTarget(targetID)
	if !ok {
		return runtime.SyncResult{}, errors.New("unsupported access sync target: " + targetID)
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		return runtime.SyncResult{}, err
	}
	team, err := s.hub.Store().GetTeam(c.Request.Context(), teamID)
	if err != nil {
		return runtime.SyncResult{}, err
	}
	serverURL := s.accessServerURL(c, serverOverride)
	mcpURL := s.accessMCPURL(c, serverOverride, serverURL)
	return target.Sync(access.SyncContext{
		Agent:     *agent,
		Team:      *team,
		ServerURL: serverURL,
		MCPURL:    mcpURL,
	})
}

func (s *Server) accessServerURL(c *gin.Context, override string) string {
	base := strings.TrimSpace(override)
	if base == "" && s.mcpController != nil {
		st := s.mcpController.GetMCPSettings()
		if st.Fixed && strings.TrimSpace(st.BaseURL) != "" {
			base = st.BaseURL
		}
	}
	if base == "" && s.supervisor != nil {
		base = s.supervisor.ServerURL()
	}
	if base == "" {
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + c.Request.Host
	}
	base = strings.TrimRight(base, "/")
	base = strings.TrimSuffix(base, "/mcp")
	return base
}

func (s *Server) accessMCPURL(c *gin.Context, override, serverURL string) string {
	if strings.TrimSpace(override) == "" && s.mcpController != nil {
		st := s.mcpController.GetMCPSettings()
		if strings.TrimSpace(st.MCPURL) != "" {
			return st.MCPURL
		}
	}
	return strings.TrimRight(serverURL, "/") + "/mcp"
}

type MCPSettings struct {
	Port          int    `json:"port"`
	ActivePort    int    `json:"active_port"`
	BaseURL       string `json:"base_url"`
	MCPURL        string `json:"mcp_url"`
	Fixed         bool   `json:"fixed"`
	FallbackError string `json:"fallback_error,omitempty"`
}

type MCPSettingsController interface {
	GetMCPSettings() MCPSettings
	UpdateMCPPort(ctx context.Context, port int) (MCPSettings, error)
}

func (s *Server) handleGetMCPSettings(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can view MCP settings"})
		return
	}
	if s.mcpController != nil {
		c.JSON(http.StatusOK, s.mcpController.GetMCPSettings())
		return
	}
	baseURL := s.accessServerURL(c, "")
	c.JSON(http.StatusOK, MCPSettings{
		Port:    0,
		BaseURL: baseURL,
		MCPURL:  baseURL + "/mcp",
		Fixed:   false,
	})
}

func (s *Server) handleUpdateMCPSettings(c *gin.Context) {
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can update MCP settings"})
		return
	}
	if s.mcpController == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MCP port controller is not available"})
		return
	}
	var body struct {
		Port int `json:"port"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	if body.Port != 0 && (body.Port < 1024 || body.Port > 65535) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "port must be 0 (random) or between 1024 and 65535"})
		return
	}
	updated, err := s.mcpController.UpdateMCPPort(c.Request.Context(), body.Port)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

func accessLang(c *gin.Context) string {
	if strings.EqualFold(strings.TrimSpace(c.Query("lang")), "en") {
		return "en"
	}
	return "zh"
}

func (s *Server) handleGetAgentWorktree(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	st, err := runtime.GetWorktreeStatus(c.Request.Context(), agent.WorkingDir, agent.Name)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"worktree": st, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"worktree": st})
}

func (s *Server) handleRemoveAgentWorktree(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if err := runtime.RemoveWorktree(c.Request.Context(), agent.WorkingDir, agent.Name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleGetAgentDiff(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	summary, err := runtime.GetAgentDiffSummary(ctx, *agent)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"diff": summary})
}

func (s *Server) handleGetAgentFileDiff(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path query parameter is required"})
		return
	}
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	diff, err := runtime.GetAgentFileDiff(ctx, *agent, path)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"file": diff})
}

func (s *Server) handleListACPProfiles(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"profiles": runtime.DefaultACPClientRegistry().Profiles(),
	})
}

func (s *Server) handleGetAgentACPState(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	dmSessionID := c.Query("dm_session_id")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor != nil {
		state, err := s.supervisor.GetACPSessionState(c.Request.Context(), actor, teamID, agentID, dmSessionID)
		if err != nil {
			writeServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"state": state})
		return
	}
	agent, err := s.hub.Store().GetAgent(c.Request.Context(), teamID, agentID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"state": runtime.DefaultACPSessionState(*agent, ""),
	})
}

func (s *Server) handleSetAgentACPMode(c *gin.Context) {
	if s.supervisor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local dispatcher is not enabled"})
		return
	}
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	agentID := c.Param("agentID")
	var body struct {
		DMSessionID string `json:"dm_session_id"`
		ModeID      string `json:"mode_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	state, err := s.supervisor.SetACPSessionMode(c.Request.Context(), actor, teamID, agentID, body.DMSessionID, body.ModeID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"state": state})
}

func (s *Server) handleListACPPermissions(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor == nil {
		c.JSON(http.StatusOK, gin.H{"permissions": []any{}})
		return
	}
	perms := s.supervisor.ListPendingPermissions(
		teamID,
		strings.TrimSpace(c.Query("agent_id")),
		strings.TrimSpace(c.Query("dm_session_id")),
		strings.TrimSpace(c.Query("run_id")),
	)
	c.JSON(http.StatusOK, gin.H{"permissions": perms})
}

func (s *Server) handleRespondACPPermission(c *gin.Context) {
	if s.supervisor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "local dispatcher is not enabled"})
		return
	}
	actor := actorFromGin(c)
	if !actor.IsHuman() {
		c.JSON(http.StatusForbidden, gin.H{"error": "only human commander can respond to ACP permissions"})
		return
	}
	teamID := c.Param("teamID")
	permissionID := c.Param("permissionID")
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		writeServiceError(c, err)
		return
	}
	var body struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"option_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	perm, err := s.supervisor.RespondPermission(teamID, permissionID, body.Outcome, body.OptionID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"permission": perm})
}

