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
	plugins, err := s.accessPlugins.Render(access.RenderContext{
		Agent:      *agent,
		Team:       *team,
		ServerURL:  serverURL,
		MCPURL:     serverURL + "/mcp",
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
	return target.Sync(access.SyncContext{
		Agent:     *agent,
		Team:      *team,
		ServerURL: serverURL,
		MCPURL:    serverURL + "/mcp",
	})
}

func (s *Server) accessServerURL(c *gin.Context, override string) string {
	base := strings.TrimSpace(override)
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
