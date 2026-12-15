package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/songsong/ateam/backend/internal/access"
	"github.com/songsong/ateam/backend/internal/dispatcher"
	"github.com/songsong/ateam/backend/internal/domain"
	ateammcp "github.com/songsong/ateam/backend/internal/mcp"
	"github.com/songsong/ateam/backend/internal/runtime"
	"github.com/songsong/ateam/backend/internal/service"
)

type ctxKey string

const (
	actorCtxKey ctxKey = "actor"
	actorGinKey        = "ateam.actor"
)

type Server struct {
	hub             *service.Hub
	supervisor      *dispatcher.Supervisor
	terminals       *runtime.TerminalManager
	accessPlugins   *access.Registry
	mcpController   MCPSettingsController
	adminToken      string
	frontendDistDir string
	engine          *gin.Engine
	mcpRouter       *ateammcp.PushRouter
}

func NewServer(hub *service.Hub, adminToken, frontendDistDir string) *Server {
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}

	engine := gin.New()
	engine.Use(gin.Recovery())

	s := &Server{
		hub:             hub,
		adminToken:      adminToken,
		frontendDistDir: frontendDistDir,
		engine:          engine,
		mcpRouter:       ateammcp.NewPushRouter(hub),
	}
	accessRegistry := access.NewRegistry()
	// Invalid manifest files are skipped; the built-in plugins remain usable.
	_ = accessRegistry.LoadManifests(access.DefaultManifestDir())
	s.accessPlugins = accessRegistry
	engine.Use(s.corsMiddleware())
	s.registerRoutes()
	return s
}

func (s *Server) SetSupervisor(sup *dispatcher.Supervisor) {
	s.supervisor = sup
}

func (s *Server) SetTerminalManager(terminals *runtime.TerminalManager) {
	s.terminals = terminals
}

func (s *Server) SetMCPController(ctrl MCPSettingsController) {
	s.mcpController = ctrl
}

func (s *Server) Close() {
	if s.mcpRouter != nil {
		s.mcpRouter.Close()
	}
}

func (s *Server) Engine() *gin.Engine {
	return s.engine
}

func (s *Server) Handler() http.Handler {
	return s.engine
}

