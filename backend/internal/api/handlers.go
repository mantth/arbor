package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/songsong/arbor/backend/internal/service"
)

func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":         "ok",
		"db_driver":      s.hub.Store().Driver(),
		"broker_backend": s.hub.Broker().Backend(),
	})
}

func (s *Server) handleMe(c *gin.Context) {
	actor := actorFromGin(c)
	resp := gin.H{
		"type":    actor.Type,
		"id":      actor.ID,
		"name":    actor.Name,
		"role":    actor.Role,
		"team_id": actor.TeamID,
	}
	if actor.Agent != nil {
		a := *actor.Agent
		a.Token = ""
		a.Online = s.hub.Broker().IsOnline(a.ID, a.LastSeenAt)
		resp["agent"] = a
	}
	c.JSON(http.StatusOK, resp)
}

func (s *Server) handleHeartbeat(c *gin.Context) {
	a, err := s.hub.Heartbeat(c.Request.Context(), actorFromGin(c))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	a.Token = ""
	c.JSON(http.StatusOK, a)
}

func (s *Server) handleOffline(c *gin.Context) {
	actor := actorFromGin(c)
	var in struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&in)
	if err := s.hub.MarkAgentOffline(c.Request.Context(), actor, in.Reason); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"online": false, "agent_id": actor.ID})
}

// ---------- Teams ----------

func (s *Server) handleListTeams(c *gin.Context) {
	teams, err := s.hub.ListTeams(c.Request.Context(), actorFromGin(c))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"teams": teams})
}

func (s *Server) handleCreateTeam(c *gin.Context) {
	var in service.CreateTeamInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	team, err := s.hub.CreateTeam(c.Request.Context(), actorFromGin(c), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, team)
}

func (s *Server) handleGetTeam(c *gin.Context) {
	team, err := s.hub.GetTeam(c.Request.Context(), actorFromGin(c), c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, team)
}

func (s *Server) handleUpdateTeam(c *gin.Context) {
	var in service.UpdateTeamInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	team, err := s.hub.UpdateTeam(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, team)
}