func (s *Server) registerRoutes() {
	// Health & System Info (public)
	s.engine.GET("/api/v1/health", s.handleHealth)

	// Authenticated REST & WebSocket API group
	v1 := s.engine.Group("/api/v1", s.authMiddleware())
	{
		// Caller identity & real-time presence
		v1.GET("/me", s.handleMe)
		v1.POST("/heartbeat", s.handleHeartbeat)
		v1.POST("/offline", s.handleOffline)

		// Local runtime discovery, IDE config sync & testing
		v1.GET("/local/runtimes", s.handleListLocalRuntimes)
		v1.GET("/local/acp-profiles", s.handleListACPProfiles)
		v1.GET("/local/terminal-shells", s.handleListTerminalShells)
		v1.POST("/local/runtimes/test", s.handleTestLocalRuntime)
		v1.GET("/local/ide-clients", s.handleListIDEClients)
		v1.POST("/local/ide-config/sync", s.handleSyncIDEConfig)
		v1.GET("/local/mcp-settings", s.handleGetMCPSettings)
		v1.PUT("/local/mcp-settings", s.handleUpdateMCPSettings)
		v1.GET("/teams/:teamID/agents/:agentID/access", s.handleGetAgentAccess)
		v1.POST("/teams/:teamID/agents/:agentID/access/sync", s.handleSyncAgentAccess)

		// Teams
		v1.GET("/teams", s.handleListTeams)
		v1.POST("/teams", s.handleCreateTeam)
		v1.GET("/teams/:teamID", s.handleGetTeam)
		v1.PATCH("/teams/:teamID", s.handleUpdateTeam)
		v1.DELETE("/teams/:teamID", s.handleDeleteTeam)

		// Team Custom Roles
		v1.GET("/teams/:teamID/roles", s.handleListTeamRoles)
		v1.POST("/teams/:teamID/roles", s.handleCreateTeamRole)
		v1.PATCH("/teams/:teamID/roles/:roleID", s.handleUpdateTeamRole)
		v1.DELETE("/teams/:teamID/roles/:roleID", s.handleDeleteTeamRole)

		// Projects (team-scoped collaboration containers)
		v1.GET("/teams/:teamID/projects", s.handleListProjects)
		v1.POST("/teams/:teamID/projects", s.handleCreateProject)
		v1.GET("/teams/:teamID/projects/:projectID", s.handleGetProject)
		v1.PATCH("/teams/:teamID/projects/:projectID", s.handleUpdateProject)
		v1.DELETE("/teams/:teamID/projects/:projectID", s.handleDeleteProject)

		// Chat Groups (named persistent group conversations)
		v1.GET("/teams/:teamID/groups", s.handleListChatGroups)
		v1.POST("/teams/:teamID/groups", s.handleCreateChatGroup)
		v1.PATCH("/teams/:teamID/groups/:groupID", s.handleUpdateChatGroup)
		v1.DELETE("/teams/:teamID/groups/:groupID", s.handleDeleteChatGroup)

		// Group Sessions (ATeam-side conversation threads inside chat groups)
		v1.GET("/teams/:teamID/group-sessions", s.handleListGroupSessions)
		v1.POST("/teams/:teamID/groups/:groupID/sessions", s.handleCreateGroupSession)
		v1.PATCH("/teams/:teamID/group-sessions/:sessionID", s.handleUpdateGroupSession)
		v1.POST("/teams/:teamID/group-sessions/:sessionID/agents/:agentID/reset", s.handleResetGroupSessionAgent)
		v1.DELETE("/teams/:teamID/group-sessions/:sessionID", s.handleDeleteGroupSession)

		// DM Sessions (ATeam-side private conversation threads per agent)
		v1.GET("/teams/:teamID/dm-sessions", s.handleListDMSessions)
		v1.POST("/teams/:teamID/agents/:agentID/dm-sessions", s.handleCreateDMSession)
		v1.PATCH("/teams/:teamID/dm-sessions/:sessionID", s.handleUpdateDMSession)
		v1.POST("/teams/:teamID/dm-sessions/:sessionID/reset", s.handleResetDMSession)
		v1.DELETE("/teams/:teamID/dm-sessions/:sessionID", s.handleDeleteDMSession)

		// Agents
		v1.GET("/teams/:teamID/agents", s.handleListAgents)
		v1.POST("/teams/:teamID/agents", s.handleCreateAgent)
		v1.PATCH("/teams/:teamID/agents/:agentID", s.handleUpdateAgent)
		v1.POST("/teams/:teamID/agents/:agentID/rotate-token", s.handleRotateAgentToken)
		v1.POST("/teams/:teamID/agents/:agentID/dispatch", s.handleDispatchAgent)
		v1.GET("/teams/:teamID/agents/:agentID/worktree", s.handleGetAgentWorktree)
		v1.DELETE("/teams/:teamID/agents/:agentID/worktree", s.handleRemoveAgentWorktree)
		v1.GET("/teams/:teamID/agents/:agentID/acp-state", s.handleGetAgentACPState)
		v1.POST("/teams/:teamID/agents/:agentID/acp-mode", s.handleSetAgentACPMode)

		// Agent workspace file diff (working tree + isolated worktree branch)
		v1.GET("/teams/:teamID/agents/:agentID/diff", s.handleGetAgentDiff)
		v1.GET("/teams/:teamID/agents/:agentID/diff/file", s.handleGetAgentFileDiff)
		v1.DELETE("/teams/:teamID/agents/:agentID", s.handleDeleteAgent)

		// Interactive ACP permission approvals
		v1.GET("/teams/:teamID/acp/permissions", s.handleListACPPermissions)
		v1.POST("/teams/:teamID/acp/permissions/:permissionID/respond", s.handleRespondACPPermission)

		// Local Agent Execution Runs
		v1.GET("/teams/:teamID/runs", s.handleListAgentRuns)
		v1.DELETE("/teams/:teamID/runs", s.handleClearAgentRuns)
		v1.GET("/teams/:teamID/runs/:runID/logs", s.handleGetAgentRunLogs)
		v1.POST("/teams/:teamID/runs/:runID/cancel", s.handleCancelAgentRun)
		v1.DELETE("/teams/:teamID/runs/:runID", s.handleDeleteAgentRun)

		// Persistent agent terminals (private-chat CLI mode) + generic local shell.
		v1.GET("/teams/:teamID/terminals", s.handleListAgentTerminals)
		v1.GET("/teams/:teamID/terminal", s.handleTeamTerminalWS)
		v1.GET("/teams/:teamID/agents/:agentID/terminal", s.handleAgentTerminalWS)

		// Files (Collaboration Artifacts)
		v1.GET("/teams/:teamID/files", s.handleListFiles)
		v1.POST("/teams/:teamID/files", s.handleUploadFile)
		v1.GET("/teams/:teamID/files/:fileID", s.handleGetFileMeta)
		v1.GET("/teams/:teamID/files/:fileID/content", s.handleDownloadFile)
		v1.DELETE("/teams/:teamID/files/:fileID", s.handleDeleteFile)

		// Messages
		v1.GET("/teams/:teamID/messages", s.handleListMessages)
		v1.POST("/teams/:teamID/messages", s.handleSendMessage)
		v1.GET("/teams/:teamID/messages/:messageID", s.handleGetMessage)
		v1.PATCH("/teams/:teamID/messages/:messageID", s.handleUpdateMessage)
		v1.DELETE("/teams/:teamID/messages/:messageID", s.handleDeleteMessage)

		// Durable Inbox (Offline/Online Redelivery & Ack)
		v1.GET("/teams/:teamID/inbox", s.handlePollInbox)
		v1.POST("/teams/:teamID/deliveries/:deliveryID/ack", s.handleAckDelivery)
		v1.POST("/teams/:teamID/deliveries/:deliveryID/nack", s.handleNackDelivery)

		// Approvals
		v1.GET("/teams/:teamID/approvals", s.handleListApprovals)
		v1.POST("/teams/:teamID/approvals/:approvalID/review", s.handleReviewApproval)
		v1.DELETE("/teams/:teamID/approvals/:approvalID", s.handleDeleteApproval)

		// Bidirectional Feedback & Suggestions
		v1.GET("/teams/:teamID/feedbacks", s.handleListFeedbacks)
		v1.POST("/teams/:teamID/feedbacks", s.handleCreateFeedback)

		// Real-time WebSocket stream (accepts ?token=... or Authorization header)
		v1.GET("/ws", s.handleWS)
	}

	// Official MCP Streamable HTTP endpoints:
	// - /mcp: Stateful (Mcp-Session-Id + GET SSE + POST + DELETE, compatible with 2025-03-26/06-18 & 2026-07-28)
	// - /mcp/stateless: Stateless (no Mcp-Session-Id required; supports 2026-07-28 POST subscriptions/listen SSE push)
	s.engine.Any("/mcp", s.authMiddleware(), s.newMCPHTTPHandler())
	s.engine.Any("/mcp/stateless", s.authMiddleware(), s.newMCPStatelessHTTPHandler())

	// Optional static frontend SPA fallback
	s.engine.NoRoute(s.handleSPAFallback)
}

func (s *Server) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := extractToken(c)
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing authentication token"})
			return
		}

		// Human Commander token
		if s.adminToken != "" && token == s.adminToken {
			name := strings.TrimSpace(c.GetHeader("X-Actor-Name"))
			if name == "" {
				name = "Human Commander"
			}
			actor := domain.Actor{
				Type: domain.ActorHuman,
				ID:   "human_commander",
				Name: name,
				Role: "commander",
			}
			setActor(c, actor)
			c.Next()
			return
		}

		// Agent token (strictly bound to one team)
		agent, err := s.hub.Store().GetAgentByToken(c.Request.Context(), token)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid authentication token"})
			return
		}
		actor := domain.Actor{
			Type:   domain.ActorAgent,
			ID:     agent.ID,
			Name:   agent.Name,
			Role:   agent.Role,
			TeamID: agent.TeamID,
			Agent:  agent,
		}
		setActor(c, actor)
		c.Next()
	}
}

func setActor(c *gin.Context, actor domain.Actor) {
	c.Set(actorGinKey, actor)
	ctx := context.WithValue(c.Request.Context(), actorCtxKey, actor)
	c.Request = c.Request.WithContext(ctx)
}

func actorFromGin(c *gin.Context) domain.Actor {
	if v, ok := c.Get(actorGinKey); ok {
		if a, ok := v.(domain.Actor); ok {
			return a
		}
	}
	return actorFromCtx(c.Request.Context())
}

func actorFromCtx(ctx context.Context) domain.Actor {
	if a, ok := ctx.Value(actorCtxKey).(domain.Actor); ok {
		return a
	}
	return domain.Actor{}
}

func extractToken(c *gin.Context) string {
	authz := strings.TrimSpace(c.GetHeader("Authorization"))
	if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	if tok := strings.TrimSpace(c.GetHeader("X-ATeam-Token")); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(c.Query("token")); tok != "" {
		return tok
	}
	return ""
}

func (s *Server) corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-ATeam-Token, X-Actor-Name, Mcp-Session-Id, MCP-Protocol-Version, Mcp-Method, Mcp-Name, Last-Event-ID")
		c.Header("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func (s *Server) handleSPAFallback(c *gin.Context) {
	p := c.Request.URL.Path
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/mcp") {
		c.JSON(http.StatusNotFound, gin.H{"error": "endpoint not found"})
		return
	}
	if s.frontendDistDir == "" {
		c.JSON(http.StatusOK, gin.H{"service": "ateam-server", "status": "ok"})
		return
	}
	clean := filepath.Clean(p)
	candidate := filepath.Join(s.frontendDistDir, clean)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		c.File(candidate)
		return
	}
	indexPath := filepath.Join(s.frontendDistDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		c.File(indexPath)
		return
	}
	c.JSON(http.StatusOK, gin.H{"service": "ateam-server", "status": "ok"})
}

func writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrBadRequest):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}