func (s *Server) handleDeleteTeam(c *gin.Context) {
	if err := s.hub.DeleteTeam(c.Request.Context(), actorFromGin(c), c.Param("teamID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Projects ----------

func (s *Server) handleListProjects(c *gin.Context) {
	projects, err := s.hub.ListProjects(c.Request.Context(), actorFromGin(c), c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"projects": projects})
}

func (s *Server) handleGetProject(c *gin.Context) {
	project, err := s.hub.GetProject(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("projectID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, project)
}

func (s *Server) handleCreateProject(c *gin.Context) {
	var in service.CreateProjectInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	project, err := s.hub.CreateProject(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, project)
}

func (s *Server) handleUpdateProject(c *gin.Context) {
	var in service.UpdateProjectInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	project, err := s.hub.UpdateProject(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("projectID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, project)
}

func (s *Server) handleDeleteProject(c *gin.Context) {
	if err := s.hub.DeleteProject(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("projectID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Team Custom Roles ----------

func (s *Server) handleListTeamRoles(c *gin.Context) {
	roles, err := s.hub.ListTeamRoles(c.Request.Context(), actorFromGin(c), c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"roles": roles})
}

func (s *Server) handleCreateTeamRole(c *gin.Context) {
	var in service.UpsertTeamRoleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	role, err := s.hub.CreateTeamRole(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, role)
}

func (s *Server) handleUpdateTeamRole(c *gin.Context) {
	var in service.UpsertTeamRoleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	role, err := s.hub.UpdateTeamRole(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("roleID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, role)
}

func (s *Server) handleDeleteTeamRole(c *gin.Context) {
	if err := s.hub.DeleteTeamRole(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("roleID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Chat Groups ----------

func (s *Server) handleListChatGroups(c *gin.Context) {
	groups, err := s.hub.ListChatGroups(c.Request.Context(), actorFromGin(c), c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"groups": groups})
}

func (s *Server) handleCreateChatGroup(c *gin.Context) {
	var in service.CreateChatGroupInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	group, err := s.hub.CreateChatGroup(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, group)
}

func (s *Server) handleUpdateChatGroup(c *gin.Context) {
	var in service.UpdateChatGroupInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	group, err := s.hub.UpdateChatGroup(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("groupID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, group)
}

func (s *Server) handleDeleteChatGroup(c *gin.Context) {
	if err := s.hub.DeleteChatGroup(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("groupID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Agents ----------

func (s *Server) handleListAgents(c *gin.Context) {
	agents, err := s.hub.ListAgents(c.Request.Context(), actorFromGin(c), c.Param("teamID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"agents": agents})
}

func (s *Server) handleCreateAgent(c *gin.Context) {
	var in service.CreateAgentInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	agent, err := s.hub.CreateAgent(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, agent)
}

func (s *Server) handleUpdateAgent(c *gin.Context) {
	var in service.UpdateAgentInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	agent, err := s.hub.UpdateAgent(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("agentID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.terminals != nil {
		s.terminals.Evict(agent.ID)
	}
	// An explicit session_id change (normally a reset to "") resets the shared
	// group/chatroom session without disturbing isolated DM sessions.
	if in.SessionID != nil && s.supervisor != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			reg.EvictAgentSession(agent.ID, "")
		}
	}
	c.JSON(http.StatusOK, agent)
}

func (s *Server) handleRotateAgentToken(c *gin.Context) {
	agent, err := s.hub.RotateAgentToken(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("agentID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.terminals != nil {
		s.terminals.Evict(agent.ID)
	}
	c.JSON(http.StatusOK, agent)
}

func (s *Server) handleDeleteAgent(c *gin.Context) {
	agentID := c.Param("agentID")
	if err := s.hub.DeleteAgent(c.Request.Context(), actorFromGin(c), c.Param("teamID"), agentID); err != nil {
		writeServiceError(c, err)
		return
	}
	if s.terminals != nil {
		s.terminals.Evict(agentID)
	}
	if s.supervisor != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			reg.EvictAgent(agentID)
		}
	}
	c.Status(http.StatusNoContent)
}

// ---------- DM Sessions ----------

func (s *Server) handleListDMSessions(c *gin.Context) {
	sessions, err := s.hub.ListDMSessions(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Query("agent_id"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"dm_sessions": sessions})
}

func (s *Server) handleCreateDMSession(c *gin.Context) {
	var in service.CreateDMSessionInput
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
			return
		}
	}
	sess, err := s.hub.CreateDMSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("agentID"),
		in,
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, sess)
}

func (s *Server) handleUpdateDMSession(c *gin.Context) {
	var in service.UpdateDMSessionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	sess, err := s.hub.UpdateDMSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
		in,
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, sess)
}

func (s *Server) handleDeleteDMSession(c *gin.Context) {
	sess, err := s.hub.DeleteDMSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor != nil && sess != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			reg.EvictAgentSession(sess.AgentID, "dm:"+sess.ID)
		}
	}
	c.Status(http.StatusNoContent)
}

// ---------- Group Sessions ----------

func (s *Server) handleListGroupSessions(c *gin.Context) {
	sessions, err := s.hub.ListGroupSessions(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Query("group_id"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"group_sessions": sessions})
}

func (s *Server) handleCreateGroupSession(c *gin.Context) {
	var in service.CreateGroupSessionInput
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
			return
		}
	}
	sess, err := s.hub.CreateGroupSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("groupID"),
		in,
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, sess)
}

func (s *Server) handleUpdateGroupSession(c *gin.Context) {
	var in service.UpdateGroupSessionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	sess, err := s.hub.UpdateGroupSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
		in,
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, sess)
}

func (s *Server) handleDeleteGroupSession(c *gin.Context) {
	sess, agentIDs, err := s.hub.DeleteGroupSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor != nil && sess != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			for _, agentID := range agentIDs {
				reg.EvictAgentSession(agentID, "group:"+sess.ID)
			}
		}
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) handleResetDMSession(c *gin.Context) {
	sess, err := s.hub.ResetDMSession(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor != nil && sess != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			reg.EvictAgentSession(sess.AgentID, "dm:"+sess.ID)
		}
	}
	c.JSON(http.StatusOK, sess)
}

func (s *Server) handleResetGroupSessionAgent(c *gin.Context) {
	agentID := c.Param("agentID")
	sess, err := s.hub.ResetGroupSessionAgent(
		c.Request.Context(),
		actorFromGin(c),
		c.Param("teamID"),
		c.Param("sessionID"),
		agentID,
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if s.supervisor != nil && sess != nil {
		if reg := s.supervisor.Registry(); reg != nil {
			reg.EvictAgentSession(agentID, "group:"+sess.ID)
		}
	}
	c.JSON(http.StatusOK, sess)
}

// ---------- Files ----------

func (s *Server) handleListFiles(c *gin.Context) {
	files, err := s.hub.ListFiles(c.Request.Context(), actorFromGin(c), c.Param("teamID"), service.ListFilesInput{
		Query:    c.Query("q"),
		Name:     c.Query("name"),
		Uploader: c.Query("uploader"),
		Limit:    parseIntQuery(c, "limit", 100),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"files": files})
}

func (s *Server) handleUploadFile(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	ct := c.GetHeader("Content-Type")

	if strings.HasPrefix(ct, "multipart/form-data") {
		header, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing 'file' form field"})
			return
		}
		file, err := header.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed to open uploaded file"})
			return
		}
		defer file.Close()

		name := c.PostForm("name")
		if name == "" {
			name = header.Filename
		}
		desc := c.PostForm("description")
		mime := header.Header.Get("Content-Type")
		if mime == "" {
			mime = "application/octet-stream"
		}
		af, err := s.hub.UploadFile(c.Request.Context(), actor, teamID, name, mime, desc, file)
		if err != nil {
			writeServiceError(c, err)
			return
		}
		c.JSON(http.StatusCreated, af)
		return
	}

	var in struct {
		Name          string `json:"name"`
		ContentType   string `json:"content_type"`
		Description   string `json:"description"`
		Content       string `json:"content"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 32<<20)).Decode(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json file upload payload"})
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file name is required"})
		return
	}
	var data []byte
	if in.ContentBase64 != "" {
		var err error
		data, err = base64.StdEncoding.DecodeString(in.ContentBase64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid base64 content"})
			return
		}
	} else {
		data = []byte(in.Content)
	}
	mime := in.ContentType
	if mime == "" {
		mime = "text/plain; charset=utf-8"
	}
	af, err := s.hub.UploadFile(c.Request.Context(), actor, teamID, in.Name, mime, in.Description, bytes.NewReader(data))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, af)
}

func (s *Server) handleGetFileMeta(c *gin.Context) {
	af, err := s.hub.GetFile(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("fileID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, af)
}

func (s *Server) handleDownloadFile(c *gin.Context) {
	af, err := s.hub.GetFile(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("fileID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	f, err := os.Open(af.StoragePath)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "stored file content missing"})
		return
	}
	defer f.Close()

	c.Header("Content-Type", af.ContentType)
	if c.Query("download") == "1" {
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", af.Name))
	} else {
		c.Header("Content-Disposition", fmt.Sprintf("inline; filename=%q", af.Name))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, f)
}

func (s *Server) handleDeleteFile(c *gin.Context) {
	if err := s.hub.DeleteFile(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("fileID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Messages ----------

func (s *Server) handleListMessages(c *gin.Context) {
	groupID := c.Query("group_id")
	groupSessionID := c.Query("group_session_id")
	dmSessionID := c.Query("dm_session_id")
	msgs, err := s.hub.ListMessages(c.Request.Context(), actorFromGin(c), c.Param("teamID"), service.ListMessagesInput{
		GroupID:        groupID,
		GroupSessionID: groupSessionID,
		DMSessionID:    dmSessionID,
		GeneralOnly:    strings.TrimSpace(groupID) == "",
		Project:     c.Query("project"),
		Query:       c.Query("q"),
		Kind:        c.Query("kind"),
		Sender:      c.Query("sender"),
		SinceSeq:    parseInt64Query(c, "since_seq", 0),
		BeforeSeq:   parseInt64Query(c, "before_seq", 0),
		Limit:       parseIntQuery(c, "limit", 50),
		ParentID:    c.Query("parent_id"),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"messages": msgs})
}

func (s *Server) handleSendMessage(c *gin.Context) {
	var in service.SendMessageInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	msg, err := s.hub.SendMessage(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, msg)
}

func (s *Server) handleGetMessage(c *gin.Context) {
	msg, err := s.hub.GetMessage(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("messageID"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, msg)
}

func (s *Server) handleUpdateMessage(c *gin.Context) {
	var in service.UpdateMessageInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	msg, err := s.hub.UpdateMessage(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("messageID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, msg)
}

func (s *Server) handleDeleteMessage(c *gin.Context) {
	if err := s.hub.DeleteMessage(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("messageID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Durable Inbox ----------

func (s *Server) handlePollInbox(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Param("teamID")
	targetAgentID := c.Query("agent_id")
	project := c.Query("project")
	sinceSeq := parseInt64Query(c, "since_seq", 0)
	limit := parseIntQuery(c, "limit", 30)
	includeAcked := c.Query("include_acked") == "true" || c.Query("replay") == "true"
	includeLeased := c.Query("include_leased") != "false"
	peek := c.Query("peek") == "true"

	items, err := s.hub.PollInboxFiltered(
		c.Request.Context(), actor, teamID, targetAgentID, project,
		sinceSeq, includeAcked, includeLeased, limit, !peek && !actor.IsHuman(),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAckDelivery(c *gin.Context) {
	var in struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	d, err := s.hub.AckDelivery(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("deliveryID"), in.Note)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (s *Server) handleNackDelivery(c *gin.Context) {
	var in struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	d, err := s.hub.NackDelivery(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("deliveryID"), in.Note)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// ---------- Approvals ----------

func (s *Server) handleListApprovals(c *gin.Context) {
	status := c.Query("status")
	limit := parseIntQuery(c, "limit", 50)
	apps, err := s.hub.ListApprovals(c.Request.Context(), actorFromGin(c), c.Param("teamID"), status, limit)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"approvals": apps})
}

func (s *Server) handleReviewApproval(c *gin.Context) {
	var in service.ReviewApprovalInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	ap, err := s.hub.ReviewApproval(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("approvalID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, ap)
}

func (s *Server) handleDeleteApproval(c *gin.Context) {
	if err := s.hub.DeleteApproval(c.Request.Context(), actorFromGin(c), c.Param("teamID"), c.Param("approvalID")); err != nil {
		writeServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Bidirectional Feedback ----------

func (s *Server) handleListFeedbacks(c *gin.Context) {
	fbs, err := s.hub.ListFeedbacks(
		c.Request.Context(), actorFromGin(c),
		c.Param("teamID"),
		c.Query("message_id"),
		c.Query("file_id"),
	)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"feedbacks": fbs})
}

func (s *Server) handleCreateFeedback(c *gin.Context) {
	var in service.CreateFeedbackInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json body"})
		return
	}
	fb, err := s.hub.CreateFeedback(c.Request.Context(), actorFromGin(c), c.Param("teamID"), in)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, fb)
}

// ---------- Query Helpers ----------

func parseIntQuery(c *gin.Context, key string, fallback int) int {
	if v := c.Query(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func parseInt64Query(c *gin.Context, key string, fallback int64) int64 {
	if v := c.Query(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}
