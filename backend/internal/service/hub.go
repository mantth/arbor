package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/songsong/arbor/backend/internal/broker"
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/store"
)

var (
	ErrForbidden  = errors.New("forbidden")
	ErrBadRequest = errors.New("bad request")
	ErrNotFound   = store.ErrNotFound
	ErrConflict   = store.ErrConflict
)

type Hub struct {
	store        *store.Store
	broker       *broker.Broker
	storageDir   string
	leaseTimeout time.Duration
}

func NewHub(st *store.Store, br *broker.Broker, storageDir string, leaseTimeout time.Duration) (*Hub, error) {
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}
	if leaseTimeout <= 0 {
		leaseTimeout = 5 * time.Minute
	}
	return &Hub{
		store:        st,
		broker:       br,
		storageDir:   storageDir,
		leaseTimeout: leaseTimeout,
	}, nil
}

func (h *Hub) Broker() *broker.Broker { return h.broker }
func (h *Hub) Store() *store.Store    { return h.store }

func (h *Hub) AssertTeamAccess(actor domain.Actor, teamID string) error {
	if actor.IsHuman() {
		return nil
	}
	if actor.TeamID == "" || actor.TeamID != teamID {
		return fmt.Errorf("%w: cross-team access denied", ErrForbidden)
	}
	return nil
}

// ---------- Teams ----------

type CreateTeamInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
}

func (h *Hub) CreateTeam(ctx context.Context, actor domain.Actor, in CreateTeamInput) (*domain.Team, error) {
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only human commander can create teams", ErrForbidden)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: team name is required", ErrBadRequest)
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		slug = slugify(name)
	}
	now := time.Now().UTC()
	t := &domain.Team{
		ID:          "team_" + shortUUID(),
		Name:        name,
		Slug:        slug,
		Description: strings.TrimSpace(in.Description),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := h.store.CreateTeam(ctx, t); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	h.broker.Publish(domain.Event{Type: "team.created", TeamID: t.ID, Payload: t})
	return t, nil
}

func (h *Hub) ListTeams(ctx context.Context, actor domain.Actor) ([]domain.Team, error) {
	if !actor.IsHuman() {
		t, err := h.store.GetTeam(ctx, actor.TeamID)
		if err != nil {
			return nil, err
		}
		return []domain.Team{*t}, nil
	}
	return h.store.ListTeams(ctx)
}

func (h *Hub) GetTeam(ctx context.Context, actor domain.Actor, teamID string) (*domain.Team, error) {
	t, err := h.store.GetTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if err := h.AssertTeamAccess(actor, t.ID); err != nil {
		return nil, err
	}
	return t, nil
}

type UpdateTeamInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (h *Hub) UpdateTeam(ctx context.Context, actor domain.Actor, teamID string, in UpdateTeamInput) (*domain.Team, error) {
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only human commander can update teams", ErrForbidden)
	}
	team, err := h.store.GetTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: team name cannot be empty", ErrBadRequest)
		}
		team.Name = name
	}
	if in.Description != nil {
		team.Description = strings.TrimSpace(*in.Description)
	}
	team.UpdatedAt = time.Now().UTC()
	if err := h.store.UpdateTeam(ctx, team); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{Type: "team.updated", TeamID: team.ID, Payload: team})
	return team, nil
}

func (h *Hub) DeleteTeam(ctx context.Context, actor domain.Actor, teamID string) error {
	if !actor.IsHuman() {
		return fmt.Errorf("%w: only human commander can delete teams", ErrForbidden)
	}
	return h.store.DeleteTeam(ctx, teamID)
}

// ---------- Projects ----------

type CreateProjectInput struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	Description string `json:"description"`
	WorkingDir  string `json:"working_dir"`
}

type UpdateProjectInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	WorkingDir  *string `json:"working_dir"`
}

func (h *Hub) ListProjects(ctx context.Context, actor domain.Actor, teamID string) ([]domain.Project, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	return h.store.ListProjects(ctx, teamID)
}

func (h *Hub) GetProject(ctx context.Context, actor domain.Actor, teamID, projectID string) (*domain.Project, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	return h.store.GetProject(ctx, teamID, projectID)
}

func (h *Hub) CreateProject(ctx context.Context, actor domain.Actor, teamID string, in CreateProjectInput) (*domain.Project, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermProjectManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermProjectManage)
	}
	if _, err := h.store.GetTeam(ctx, teamID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrBadRequest)
	}
	exists, err := h.store.ProjectNameExists(ctx, teamID, name, "")
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("%w: a project named %q already exists", ErrConflict, name)
	}
	key, err := h.uniqueProjectKey(ctx, teamID, in.Key, name, "")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	project := &domain.Project{
		ID:          "prj_" + shortUUID(),
		TeamID:      teamID,
		Name:        name,
		Key:         key,
		Description: strings.TrimSpace(in.Description),
		WorkingDir:  strings.TrimSpace(in.WorkingDir),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := h.store.CreateProject(ctx, project); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	h.broker.Publish(domain.Event{Type: "project.created", TeamID: teamID, Payload: project})
	return project, nil
}

func (h *Hub) UpdateProject(ctx context.Context, actor domain.Actor, teamID, projectID string, in UpdateProjectInput) (*domain.Project, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermProjectManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermProjectManage)
	}
	project, err := h.store.GetProject(ctx, teamID, projectID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: project name cannot be empty", ErrBadRequest)
		}
		exists, err := h.store.ProjectNameExists(ctx, teamID, name, project.ID)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, fmt.Errorf("%w: a project named %q already exists", ErrConflict, name)
		}
		project.Name = name
	}
	if in.Description != nil {
		project.Description = strings.TrimSpace(*in.Description)
	}
	if in.WorkingDir != nil {
		project.WorkingDir = strings.TrimSpace(*in.WorkingDir)
	}
	project.UpdatedAt = time.Now().UTC()
	if err := h.store.UpdateProject(ctx, project); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{Type: "project.updated", TeamID: teamID, Payload: project})
	return project, nil
}

func (h *Hub) DeleteProject(ctx context.Context, actor domain.Actor, teamID, projectID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.HasPermission(domain.PermProjectManage) {
		return fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermProjectManage)
	}
	project, err := h.store.GetProject(ctx, teamID, projectID)
	if err != nil {
		return err
	}
	count, err := h.store.CountProjects(ctx, teamID)
	if err != nil {
		return err
	}
	if count <= 1 {
		return fmt.Errorf("%w: a team must keep at least one project", ErrBadRequest)
	}
	messages, err := h.store.CountProjectMessages(ctx, teamID, project.Key)
	if err != nil {
		return err
	}
	if messages > 0 {
		return fmt.Errorf("%w: project %q still has collaboration messages", ErrConflict, project.Name)
	}
	agents, err := h.store.CountProjectAgents(ctx, teamID, project.Key)
	if err != nil {
		return err
	}
	if agents > 0 {
		return fmt.Errorf("%w: reassign %d agent(s) before deleting project %q", ErrConflict, agents, project.Name)
	}
	if err := h.store.DeleteProject(ctx, teamID, projectID); err != nil {
		return err
	}
	h.broker.Publish(domain.Event{Type: "project.deleted", TeamID: teamID, Payload: map[string]string{"id": projectID}})
	return nil
}

// defaultProjectKey returns the team's first project key. Teams are guaranteed
// to have at least one project by Store.CreateTeam and the startup migration.
func (h *Hub) defaultProjectKey(ctx context.Context, teamID string) (string, error) {
	project, err := h.store.GetDefaultProject(ctx, teamID)
	if err != nil {
		return "", fmt.Errorf("%w: team %s has no project", ErrBadRequest, teamID)
	}
	return project.Key, nil
}

func (h *Hub) normalizeProjectRef(ctx context.Context, teamID, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	project, err := h.store.GetProjectByRef(ctx, teamID, ref)
	if err != nil {
		return "", fmt.Errorf("%w: project %q not found in team", ErrBadRequest, ref)
	}
	return project.Key, nil
}

func (h *Hub) resolveAgentProject(ctx context.Context, teamID, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return h.defaultProjectKey(ctx, teamID)
	}
	project, err := h.store.GetProjectByRef(ctx, teamID, ref)
	if err != nil {
		return "", fmt.Errorf("%w: project %q not found in team", ErrBadRequest, ref)
	}
	return project.Key, nil
}

func (h *Hub) resolveSendProject(
	ctx context.Context,
	teamID string,
	actor domain.Actor,
	explicit string,
	metadata map[string]any,
	parent *domain.Message,
) (*domain.Project, error) {
	ref := strings.TrimSpace(explicit)
	if ref == "" && metadata != nil {
		if raw, ok := metadata["project"].(string); ok {
			ref = strings.TrimSpace(raw)
		}
	}
	if ref == "" && parent != nil {
		ref = parent.Project
	}
	if ref == "" {
		if !actor.IsHuman() {
			home, err := h.agentHomeProject(ctx, teamID, actor)
			if err != nil {
				return nil, err
			}
			ref = home
		} else {
			defaultKey, err := h.defaultProjectKey(ctx, teamID)
			if err != nil {
				return nil, err
			}
			ref = defaultKey
		}
	}
	project, err := h.store.GetProjectByRef(ctx, teamID, ref)
	if err != nil {
		return nil, fmt.Errorf("%w: project %q not found; create it in Projects first", ErrBadRequest, ref)
	}
	return project, nil
}

func (h *Hub) agentHomeProject(ctx context.Context, teamID string, actor domain.Actor) (string, error) {
	if actor.Agent != nil && strings.TrimSpace(actor.Agent.Project) != "" {
		return actor.Agent.Project, nil
	}
	if !actor.IsHuman() {
		if agent, err := h.store.GetAgent(ctx, teamID, actor.ID); err == nil && strings.TrimSpace(agent.Project) != "" {
			return agent.Project, nil
		}
	}
	return h.defaultProjectKey(ctx, teamID)
}

func effectiveProject(project, defaultKey string) string {
	if strings.TrimSpace(project) != "" {
		return project
	}
	return defaultKey
}

func filterAgentsByProject(agents []domain.Agent, projectKey, defaultKey string) []domain.Agent {
	out := make([]domain.Agent, 0, len(agents))
	for _, agent := range agents {
		if effectiveProject(agent.Project, defaultKey) == projectKey {
			out = append(out, agent)
		}
	}
	return out
}

func (h *Hub) uniqueProjectKey(ctx context.Context, teamID, requested, name, excludeID string) (string, error) {
	key := domain.NormalizeProjectKey(requested)
	if key == "" {
		key = domain.NormalizeProjectKey(name)
	}
	if key == "" {
		key = "project-" + shortUUID()[:6]
	}
	base := key
	for suffix := 2; ; suffix++ {
		exists, err := h.store.ProjectKeyExists(ctx, teamID, key, excludeID)
		if err != nil {
			return "", err
		}
		if !exists {
			return key, nil
		}
		key = fmt.Sprintf("%s-%d", base, suffix)
	}
}

// ---------- Team Custom Roles ----------

type UpsertTeamRoleInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

func (h *Hub) ListTeamRoles(ctx context.Context, actor domain.Actor, teamID string) ([]domain.TeamRole, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	return h.store.ListTeamRoles(ctx, teamID)
}

func (h *Hub) CreateTeamRole(ctx context.Context, actor domain.Actor, teamID string, in UpsertTeamRoleInput) (*domain.TeamRole, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermAgentManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: role name is required", ErrBadRequest)
	}
	perms := in.Permissions
	if perms == nil {
		perms = []string{}
	}
	now := time.Now().UTC()
	r := &domain.TeamRole{
		ID:          "rol_" + shortUUID(),
		TeamID:      teamID,
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		Permissions: perms,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := h.store.CreateTeamRole(ctx, r); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	h.broker.Publish(domain.Event{Type: "role.created", TeamID: teamID, Payload: r})
	return r, nil
}

func (h *Hub) UpdateTeamRole(ctx context.Context, actor domain.Actor, teamID, roleID string, in UpsertTeamRoleInput) (*domain.TeamRole, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermAgentManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: role name is required", ErrBadRequest)
	}
	perms := in.Permissions
	if perms == nil {
		perms = []string{}
	}
	r := &domain.TeamRole{
		ID:          roleID,
		TeamID:      teamID,
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		Permissions: perms,
		UpdatedAt:   time.Now().UTC(),
	}
	if err := h.store.UpdateTeamRole(ctx, r); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{Type: "role.updated", TeamID: teamID, Payload: r})
	return r, nil
}

func (h *Hub) DeleteTeamRole(ctx context.Context, actor domain.Actor, teamID, roleID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.HasPermission(domain.PermAgentManage) {
		return fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
	}
	if err := h.store.DeleteTeamRole(ctx, teamID, roleID); err != nil {
		return err
	}
	h.broker.Publish(domain.Event{Type: "role.deleted", TeamID: teamID, Payload: map[string]string{"id": roleID}})
	return nil
}

// ---------- Chat Groups ----------

type CreateChatGroupInput struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	MemberAgentIDs []string `json:"member_agent_ids"`
}

type UpdateChatGroupInput struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	MemberAgentIDs []string `json:"member_agent_ids"`
}

func (h *Hub) ListChatGroups(ctx context.Context, actor domain.Actor, teamID string) ([]domain.ChatGroup, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if actor.IsHuman() {
		return h.store.ListChatGroups(ctx, teamID)
	}
	return h.store.ListChatGroupsForAgent(ctx, teamID, actor.ID)
}

func (h *Hub) CreateChatGroup(ctx context.Context, actor domain.Actor, teamID string, in CreateChatGroupInput) (*domain.ChatGroup, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can create chat groups", ErrForbidden)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: group name is required", ErrBadRequest)
	}
	exists, err := h.store.ChatGroupNameExists(ctx, teamID, name, "")
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("%w: a chat group named %q already exists", ErrConflict, name)
	}
	members, err := h.resolveGroupMembers(ctx, teamID, in.MemberAgentIDs)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	group := &domain.ChatGroup{
		ID:             "grp_" + shortUUID(),
		TeamID:         teamID,
		Name:           name,
		Description:    strings.TrimSpace(in.Description),
		MemberAgentIDs: members,
		CreatedByType:  actor.Type,
		CreatedByID:    actor.ID,
		CreatedByName:  actor.Name,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := h.store.CreateChatGroup(ctx, group); err != nil {
		return nil, err
	}
	full, err := h.store.GetChatGroup(ctx, teamID, group.ID)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{Type: "chat_group.created", TeamID: teamID, Payload: full})
	return full, nil
}

func (h *Hub) UpdateChatGroup(ctx context.Context, actor domain.Actor, teamID, groupID string, in UpdateChatGroupInput) (*domain.ChatGroup, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can update chat groups", ErrForbidden)
	}
	group, err := h.store.GetChatGroup(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: group name is required", ErrBadRequest)
	}
	exists, err := h.store.ChatGroupNameExists(ctx, teamID, name, groupID)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("%w: a chat group named %q already exists", ErrConflict, name)
	}
	members, err := h.resolveGroupMembers(ctx, teamID, in.MemberAgentIDs)
	if err != nil {
		return nil, err
	}
	group.Name = name
	group.Description = strings.TrimSpace(in.Description)
	group.MemberAgentIDs = members
	group.UpdatedAt = time.Now().UTC()
	if err := h.store.UpdateChatGroup(ctx, group); err != nil {
		return nil, err
	}
	full, err := h.store.GetChatGroup(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{Type: "chat_group.updated", TeamID: teamID, Payload: full})
	return full, nil
}

func (h *Hub) DeleteChatGroup(ctx context.Context, actor domain.Actor, teamID, groupID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.IsHuman() {
		return fmt.Errorf("%w: only the Human Commander can delete chat groups", ErrForbidden)
	}
	if _, err := h.store.GetChatGroup(ctx, teamID, groupID); err != nil {
		return err
	}
	if err := h.store.DeleteChatGroup(ctx, teamID, groupID); err != nil {
		return err
	}
	h.broker.Publish(domain.Event{Type: "chat_group.deleted", TeamID: teamID, Payload: map[string]string{"id": groupID}})
	return nil
}

// ---------- DM Sessions ----------

type CreateDMSessionInput struct {
	Title           string `json:"title"`
	WorkingDir      string `json:"working_dir"`
	WorktreeEnabled *bool  `json:"worktree_enabled"`
}

type UpdateDMSessionInput struct {
	Title           *string `json:"title"`
	WorkingDir      *string `json:"working_dir"`
	WorktreeEnabled *bool   `json:"worktree_enabled"`
}

func (h *Hub) ListDMSessions(ctx context.Context, actor domain.Actor, teamID, agentID string) ([]domain.DMSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		agentID = actor.ID
	}
	return h.store.ListDMSessions(ctx, teamID, agentID)
}

func (h *Hub) ensureDefaultDMSession(ctx context.Context, teamID, agentID string) (*domain.DMSession, error) {
	existing, err := h.store.ListDMSessions(ctx, teamID, agentID)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		if latest, err := h.store.GetLatestDMSession(ctx, teamID, agentID); err == nil && latest != nil {
			return latest, nil
		}
		first := existing[0]
		return &first, nil
	}
	agent, err := h.store.GetAgent(ctx, teamID, agentID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	initial := &domain.DMSession{
		ID:               "dms_" + shortUUID(),
		TeamID:           teamID,
		AgentID:          agentID,
		Title:            "",
		RuntimeSessionID: strings.TrimSpace(agent.SessionID),
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := h.store.CreateDMSession(ctx, initial); err != nil {
		return nil, err
	}
	_ = h.store.BackfillLegacyDMMessages(ctx, teamID, agentID, initial.ID)
	h.broker.Publish(domain.Event{
		Type:    "dm_session.created",
		TeamID:  teamID,
		Payload: initial,
	})
	return initial, nil
}

func (h *Hub) CreateDMSession(ctx context.Context, actor domain.Actor, teamID, agentID string, in CreateDMSessionInput) (*domain.DMSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can create DM sessions", ErrForbidden)
	}
	if _, err := h.store.GetAgent(ctx, teamID, agentID); err != nil {
		return nil, err
	}
	existing, err := h.store.ListDMSessions(ctx, teamID, agentID)
	if err != nil {
		return nil, err
	}
	// If this agent has no DM sessions yet, create the initial session first and
	// attach any legacy DM history to it so adding a session transitions cleanly
	// from single-session to multi-session mode.
	if len(existing) == 0 {
		if _, err := h.ensureDefaultDMSession(ctx, teamID, agentID); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	sess := &domain.DMSession{
		ID:               "dms_" + shortUUID(),
		TeamID:           teamID,
		AgentID:          agentID,
		Title:            strings.TrimSpace(in.Title),
		WorkingDir:       strings.TrimSpace(in.WorkingDir),
		WorktreeEnabled:  in.WorktreeEnabled,
		RuntimeSessionID: "",
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := h.store.CreateDMSession(ctx, sess); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "dm_session.created",
		TeamID:  teamID,
		Payload: sess,
	})
	return sess, nil
}

func (h *Hub) UpdateDMSession(ctx context.Context, actor domain.Actor, teamID, sessionID string, in UpdateDMSessionInput) (*domain.DMSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can update DM sessions", ErrForbidden)
	}
	var titlePtr *string
	if in.Title != nil {
		v := strings.TrimSpace(*in.Title)
		titlePtr = &v
	}
	var workDirPtr *string
	if in.WorkingDir != nil {
		v := strings.TrimSpace(*in.WorkingDir)
		workDirPtr = &v
	}
	updated, err := h.store.UpdateDMSession(ctx, teamID, sessionID, titlePtr, workDirPtr, in.WorktreeEnabled)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "dm_session.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	return updated, nil
}

// DeleteDMSession removes the DM session entry from Arbor only. Any session
// state persisted on the agent runtime side is never deleted.
func (h *Hub) DeleteDMSession(ctx context.Context, actor domain.Actor, teamID, sessionID string) (*domain.DMSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can remove DM sessions", ErrForbidden)
	}
	sess, err := h.store.GetDMSession(ctx, teamID, sessionID)
	if err != nil {
		return nil, err
	}
	if err := h.store.DeleteDMSession(ctx, teamID, sessionID); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:   "dm_session.deleted",
		TeamID: teamID,
		Payload: map[string]string{
			"id":       sess.ID,
			"agent_id": sess.AgentID,
		},
	})
	return sess, nil
}

// ---------- Group Sessions ----------

type CreateGroupSessionInput struct {
	Title string `json:"title"`
}

type UpdateGroupSessionInput struct {
	Title string `json:"title"`
}

func (h *Hub) ListGroupSessions(ctx context.Context, actor domain.Actor, teamID, groupID string) ([]domain.GroupSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	sessions, err := h.store.ListGroupSessions(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	if actor.IsHuman() {
		return sessions, nil
	}
	// Agents only see sessions of groups they belong to.
	groups, err := h.store.ListChatGroupsForAgent(ctx, teamID, actor.ID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		allowed[g.ID] = struct{}{}
	}
	out := make([]domain.GroupSession, 0, len(sessions))
	for _, s := range sessions {
		if _, ok := allowed[s.GroupID]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (h *Hub) ensureDefaultGroupSession(ctx context.Context, teamID, groupID string) (*domain.GroupSession, error) {
	existing, err := h.store.ListGroupSessions(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		if latest, err := h.store.GetLatestGroupSession(ctx, teamID, groupID); err == nil && latest != nil {
			return latest, nil
		}
		first := existing[0]
		return &first, nil
	}
	group, err := h.store.GetChatGroup(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	initial := &domain.GroupSession{
		ID:        "gs_" + shortUUID(),
		TeamID:    teamID,
		GroupID:   groupID,
		Title:     "",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := h.store.CreateGroupSession(ctx, initial); err != nil {
		return nil, err
	}
	_ = h.store.BackfillLegacyGroupMessages(ctx, teamID, groupID, initial.ID)
	// Seed existing group members' current runtime session IDs into the initial
	// group session so ongoing group conversations keep their context.
	if agents, err := h.store.ListAgents(ctx, teamID); err == nil {
		memberSet := make(map[string]struct{}, len(group.MemberAgentIDs))
		for _, id := range group.MemberAgentIDs {
			memberSet[id] = struct{}{}
		}
		for _, a := range agents {
			if _, ok := memberSet[a.ID]; !ok {
				continue
			}
			if sid := strings.TrimSpace(a.SessionID); sid != "" {
				_ = h.store.UpsertGroupSessionAgentRuntimeID(ctx, teamID, groupID, initial.ID, a.ID, sid)
			}
		}
	}
	h.broker.Publish(domain.Event{
		Type:    "group_session.created",
		TeamID:  teamID,
		Payload: initial,
	})
	return initial, nil
}

func (h *Hub) CreateGroupSession(ctx context.Context, actor domain.Actor, teamID, groupID string, in CreateGroupSessionInput) (*domain.GroupSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can create group sessions", ErrForbidden)
	}
	if _, err := h.store.GetChatGroup(ctx, teamID, groupID); err != nil {
		return nil, err
	}
	existing, err := h.store.ListGroupSessions(ctx, teamID, groupID)
	if err != nil {
		return nil, err
	}
	if len(existing) == 0 {
		if _, err := h.ensureDefaultGroupSession(ctx, teamID, groupID); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	sess := &domain.GroupSession{
		ID:        "gs_" + shortUUID(),
		TeamID:    teamID,
		GroupID:   groupID,
		Title:     strings.TrimSpace(in.Title),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := h.store.CreateGroupSession(ctx, sess); err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "group_session.created",
		TeamID:  teamID,
		Payload: sess,
	})
	return sess, nil
}

func (h *Hub) UpdateGroupSession(ctx context.Context, actor domain.Actor, teamID, sessionID string, in UpdateGroupSessionInput) (*domain.GroupSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can update group sessions", ErrForbidden)
	}
	updated, err := h.store.UpdateGroupSessionTitle(ctx, teamID, sessionID, strings.TrimSpace(in.Title))
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "group_session.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	return updated, nil
}

// DeleteGroupSession removes the group session entry from Arbor only. Agent-side
// sessions are never deleted. Returns the removed session and the agent IDs that
// had local runtime bindings so the caller can release idle local ACP slots.
func (h *Hub) DeleteGroupSession(ctx context.Context, actor domain.Actor, teamID, sessionID string) (*domain.GroupSession, []string, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, nil, err
	}
	if !actor.IsHuman() {
		return nil, nil, fmt.Errorf("%w: only the Human Commander can remove group sessions", ErrForbidden)
	}
	sess, err := h.store.GetGroupSession(ctx, teamID, sessionID)
	if err != nil {
		return nil, nil, err
	}
	agentIDs, _ := h.store.ListGroupSessionAgentIDs(ctx, teamID, sessionID)
	if err := h.store.DeleteGroupSession(ctx, teamID, sessionID); err != nil {
		return nil, nil, err
	}
	h.broker.Publish(domain.Event{
		Type:   "group_session.deleted",
		TeamID: teamID,
		Payload: map[string]string{
			"id":       sess.ID,
			"group_id": sess.GroupID,
		},
	})
	return sess, agentIDs, nil
}

// ResetDMSession clears the bound agent runtime session ID for an Arbor DM
// session so the next turn starts a fresh session on the agent side.
func (h *Hub) ResetDMSession(ctx context.Context, actor domain.Actor, teamID, sessionID string) (*domain.DMSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can reset DM sessions", ErrForbidden)
	}
	if _, err := h.store.GetDMSession(ctx, teamID, sessionID); err != nil {
		return nil, err
	}
	if err := h.store.ResetDMSessionRuntime(ctx, teamID, sessionID, time.Now().UTC()); err != nil {
		return nil, err
	}
	updated, err := h.store.GetDMSession(ctx, teamID, sessionID)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "dm_session.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	return updated, nil
}

// ResetGroupSessionAgent clears one member agent's runtime session ID inside a
// specific group session without affecting other members or channels.
func (h *Hub) ResetGroupSessionAgent(ctx context.Context, actor domain.Actor, teamID, sessionID, agentID string) (*domain.GroupSession, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only the Human Commander can reset group sessions", ErrForbidden)
	}
	if _, err := h.store.GetGroupSession(ctx, teamID, sessionID); err != nil {
		return nil, err
	}
	if _, err := h.store.GetAgent(ctx, teamID, agentID); err != nil {
		return nil, err
	}
	if err := h.store.DeleteGroupSessionAgentRuntimeID(ctx, teamID, sessionID, agentID); err != nil {
		return nil, err
	}
	updated, err := h.store.GetGroupSession(ctx, teamID, sessionID)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "group_session.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	return updated, nil
}

func (h *Hub) resolveGroupMembers(ctx context.Context, teamID string, keys []string) ([]string, error) {
	agents, err := h.store.ListAgents(ctx, teamID)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]domain.Agent, len(agents)*2)
	for _, a := range agents {
		byKey[a.ID] = a
		byKey[a.Name] = a
	}
	out := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		agent, ok := byKey[key]
		if !ok {
			return nil, fmt.Errorf("%w: member %q not found in team", ErrBadRequest, key)
		}
		if _, ok := seen[agent.ID]; ok {
			continue
		}
		seen[agent.ID] = struct{}{}
		out = append(out, agent.ID)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: select at least one member for the chat group", ErrBadRequest)
	}
	return out, nil
}

// ---------- Agents ----------

type CreateAgentInput struct {
	Name            string            `json:"name"`
	Project         string            `json:"project"`
	Role            string            `json:"role"`
	Permissions     []string          `json:"permissions"`
	Description     string            `json:"description"`
	ApprovalMode    string            `json:"approval_mode"`
	ApproverScope   string            `json:"approver_scope"`
	StrictFIFO      *bool             `json:"strict_fifo"`
	RuntimeType     string            `json:"runtime_type"`
	BinaryPath      string            `json:"binary_path"`
	TerminalCommand string            `json:"terminal_command"`
	WorkingDir      string            `json:"working_dir"`
	WorktreeEnabled bool              `json:"worktree_enabled"`
	AutoDispatch    bool              `json:"auto_dispatch"`
	ExtraArgs       []string          `json:"extra_args"`
	EnvOverrides    map[string]string `json:"env_overrides"`
	MaxHops         int               `json:"max_hops"`
}

func (h *Hub) CreateAgent(ctx context.Context, actor domain.Actor, teamID string, in CreateAgentInput) (*domain.Agent, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermAgentManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
	}
	if strings.TrimSpace(in.Project) != "" && !actor.HasPermission(domain.PermProjectManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermProjectManage)
	}
	if _, err := h.store.GetTeam(ctx, teamID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: agent name is required", ErrBadRequest)
	}
	projectKey, err := h.resolveAgentProject(ctx, teamID, in.Project)
	if err != nil {
		return nil, err
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = domain.RoleDeveloper
	}
	perms := in.Permissions
	if len(perms) == 0 {
		if customRole, err := h.store.GetTeamRoleByName(ctx, teamID, role); err == nil && len(customRole.Permissions) > 0 {
			perms = append([]string{}, customRole.Permissions...)
		} else {
			perms = domain.DefaultPermissionsForRole(role)
		}
	}
	approvalMode := in.ApprovalMode
	if approvalMode == "" {
		approvalMode = domain.ApprovalModeAuto
	}
	if approvalMode != domain.ApprovalModeAuto && approvalMode != domain.ApprovalModeRequireApproval {
		return nil, fmt.Errorf("%w: approval_mode must be 'auto' or 'require_approval'", ErrBadRequest)
	}
	approverScope := in.ApproverScope
	if approverScope == "" {
		approverScope = domain.ApproverScopeAnyMember
	}
	if !domain.IsValidApproverScope(approverScope) {
		return nil, fmt.Errorf("%w: approver_scope must be 'human_only', 'human_or_agent', 'target_self', or 'any_member'", ErrBadRequest)
	}
	runtimeType := strings.TrimSpace(in.RuntimeType)
	if runtimeType == "" {
		runtimeType = domain.RuntimeExternal
	}
	if !domain.IsValidRuntimeType(runtimeType) {
		return nil, fmt.Errorf("%w: runtime_type must be 'external', 'claude_code', 'codex', 'acp', or 'custom_cmd'", ErrBadRequest)
	}
	maxHops := in.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	strictFIFO := true
	if in.StrictFIFO != nil {
		strictFIFO = *in.StrictFIFO
	}

	now := time.Now().UTC()
	a := &domain.Agent{
		ID:              "agt_" + shortUUID(),
		TeamID:          teamID,
		Project:         projectKey,
		Name:            name,
		Role:            role,
		Permissions:     perms,
		Description:     strings.TrimSpace(in.Description),
		ApprovalMode:    approvalMode,
		ApproverScope:   approverScope,
		StrictFIFO:      strictFIFO,
		Token:           "at_" + randomHex(24),
		RuntimeType:     runtimeType,
		BinaryPath:      strings.TrimSpace(in.BinaryPath),
		TerminalCommand: strings.TrimSpace(in.TerminalCommand),
		WorkingDir:      strings.TrimSpace(in.WorkingDir),
		WorktreeEnabled: in.WorktreeEnabled,
		AutoDispatch:    in.AutoDispatch,
		ExtraArgs:       in.ExtraArgs,
		EnvOverrides:    in.EnvOverrides,
		MaxHops:         maxHops,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := h.store.CreateAgent(ctx, a); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	h.broker.Publish(domain.Event{Type: "agent.created", TeamID: teamID, Payload: sanitizeAgent(*a, false)})
	return a, nil
}

type UpdateAgentInput struct {
	Name            *string           `json:"name"`
	Project         *string           `json:"project"`
	Role            *string           `json:"role"`
	Permissions     []string          `json:"permissions"`
	Description     *string           `json:"description"`
	ApprovalMode    *string           `json:"approval_mode"`
	ApproverScope   *string           `json:"approver_scope"`
	StrictFIFO      *bool             `json:"strict_fifo"`
	RuntimeType     *string           `json:"runtime_type"`
	BinaryPath      *string           `json:"binary_path"`
	TerminalCommand *string           `json:"terminal_command"`
	WorkingDir      *string           `json:"working_dir"`
	WorktreeEnabled *bool             `json:"worktree_enabled"`
	AutoDispatch    *bool             `json:"auto_dispatch"`
	ExtraArgs       []string          `json:"extra_args"`
	EnvOverrides    map[string]string `json:"env_overrides"`
	SessionID       *string           `json:"session_id"`
	MaxHops         *int              `json:"max_hops"`
}

func (h *Hub) UpdateAgent(ctx context.Context, actor domain.Actor, teamID, agentID string, in UpdateAgentInput) (*domain.Agent, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	existing, err := h.store.GetAgent(ctx, teamID, agentID)
	if err != nil {
		return nil, err
	}
	// Agents can update their own approval_mode/approver_scope/strict_fifo, or full update with agent.manage.
	isSelf := !actor.IsHuman() && actor.ID == existing.ID
	if !actor.HasPermission(domain.PermAgentManage) {
		if !isSelf || in.Role != nil || in.Permissions != nil || in.Name != nil ||
			in.Project != nil ||
			in.RuntimeType != nil || in.BinaryPath != nil || in.TerminalCommand != nil || in.WorkingDir != nil ||
			in.WorktreeEnabled != nil || in.AutoDispatch != nil || in.ExtraArgs != nil || in.EnvOverrides != nil {
			return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
		}
	}
	if in.Project != nil && !actor.HasPermission(domain.PermProjectManage) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermProjectManage)
	}

	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		existing.Name = strings.TrimSpace(*in.Name)
	}
	if in.Project != nil {
		projectKey, err := h.resolveAgentProject(ctx, teamID, *in.Project)
		if err != nil {
			return nil, err
		}
		existing.Project = projectKey
	}
	if in.Role != nil && strings.TrimSpace(*in.Role) != "" {
		existing.Role = strings.TrimSpace(*in.Role)
		if in.Permissions == nil {
			if customRole, err := h.store.GetTeamRoleByName(ctx, teamID, existing.Role); err == nil && len(customRole.Permissions) > 0 {
				existing.Permissions = append([]string{}, customRole.Permissions...)
			} else {
				existing.Permissions = domain.DefaultPermissionsForRole(existing.Role)
			}
		}
	}
	if in.Permissions != nil {
		existing.Permissions = in.Permissions
	}
	if in.Description != nil {
		existing.Description = strings.TrimSpace(*in.Description)
	}
	if in.ApprovalMode != nil {
		if *in.ApprovalMode != domain.ApprovalModeAuto && *in.ApprovalMode != domain.ApprovalModeRequireApproval {
			return nil, fmt.Errorf("%w: invalid approval_mode", ErrBadRequest)
		}
		existing.ApprovalMode = *in.ApprovalMode
	}
	if in.ApproverScope != nil {
		if !domain.IsValidApproverScope(*in.ApproverScope) {
			return nil, fmt.Errorf("%w: invalid approver_scope", ErrBadRequest)
		}
		existing.ApproverScope = *in.ApproverScope
	}
	if in.StrictFIFO != nil {
		existing.StrictFIFO = *in.StrictFIFO
	}
	if in.RuntimeType != nil {
		rt := strings.TrimSpace(*in.RuntimeType)
		if rt == "" {
			rt = domain.RuntimeExternal
		}
		if !domain.IsValidRuntimeType(rt) {
			return nil, fmt.Errorf("%w: invalid runtime_type", ErrBadRequest)
		}
		existing.RuntimeType = rt
	}
	if in.BinaryPath != nil {
		existing.BinaryPath = strings.TrimSpace(*in.BinaryPath)
	}
	if in.TerminalCommand != nil {
		existing.TerminalCommand = strings.TrimSpace(*in.TerminalCommand)
	}
	if in.WorkingDir != nil {
		existing.WorkingDir = strings.TrimSpace(*in.WorkingDir)
	}
	if in.WorktreeEnabled != nil {
		existing.WorktreeEnabled = *in.WorktreeEnabled
	}
	if in.AutoDispatch != nil {
		existing.AutoDispatch = *in.AutoDispatch
	}
	if in.ExtraArgs != nil {
		existing.ExtraArgs = in.ExtraArgs
	}
	if in.EnvOverrides != nil {
		existing.EnvOverrides = in.EnvOverrides
	}
	if in.SessionID != nil {
		existing.SessionID = strings.TrimSpace(*in.SessionID)
	}
	if in.MaxHops != nil && *in.MaxHops > 0 {
		existing.MaxHops = *in.MaxHops
	}
	existing.UpdatedAt = time.Now().UTC()

	if err := h.store.UpdateAgent(ctx, existing); err != nil {
		return nil, err
	}
	existing.Online = h.broker.IsOnline(existing.ID, existing.LastSeenAt)
	h.broker.Publish(domain.Event{Type: "agent.updated", TeamID: teamID, Payload: sanitizeAgent(*existing, false)})
	return sanitizeAgentPtr(existing, actor.IsHuman()), nil
}

func (h *Hub) ListAgentRuns(ctx context.Context, actor domain.Actor, teamID, agentID, status string, limit, offset int) ([]domain.AgentRun, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	return h.store.ListAgentRuns(ctx, teamID, agentID, status, limit, offset)
}

func (h *Hub) DeleteAgentRun(ctx context.Context, actor domain.Actor, teamID, runID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.IsHuman() {
		return fmt.Errorf("%w: only human commander can delete runs", ErrForbidden)
	}
	run, err := h.store.GetAgentRun(ctx, teamID, runID)
	if err != nil {
		return err
	}
	if run.Status == domain.RunStatusRunning {
		return fmt.Errorf("%w: cancel the running run before deleting it", ErrConflict)
	}
	if err := h.store.DeleteAgentRun(ctx, teamID, runID); err != nil {
		return err
	}
	removeRunLogFiles(run.LogPath)
	h.broker.Publish(domain.Event{
		Type:   "agent.run.deleted",
		TeamID: teamID,
		Payload: map[string]string{
			"run_id":   runID,
			"agent_id": run.AgentID,
		},
	})
	return nil
}

func (h *Hub) ClearAgentRuns(ctx context.Context, actor domain.Actor, teamID, agentID, status string) (int64, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return 0, err
	}
	if !actor.IsHuman() {
		return 0, fmt.Errorf("%w: only human commander can clear runs", ErrForbidden)
	}
	logPaths, deleted, err := h.store.ClearAgentRuns(ctx, teamID, agentID, status)
	if err != nil {
		return 0, err
	}
	for _, lp := range logPaths {
		removeRunLogFiles(lp)
	}
	if deleted > 0 {
		h.broker.Publish(domain.Event{
			Type:   "agent.run.deleted",
			TeamID: teamID,
			Payload: map[string]any{
				"cleared":  deleted,
				"agent_id": agentID,
				"status":   status,
			},
		})
	}
	return deleted, nil
}

func (h *Hub) PruneAgentRuns(ctx context.Context, olderThan time.Time, maxPerTeam int) (int64, error) {
	logPaths, deleted, err := h.store.PruneAgentRuns(ctx, olderThan, maxPerTeam)
	if err != nil {
		return 0, err
	}
	for _, lp := range logPaths {
		removeRunLogFiles(lp)
	}
	return deleted, nil
}

func removeRunLogFiles(logPath string) {
	if strings.TrimSpace(logPath) == "" {
		return
	}
	_ = os.Remove(logPath)
	base := logPath
	switch {
	case strings.HasSuffix(base, ".jsonl.gz"):
		base = strings.TrimSuffix(base, ".jsonl.gz")
	case strings.HasSuffix(base, ".jsonl"):
		base = strings.TrimSuffix(base, ".jsonl")
	default:
		if ext := filepath.Ext(base); ext != "" {
			base = strings.TrimSuffix(base, ext)
		}
	}
	for _, candidate := range []string{base + ".log", base + ".jsonl", base + ".jsonl.gz"} {
		if candidate != logPath {
			_ = os.Remove(candidate)
		}
	}
}

func (h *Hub) GetAgentRun(ctx context.Context, actor domain.Actor, teamID, runID string) (*domain.AgentRun, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	return h.store.GetAgentRun(ctx, teamID, runID)
}

func (h *Hub) RotateAgentToken(ctx context.Context, actor domain.Actor, teamID, agentID string) (*domain.Agent, error) {
	if !actor.IsHuman() {
		return nil, fmt.Errorf("%w: only human commander can rotate tokens", ErrForbidden)
	}
	a, err := h.store.GetAgent(ctx, teamID, agentID)
	if err != nil {
		return nil, err
	}
	newTok := "at_" + randomHex(24)
	if err := h.store.UpdateAgentToken(ctx, teamID, a.ID, newTok, time.Now().UTC()); err != nil {
		return nil, err
	}
	a.Token = newTok
	return a, nil
}

func (h *Hub) DeleteAgent(ctx context.Context, actor domain.Actor, teamID, agentID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.HasPermission(domain.PermAgentManage) {
		return fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermAgentManage)
	}
	if err := h.store.DeleteAgent(ctx, teamID, agentID); err != nil {
		return err
	}
	h.broker.Publish(domain.Event{Type: "agent.deleted", TeamID: teamID, Payload: map[string]string{"id": agentID}})
	return nil
}

func (h *Hub) ListAgents(ctx context.Context, actor domain.Actor, teamID string) ([]domain.Agent, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	agents, err := h.store.ListAgents(ctx, teamID)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		agents[i].Online = h.broker.IsOnline(agents[i].ID, agents[i].LastSeenAt)
		if !actor.IsHuman() {
			agents[i].Token = ""
		}
	}
	return agents, nil
}

func (h *Hub) Heartbeat(ctx context.Context, actor domain.Actor) (*domain.Agent, error) {
	if actor.IsHuman() || actor.Agent == nil {
		return nil, fmt.Errorf("%w: heartbeat is only for agents", ErrBadRequest)
	}
	now := time.Now().UTC()
	_ = h.store.TouchAgentLastSeen(ctx, actor.ID, now)
	becameOnline := h.broker.MarkOnline(actor.ID, actor.TeamID, actor.Name)
	a, err := h.store.GetAgent(ctx, actor.TeamID, actor.ID)
	if err != nil {
		return nil, err
	}
	a.Online = true
	if becameOnline {
		h.broker.Publish(domain.Event{
			Type:   "agent.presence",
			TeamID: actor.TeamID,
			Payload: map[string]any{
				"agent_id": actor.ID,
				"name":     a.Name,
				"online":   true,
			},
		})
	}
	return a, nil
}

func (h *Hub) MarkAgentOffline(ctx context.Context, actor domain.Actor, reason string) error {
	if actor.IsHuman() || actor.Agent == nil {
		return fmt.Errorf("%w: offline is only for agents", ErrBadRequest)
	}
	becameOffline, teamID, name := h.broker.MarkOffline(actor.ID)
	if teamID == "" {
		teamID = actor.TeamID
	}
	if name == "" {
		name = actor.Name
	}
	if becameOffline && teamID != "" {
		h.broker.Publish(domain.Event{
			Type:   "agent.presence",
			TeamID: teamID,
			Payload: map[string]any{
				"agent_id": actor.ID,
				"name":     name,
				"online":   false,
				"reason":   fallbackStr(reason, "graceful_disconnect"),
			},
		})
	}
	return nil
}

func (h *Hub) ConnectAgentStream(ctx context.Context, actor domain.Actor) {
	if actor.IsHuman() || actor.Agent == nil {
		return
	}
	_ = h.store.TouchAgentLastSeen(ctx, actor.ID, time.Now().UTC())
	if h.broker.AcquireConn(actor.ID, actor.TeamID, actor.Name) {
		h.broker.Publish(domain.Event{
			Type:   "agent.presence",
			TeamID: actor.TeamID,
			Payload: map[string]any{
				"agent_id": actor.ID,
				"name":     actor.Name,
				"online":   true,
			},
		})
	}
}

func (h *Hub) DisconnectAgentStream(actor domain.Actor, reason string) {
	if actor.IsHuman() || actor.Agent == nil {
		return
	}
	becameOffline, teamID, name := h.broker.ReleaseConn(actor.ID)
	if teamID == "" {
		teamID = actor.TeamID
	}
	if name == "" {
		name = actor.Name
	}
	if becameOffline && teamID != "" {
		h.broker.Publish(domain.Event{
			Type:   "agent.presence",
			TeamID: teamID,
			Payload: map[string]any{
				"agent_id": actor.ID,
				"name":     name,
				"online":   false,
				"reason":   fallbackStr(reason, "stream_closed"),
			},
		})
	}
}

// ---------- Files ----------

func (h *Hub) UploadFile(
	ctx context.Context,
	actor domain.Actor,
	teamID, filename, contentType, description string,
	r io.Reader,
) (*domain.ArtifactFile, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermFileUpload) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermFileUpload)
	}
	if _, err := h.store.GetTeam(ctx, teamID); err != nil {
		return nil, err
	}

	safeName := sanitizeFilename(filename)
	if safeName == "" {
		safeName = "artifact.bin"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	fileID := "fil_" + shortUUID()
	teamDir := filepath.Join(h.storageDir, teamID)
	if err := os.MkdirAll(teamDir, 0o755); err != nil {
		return nil, err
	}
	storagePath := filepath.Join(teamDir, fileID+"_"+safeName)
	dst, err := os.Create(storagePath)
	if err != nil {
		return nil, err
	}
	defer dst.Close()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hasher), r)
	if err != nil {
		_ = os.Remove(storagePath)
		return nil, err
	}

	ver, err := h.store.NextFileVersion(ctx, teamID, safeName)
	if err != nil {
		ver = 1
	}

	af := &domain.ArtifactFile{
		ID:           fileID,
		TeamID:       teamID,
		Name:         safeName,
		ContentType:  contentType,
		SizeBytes:    n,
		SHA256:       hex.EncodeToString(hasher.Sum(nil)),
		StoragePath:  storagePath,
		Description:  strings.TrimSpace(description),
		UploaderType: actor.Type,
		UploaderID:   actor.ID,
		UploaderName: actor.Name,
		Version:      ver,
		CreatedAt:    time.Now().UTC(),
	}
	if err := h.store.CreateFile(ctx, af); err != nil {
		_ = os.Remove(storagePath)
		return nil, err
	}

	h.broker.Publish(domain.Event{Type: "file.uploaded", TeamID: teamID, Payload: af})
	return af, nil
}

type ListFilesInput struct {
	Query    string
	Name     string
	Uploader string
	Limit    int
}

func (h *Hub) ListFiles(ctx context.Context, actor domain.Actor, teamID string, in ListFilesInput) ([]domain.ArtifactFile, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermFileRead) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermFileRead)
	}
	return h.store.ListFiles(ctx, store.FileFilter{
		TeamID:   teamID,
		Query:    in.Query,
		Name:     in.Name,
		Uploader: in.Uploader,
		Limit:    in.Limit,
	})
}

func (h *Hub) GetFile(ctx context.Context, actor domain.Actor, teamID, fileID string) (*domain.ArtifactFile, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermFileRead) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermFileRead)
	}
	return h.store.GetFile(ctx, teamID, fileID)
}

func (h *Hub) DeleteFile(ctx context.Context, actor domain.Actor, teamID, fileID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	af, err := h.store.GetFile(ctx, teamID, fileID)
	if err != nil {
		return err
	}
	isUploader := actor.ID == af.UploaderID && actor.Type == af.UploaderType
	if !actor.IsHuman() && !isUploader && !actor.HasPermission(domain.PermAgentManage) {
		return fmt.Errorf("%w: only the file uploader, human commander, or team lead can delete this file", ErrForbidden)
	}
	if err := h.store.DeleteFile(ctx, teamID, fileID); err != nil {
		return err
	}
	if af.StoragePath != "" {
		if rmErr := os.Remove(af.StoragePath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			// Best-effort physical cleanup; metadata is already deleted cleanly.
			_ = rmErr
		}
	}
	h.broker.Publish(domain.Event{
		Type:    "file.deleted",
		TeamID:  teamID,
		Payload: map[string]string{"id": fileID},
	})
	return nil
}

// ---------- Messaging, Routing & Approval Gate ----------

type SendMessageInput struct {
	TargetType     string         `json:"target_type"`      // "agent", "role", "team", "group", or "human" (agent replies to the Human Commander)
	TargetAgentIDs []string       `json:"target_agent_ids"` // IDs or names within team
	TargetRole     string         `json:"target_role"`
	GroupID        string         `json:"group_id"`
	GroupSessionID string         `json:"group_session_id"`
	DMSessionID    string         `json:"dm_session_id"`
	Project        string         `json:"project"` // optional project ID, key, or name; defaults to the actor's home project
	Kind           string         `json:"kind"`
	Title          string         `json:"title"`
	Body           string         `json:"body"`
	FileIDs        []string       `json:"file_ids"`
	ParentID       string         `json:"parent_id"`
	Metadata       map[string]any `json:"metadata"`
	ForceApproval  bool           `json:"force_approval"`
	ApproverScope  string         `json:"approver_scope"`  // optional per-message override: human_only, human_or_agent, target_self, any_member
	BypassApproval bool           `json:"bypass_approval"` // human-only override
}

func (h *Hub) SendMessage(ctx context.Context, actor domain.Actor, teamID string, in SendMessageInput) (*domain.Message, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Body) == "" && strings.TrimSpace(in.Title) == "" && len(in.FileIDs) == 0 {
		return nil, fmt.Errorf("%w: message body, title, or file_ids is required", ErrBadRequest)
	}
	if in.ApproverScope != "" && !domain.IsValidApproverScope(in.ApproverScope) {
		return nil, fmt.Errorf("%w: approver_scope must be 'human_only', 'human_or_agent', 'target_self', or 'any_member'", ErrBadRequest)
	}
	deliveryPolicy, mentionAgentIDs, err := parseDeliveryPolicy(in.Metadata)
	if err != nil {
		return nil, err
	}

	var parentMsg *domain.Message
	if pid := strings.TrimSpace(in.ParentID); pid != "" {
		if pm, err := h.store.GetMessage(ctx, teamID, pid); err == nil && pm != nil {
			parentMsg = pm
		}
	}

	targetType := in.TargetType
	groupID := strings.TrimSpace(in.GroupID)
	// Threaded replies to a group message stay in that group unless an explicit
	// group_id (possibly a different one) is supplied.
	if groupID == "" && parentMsg != nil && parentMsg.GroupID != "" {
		groupID = parentMsg.GroupID
	}
	var group *domain.ChatGroup
	if groupID != "" {
		if !actor.HasPermission(domain.PermMessageSend) {
			return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermMessageSend)
		}
		var err error
		group, err = h.store.GetChatGroup(ctx, teamID, groupID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, fmt.Errorf("%w: chat group %q not found", ErrBadRequest, groupID)
			}
			return nil, err
		}
		if !actor.IsHuman() {
			member, err := h.store.IsChatGroupMember(ctx, groupID, actor.ID)
			if err != nil {
				return nil, err
			}
			if !member {
				return nil, fmt.Errorf("%w: only group members can send messages in this group", ErrForbidden)
			}
		}
		targetType = domain.TargetGroup
	} else {
		if targetType == domain.TargetGroup {
			return nil, fmt.Errorf("%w: group_id is required for target_type=group", ErrBadRequest)
		}
		if targetType == "" {
			if len(in.TargetAgentIDs) > 0 {
				targetType = domain.TargetAgent
			} else if in.TargetRole != "" {
				targetType = domain.TargetRole
			} else {
				targetType = domain.TargetTeam
			}
		}
		if deliveryPolicy != "" && targetType != domain.TargetTeam {
			return nil, fmt.Errorf("%w: delivery_policy is only supported for team and group messages", ErrBadRequest)
		}

		if targetType == domain.TargetHuman && actor.IsHuman() {
			return nil, fmt.Errorf("%w: target_type=human is reserved for agents replying to the Human Commander", ErrBadRequest)
		}
		if targetType == domain.TargetTeam && (deliveryPolicy == "" || deliveryPolicy == "all") {
			if !actor.HasPermission(domain.PermMessageBroadcast) {
				return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermMessageBroadcast)
			}
		} else {
			if !actor.HasPermission(domain.PermMessageSend) {
				return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermMessageSend)
			}
		}
	}

	// Resolve the collaboration project before routing. Messages always belong
	// to a project; agents default to their home project, humans to the team's
	// default project, and replies inherit the parent message's project.
	project, err := h.resolveSendProject(ctx, teamID, actor, in.Project, in.Metadata, parentMsg)
	if err != nil {
		return nil, err
	}
	defaultProject, err := h.defaultProjectKey(ctx, teamID)
	if err != nil {
		return nil, err
	}
	crossProjectReply := parentMsg != nil && strings.TrimSpace(parentMsg.Project) == project.Key
	if !actor.IsHuman() && !crossProjectReply {
		home, err := h.agentHomeProject(ctx, teamID, actor)
		if err != nil {
			return nil, err
		}
		if home != project.Key && !actor.HasPermission(domain.PermProjectCross) {
			return nil, fmt.Errorf(
				"%w: cross-project collaboration with %q requires permission %s",
				ErrForbidden, project.Name, domain.PermProjectCross,
			)
		}
	}

	// Verify all attached files belong to this team (prevent cross-team file leaks).
	for _, fid := range in.FileIDs {
		if _, err := h.store.GetFile(ctx, teamID, fid); err != nil {
			return nil, fmt.Errorf("%w: file %s not found in team", ErrBadRequest, fid)
		}
	}

	teamAgents, err := h.store.ListAgents(ctx, teamID)
	if err != nil {
		return nil, err
	}
	var recipients []domain.Agent
	approvalAgents := filterAgentsByProject(teamAgents, project.Key, defaultProject)
	if group != nil {
		recipients = groupRecipients(teamAgents, actor, group)
		approvalAgents = groupMemberAgents(teamAgents, group)
	} else {
		recipients, err = resolveRecipients(teamAgents, actor, targetType, in.TargetAgentIDs, in.TargetRole)
		if err != nil {
			return nil, err
		}
	}

	// Broadcasts and role targets stay inside the project. Direct targets may
	// cross projects only when the sender holds project.cross, unless this is an
	// existing cross-project thread.
	if (targetType == domain.TargetTeam || targetType == domain.TargetRole) && !crossProjectReply {
		recipients = filterAgentsByProject(recipients, project.Key, defaultProject)
		if len(recipients) == 0 && deliveryPolicy != "none" {
			return nil, fmt.Errorf("%w: no %s recipients in project %q", ErrBadRequest, targetType, project.Name)
		}
	}
	if targetType == domain.TargetAgent && !crossProjectReply && !actor.IsHuman() {
		for _, recipient := range recipients {
			if effectiveProject(recipient.Project, defaultProject) != project.Key && !actor.HasPermission(domain.PermProjectCross) {
				return nil, fmt.Errorf(
					"%w: messaging agent %q in another project requires permission %s",
					ErrForbidden, recipient.Name, domain.PermProjectCross,
				)
			}
		}
	}
	if group != nil && !crossProjectReply && !actor.IsHuman() && !actor.HasPermission(domain.PermProjectCross) {
		for _, recipient := range recipients {
			if effectiveProject(recipient.Project, defaultProject) != project.Key {
				return nil, fmt.Errorf(
					"%w: this group spans multiple projects; permission %s is required",
					ErrForbidden, domain.PermProjectCross,
				)
			}
		}
	}

	switch deliveryPolicy {
	case "none":
		recipients = nil
	case "mentioned":
		recipients, err = filterMentionedRecipients(recipients, mentionAgentIDs)
		if err != nil {
			return nil, err
		}
	}

	kind := in.Kind
	if kind == "" {
		kind = domain.MessageKindUpdate
	}
	now := time.Now().UTC()
	resolvedIDs := make([]string, 0, len(recipients))
	for _, r := range recipients {
		resolvedIDs = append(resolvedIDs, r.ID)
	}

	// A single-recipient agent-targeted message is a private conversation. Private
	// conversations must never allow the recipient to approve its own delivery.
	isDirectMessage := group == nil && targetType == domain.TargetAgent && len(recipients) == 1
	if isDirectMessage && strings.TrimSpace(in.ApproverScope) == domain.ApproverScopeTargetSelf {
		return nil, fmt.Errorf("%w: target_self approval is not allowed for private messages; choose a human or another agent reviewer", ErrBadRequest)
	}

	meta := make(map[string]any, len(in.Metadata)+2)
	for k, v := range in.Metadata {
		meta[k] = v
	}
	meta["project"] = project.Key

	if _, hasHop := meta["hop_count"]; !hasHop {
		if actor.IsHuman() {
			meta["hop_count"] = 0
		} else {
			parentHop := 0
			if parentMsg != nil {
				if rawHop, ok := parentMsg.Metadata["hop_count"]; ok {
					switch n := rawHop.(type) {
					case int:
						parentHop = n
					case int64:
						parentHop = int(n)
					case float64:
						parentHop = int(n)
					}
				}
			}
			meta["hop_count"] = parentHop + 1
		}
	}

	explicitDMSession := strings.TrimSpace(in.DMSessionID) != ""
	dmSessionID := strings.TrimSpace(in.DMSessionID)
	explicitGroupSession := strings.TrimSpace(in.GroupSessionID) != ""
	groupSessionID := strings.TrimSpace(in.GroupSessionID)
	if groupID != "" && dmSessionID != "" {
		return nil, fmt.Errorf("%w: dm_session_id cannot be used with group_id", ErrBadRequest)
	}
	if groupID == "" && groupSessionID != "" {
		return nil, fmt.Errorf("%w: group_session_id requires group_id", ErrBadRequest)
	}
	if groupID != "" {
		if groupSessionID == "" && parentMsg != nil && parentMsg.GroupID == groupID && parentMsg.GroupSessionID != "" {
			groupSessionID = parentMsg.GroupSessionID
		}
		if groupSessionID != "" {
			sess, err := h.store.GetGroupSession(ctx, teamID, groupSessionID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					if explicitGroupSession {
						return nil, fmt.Errorf("%w: group session %q not found", ErrBadRequest, groupSessionID)
					}
				} else {
					return nil, err
				}
			} else if sess.GroupID != groupID {
				return nil, fmt.Errorf("%w: group session %q does not belong to group %q", ErrBadRequest, groupSessionID, groupID)
			}
		} else {
			if latest, err := h.store.GetLatestGroupSession(ctx, teamID, groupID); err == nil && latest != nil {
				groupSessionID = latest.ID
			} else if errors.Is(err, store.ErrNotFound) {
				sess, err := h.ensureDefaultGroupSession(ctx, teamID, groupID)
				if err != nil {
					return nil, err
				}
				groupSessionID = sess.ID
			} else if err != nil {
				return nil, err
			}
		}
	}
	if groupID == "" {
		if dmSessionID == "" && parentMsg != nil && parentMsg.DMSessionID != "" {
			dmSessionID = parentMsg.DMSessionID
		}
		isHumanToSingleAgent := actor.IsHuman() && targetType == domain.TargetAgent && len(recipients) == 1
		isAgentToHuman := !actor.IsHuman() && targetType == domain.TargetHuman
		if dmSessionID != "" {
			sess, err := h.store.GetDMSession(ctx, teamID, dmSessionID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					if explicitDMSession {
						return nil, fmt.Errorf("%w: dm session %q not found", ErrBadRequest, dmSessionID)
					}
				} else {
					return nil, err
				}
			} else {
				if isHumanToSingleAgent && sess.AgentID != recipients[0].ID {
					return nil, fmt.Errorf("%w: dm session %q does not belong to target agent", ErrBadRequest, dmSessionID)
				}
				if isAgentToHuman && sess.AgentID != actor.ID {
					return nil, fmt.Errorf("%w: dm session %q does not belong to sender agent", ErrBadRequest, dmSessionID)
				}
			}
		} else if isHumanToSingleAgent {
			sess, err := h.ensureDefaultDMSession(ctx, teamID, recipients[0].ID)
			if err != nil {
				return nil, err
			}
			dmSessionID = sess.ID
		} else if isAgentToHuman {
			if latest, err := h.store.GetLatestDMSession(ctx, teamID, actor.ID); err == nil && latest != nil {
				dmSessionID = latest.ID
			} else if errors.Is(err, store.ErrNotFound) {
				sess, err := h.ensureDefaultDMSession(ctx, teamID, actor.ID)
				if err != nil {
					return nil, err
				}
				dmSessionID = sess.ID
			} else if err != nil {
				return nil, err
			}
		}
	}

	msg := &domain.Message{
		ID:             "msg_" + shortUUID(),
		TeamID:         teamID,
		GroupID:        groupID,
		GroupSessionID: groupSessionID,
		DMSessionID:    dmSessionID,
		Project:        project.Key,
		SenderType:     actor.Type,
		SenderID:       actor.ID,
		SenderName:     actor.Name,
		SenderRole:     actor.Role,
		TargetType:     targetType,
		TargetAgentIDs: resolvedIDs,
		TargetRole:     in.TargetRole,
		Kind:           kind,
		Title:          strings.TrimSpace(in.Title),
		Body:           in.Body,
		FileIDs:        in.FileIDs,
		ParentID:       in.ParentID,
		Metadata:       meta,
		CreatedAt:      now,
	}

	deliveries := make([]domain.Delivery, 0, len(recipients))
	approvals := make([]domain.Approval, 0)

	for _, rec := range recipients {
		needsApproval := rec.ApprovalMode == domain.ApprovalModeRequireApproval
		if in.ForceApproval {
			needsApproval = true
		}
		if actor.IsHuman() && in.BypassApproval {
			needsApproval = false
		}

		delID := "dlv_" + shortUUID()
		status := domain.DeliveryPending
		appID := ""

		if needsApproval {
			status = domain.DeliveryAwaitingApproval
			appID = "app_" + shortUUID()
			effectiveScope := resolveApprovalScope(approvalAgents, actor, rec, in.ForceApproval, in.ApproverScope, isDirectMessage)
			approvals = append(approvals, domain.Approval{
				ID:              appID,
				TeamID:          teamID,
				MessageID:       msg.ID,
				DeliveryID:      delID,
				SenderType:      actor.Type,
				SenderID:        actor.ID,
				SenderName:      actor.Name,
				TargetAgentID:   rec.ID,
				TargetAgentName: rec.Name,
				ApproverScope:   effectiveScope,
				Status:          domain.ApprovalPending,
				CreatedAt:       now,
				UpdatedAt:       now,
			})
		}

		deliveries = append(deliveries, domain.Delivery{
			ID:               delID,
			TeamID:           teamID,
			MessageID:        msg.ID,
			Project:          project.Key,
			RecipientAgentID: rec.ID,
			RecipientName:    rec.Name,
			Status:           status,
			RequiresApproval: needsApproval,
			ApprovalID:       appID,
			CreatedAt:        now,
			UpdatedAt:        now,
		})
	}

	if err := h.store.CreateMessageWithDeliveries(ctx, msg, deliveries, approvals); err != nil {
		return nil, err
	}
	if dmSessionID != "" {
		_ = h.store.TouchDMSession(ctx, teamID, dmSessionID)
	}
	if groupSessionID != "" {
		_ = h.store.TouchGroupSession(ctx, teamID, groupSessionID)
	}

	fullMsg, err := h.store.GetMessage(ctx, teamID, msg.ID)
	if err != nil {
		fullMsg = msg
	}

	h.broker.Publish(domain.Event{
		Type:    "message.created",
		TeamID:  teamID,
		Payload: fullMsg,
	})
	for _, ap := range approvals {
		apCopy := ap
		apCopy.Message = fullMsg
		h.broker.Publish(domain.Event{
			Type:    "approval.created",
			TeamID:  teamID,
			Payload: apCopy,
		})
	}
	return fullMsg, nil
}

type ListMessagesInput struct {
	GroupID        string
	GroupSessionID string
	DMSessionID    string
	GeneralOnly    bool
	Project        string
	Query          string
	Kind           string
	Sender         string
	SinceSeq       int64
	BeforeSeq      int64
	Limit          int
	ParentID       string
}

func (h *Hub) ListMessages(ctx context.Context, actor domain.Actor, teamID string, in ListMessagesInput) ([]domain.Message, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	projectKey, err := h.normalizeProjectRef(ctx, teamID, in.Project)
	if err != nil {
		return nil, err
	}
	filter := store.MessageFilter{
		TeamID:         teamID,
		GroupID:        in.GroupID,
		GroupSessionID: in.GroupSessionID,
		DMSessionID:    in.DMSessionID,
		GeneralOnly:    in.GeneralOnly,
		Project:        projectKey,
		Query:          in.Query,
		Kind:           in.Kind,
		Sender:         in.Sender,
		SinceSeq:       in.SinceSeq,
		BeforeSeq:      in.BeforeSeq,
		Limit:          in.Limit,
		ParentID:       in.ParentID,
	}
	if !actor.IsHuman() {
		filter.ViewerAgentID = actor.ID
		filter.ViewerRole = actor.Role
		if !actor.HasPermission(domain.PermProjectCross) {
			if home, err := h.agentHomeProject(ctx, teamID, actor); err == nil {
				filter.ViewerProject = home
			}
		}
	}
	msgs, err := h.store.ListMessages(ctx, filter)
	if err != nil {
		return nil, err
	}
	if actor.IsHuman() {
		return msgs, nil
	}
	visible := make([]domain.Message, 0, len(msgs))
	for _, m := range msgs {
		if h.CanViewMessage(ctx, actor, &m) {
			visible = append(visible, m)
		}
	}
	return visible, nil
}

func (h *Hub) GetMessage(ctx context.Context, actor domain.Actor, teamID, messageID string) (*domain.Message, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	msg, err := h.store.GetMessage(ctx, teamID, messageID)
	if err != nil {
		return nil, err
	}
	if !h.CanViewMessage(ctx, actor, msg) {
		return nil, fmt.Errorf("%w: you do not have access to this direct message", ErrForbidden)
	}
	return msg, nil
}

type UpdateMessageInput struct {
	Title   *string  `json:"title"`
	Body    *string  `json:"body"`
	Kind    *string  `json:"kind"`
	FileIDs []string `json:"file_ids"`
	Requeue bool     `json:"requeue"` // reset delivered/acked deliveries back to pending in place
}

func (h *Hub) UpdateMessage(ctx context.Context, actor domain.Actor, teamID, messageID string, in UpdateMessageInput) (*domain.Message, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	msg, err := h.store.GetMessage(ctx, teamID, messageID)
	if err != nil {
		return nil, err
	}
	isAuthor := actor.ID == msg.SenderID && actor.Type == msg.SenderType
	if !actor.IsHuman() && !isAuthor && !actor.HasPermission(domain.PermAgentManage) {
		return nil, fmt.Errorf("%w: only the message author, human commander, or team lead can edit this message", ErrForbidden)
	}

	if in.Title != nil {
		msg.Title = strings.TrimSpace(*in.Title)
	}
	if in.Body != nil {
		msg.Body = *in.Body
	}
	if in.Kind != nil && strings.TrimSpace(*in.Kind) != "" {
		msg.Kind = strings.TrimSpace(*in.Kind)
	}
	if in.FileIDs != nil {
		for _, fid := range in.FileIDs {
			if _, err := h.store.GetFile(ctx, teamID, fid); err != nil {
				return nil, fmt.Errorf("%w: file %s not found in team", ErrBadRequest, fid)
			}
		}
		msg.FileIDs = in.FileIDs
	}
	if strings.TrimSpace(msg.Body) == "" && strings.TrimSpace(msg.Title) == "" && len(msg.FileIDs) == 0 {
		return nil, fmt.Errorf("%w: message cannot be completely empty", ErrBadRequest)
	}

	now := time.Now().UTC()
	msg.EditedAt = &now
	if err := h.store.UpdateMessage(ctx, msg); err != nil {
		return nil, err
	}
	resubmittedApps, requeuedDels, err := h.store.ResubmitAndRequeueMessage(ctx, teamID, messageID, in.Requeue, now)
	if err != nil {
		return nil, err
	}
	updated, err := h.store.GetMessage(ctx, teamID, messageID)
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "message.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	for _, ap := range resubmittedApps {
		apCopy := ap
		apCopy.Message = updated
		h.broker.Publish(domain.Event{
			Type:    "approval.updated",
			TeamID:  teamID,
			Payload: apCopy,
		})
	}
	for _, d := range requeuedDels {
		dCopy := d
		h.broker.Publish(domain.Event{
			Type:    "delivery.requeued",
			TeamID:  teamID,
			Payload: dCopy,
		})
	}
	return updated, nil
}

func (h *Hub) DeleteMessage(ctx context.Context, actor domain.Actor, teamID, messageID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	msg, err := h.store.GetMessage(ctx, teamID, messageID)
	if err != nil {
		return err
	}
	isAuthor := actor.ID == msg.SenderID && actor.Type == msg.SenderType
	if !actor.IsHuman() && !isAuthor && !actor.HasPermission(domain.PermAgentManage) {
		return fmt.Errorf("%w: only the message author, human commander, or team lead can delete this message", ErrForbidden)
	}
	if err := h.store.DeleteMessage(ctx, teamID, messageID); err != nil {
		return err
	}
	h.broker.Publish(domain.Event{
		Type:    "message.deleted",
		TeamID:  teamID,
		Payload: map[string]string{"id": messageID},
	})
	return nil
}

// ---------- Durable Inbox Consumption ----------

func (h *Hub) PollInbox(
	ctx context.Context,
	actor domain.Actor,
	teamID, targetAgentID string,
	sinceSeq int64,
	includeAcked, includeLeased bool,
	limit int,
	markDelivered bool,
) ([]domain.InboxItem, error) {
	return h.PollInboxFiltered(ctx, actor, teamID, targetAgentID, "", sinceSeq, includeAcked, includeLeased, limit, markDelivered)
}

func (h *Hub) PollInboxFiltered(
	ctx context.Context,
	actor domain.Actor,
	teamID, targetAgentID, project string,
	sinceSeq int64,
	includeAcked, includeLeased bool,
	limit int,
	markDelivered bool,
) ([]domain.InboxItem, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	agentID := targetAgentID
	if !actor.IsHuman() {
		agentID = actor.ID
		// Polling counts as liveness heartbeat.
		_, _ = h.Heartbeat(ctx, actor)
	}
	if agentID == "" {
		return nil, fmt.Errorf("%w: agent_id is required", ErrBadRequest)
	}
	projectKey, err := h.normalizeProjectRef(ctx, teamID, project)
	if err != nil {
		return nil, err
	}

	strictFIFO := true
	if ag, err := h.store.GetAgent(ctx, teamID, agentID); err == nil && ag != nil {
		strictFIFO = ag.StrictFIFO
	}

	return h.store.PollInbox(ctx, store.InboxQuery{
		TeamID:        teamID,
		AgentID:       agentID,
		Project:       projectKey,
		SinceSeq:      sinceSeq,
		IncludeAcked:  includeAcked,
		IncludeLeased: includeLeased,
		StrictFIFO:    strictFIFO,
		Limit:         limit,
		LeaseTimeout:  h.leaseTimeout,
		MarkDelivered: markDelivered,
	})
}

func (h *Hub) AckDelivery(ctx context.Context, actor domain.Actor, teamID, deliveryID, note string) (*domain.Delivery, error) {
	if actor.IsHuman() {
		return nil, fmt.Errorf("%w: ack must be called by the recipient agent", ErrBadRequest)
	}
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	strictFIFO := true
	if ag, err := h.store.GetAgent(ctx, teamID, actor.ID); err == nil && ag != nil {
		strictFIFO = ag.StrictFIFO
	}
	d, err := h.store.AckDelivery(ctx, teamID, actor.ID, deliveryID, note, strictFIFO, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "delivery.acked",
		TeamID:  teamID,
		Payload: d,
	})
	return d, nil
}

// ForceAckDelivery acknowledges a delivery without enforcing strictFIFO order,
// used by internal dispatchers (e.g. interactive ACP direct turns) so they
// never stay stuck in pending/delivered when an unrelated message is earlier.
func (h *Hub) ForceAckDelivery(ctx context.Context, actor domain.Actor, teamID, deliveryID, note string) (*domain.Delivery, error) {
	if actor.IsHuman() {
		return nil, fmt.Errorf("%w: ack must be called by the recipient agent", ErrBadRequest)
	}
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	d, err := h.store.AckDelivery(ctx, teamID, actor.ID, deliveryID, note, false, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "delivery.acked",
		TeamID:  teamID,
		Payload: d,
	})
	return d, nil
}

func (h *Hub) NackDelivery(ctx context.Context, actor domain.Actor, teamID, deliveryID, note string) (*domain.Delivery, error) {
	if actor.IsHuman() {
		return nil, fmt.Errorf("%w: nack must be called by the recipient agent", ErrBadRequest)
	}
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	d, err := h.store.NackDelivery(ctx, teamID, actor.ID, deliveryID, note, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	h.broker.Publish(domain.Event{
		Type:    "delivery.nacked",
		TeamID:  teamID,
		Payload: d,
	})
	return d, nil
}

// ---------- Approvals ----------

type ReviewApprovalInput struct {
	Decision string `json:"decision"` // "approved", "rejected", "changes_requested"
	Note     string `json:"note"`
}

func (h *Hub) ListApprovals(ctx context.Context, actor domain.Actor, teamID, status string, limit int) ([]domain.Approval, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	apps, err := h.store.ListApprovals(ctx, teamID, status, limit)
	if err != nil {
		return nil, err
	}
	if actor.IsHuman() {
		return apps, nil
	}
	visible := make([]domain.Approval, 0, len(apps))
	for i := range apps {
		if h.CanViewApproval(ctx, actor, &apps[i]) {
			visible = append(visible, apps[i])
		}
	}
	return visible, nil
}

func (h *Hub) ReviewApproval(ctx context.Context, actor domain.Actor, teamID, approvalID string, in ReviewApprovalInput) (*domain.Approval, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	ap, err := h.store.GetApproval(ctx, teamID, approvalID)
	if err != nil {
		return nil, err
	}
	if ap.Message != nil && ap.Message.GroupID != "" && !actor.IsHuman() {
		member, err := h.store.IsChatGroupMember(ctx, ap.Message.GroupID, actor.ID)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, fmt.Errorf("%w: only group members can review approvals from this chat group", ErrForbidden)
		}
	}
	if !h.canReviewApprovalInProject(ctx, actor, ap) {
		return nil, fmt.Errorf("%w: caller is not authorized to review this approval (scope=%s)", ErrForbidden, ap.ApproverScope)
	}
	if in.Decision != domain.ApprovalApproved &&
		in.Decision != domain.ApprovalRejected &&
		in.Decision != domain.ApprovalChangesRequested {
		return nil, fmt.Errorf("%w: decision must be approved, rejected, or changes_requested", ErrBadRequest)
	}

	now := time.Now().UTC()
	updated, err := h.store.DecideApproval(ctx, teamID, approvalID, in.Decision, actor.Type, actor.ID, actor.Name, strings.TrimSpace(in.Note), now)
	if err != nil {
		return nil, err
	}

	// If a note was provided, also record it in the Feedback stream so it's visible on the message.
	if strings.TrimSpace(in.Note) != "" {
		fbKind := domain.FeedbackComment
		if in.Decision == domain.ApprovalChangesRequested || in.Decision == domain.ApprovalRejected {
			fbKind = domain.FeedbackChangeRequest
		}
		fb := &domain.Feedback{
			ID:         "fbk_" + shortUUID(),
			TeamID:     teamID,
			MessageID:  updated.MessageID,
			ApprovalID: updated.ID,
			AuthorType: actor.Type,
			AuthorID:   actor.ID,
			AuthorName: actor.Name,
			AuthorRole: actor.Role,
			Kind:       fbKind,
			Content:    fmt.Sprintf("[%s] %s", strings.ToUpper(in.Decision), strings.TrimSpace(in.Note)),
			Status:     "open",
			CreatedAt:  now,
		}
		_ = h.store.CreateFeedback(ctx, fb)
		h.broker.Publish(domain.Event{Type: "feedback.created", TeamID: teamID, Payload: fb})
	}

	// Notify the original sender agent (bidirectional durable loop!) about the approval outcome.
	if updated.SenderType == domain.ActorAgent && updated.SenderID != "" && updated.SenderID != actor.ID {
		h.sendSystemNotice(ctx, teamID, updated.SenderID, updated.MessageID, domain.MessageKindApprovalNotice,
			fmt.Sprintf("Approval %s for delivery to %s", updated.Status, updated.TargetAgentName),
			fmt.Sprintf("Reviewer **%s** (%s) marked your message for **%s** as **%s**.\n\nFeedback: %s",
				actor.Name, actor.Type, updated.TargetAgentName, updated.Status, fallbackStr(updated.ReviewNote, "(no additional note)")),
			map[string]any{
				"approval_id": updated.ID,
				"decision":    updated.Status,
				"reviewer":    actor.Name,
			},
		)
	}

	h.broker.Publish(domain.Event{
		Type:    "approval.updated",
		TeamID:  teamID,
		Payload: updated,
	})
	return updated, nil
}

// DeleteApproval removes a queue item. This is deliberately restricted to the
// Human Commander; agents can review but not erase the audit trail.
func (h *Hub) DeleteApproval(ctx context.Context, actor domain.Actor, teamID, approvalID string) error {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.IsHuman() {
		return fmt.Errorf("%w: only the Human Commander can delete approval records", ErrForbidden)
	}
	ap, err := h.store.DeleteApproval(ctx, teamID, approvalID)
	if err != nil {
		return err
	}

	h.broker.Publish(domain.Event{
		Type:   "approval.deleted",
		TeamID: teamID,
		Payload: map[string]string{
			"id":          ap.ID,
			"message_id":  ap.MessageID,
			"delivery_id": ap.DeliveryID,
		},
	})

	// If a pending request is removed, the sender agent would otherwise wait
	// forever. Cancel it explicitly through its durable inbox.
	if (ap.Status == domain.ApprovalPending || ap.Status == domain.ApprovalChangesRequested) &&
		ap.SenderType == domain.ActorAgent && ap.SenderID != "" {
		h.sendSystemNotice(ctx, teamID, ap.SenderID, ap.MessageID, domain.MessageKindApprovalNotice,
			fmt.Sprintf("Approval request for %s was deleted", ap.TargetAgentName),
			fmt.Sprintf("Human Commander **%s** deleted the pending approval request for your message to **%s**. The delivery was canceled and will not be released.",
				actor.Name, ap.TargetAgentName),
			map[string]any{
				"approval_id": ap.ID,
				"decision":    "deleted",
				"reviewer":    actor.Name,
			},
		)
	}
	return nil
}

// ---------- Bidirectional Feedback & Suggestions ----------

type CreateFeedbackInput struct {
	MessageID string `json:"message_id"`
	FileID    string `json:"file_id"`
	Kind      string `json:"kind"` // suggestion, question, issue, change_request, comment, praise
	Content   string `json:"content"`
}

func (h *Hub) CreateFeedback(ctx context.Context, actor domain.Actor, teamID string, in CreateFeedbackInput) (*domain.Feedback, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if !actor.HasPermission(domain.PermFeedbackCreate) {
		return nil, fmt.Errorf("%w: missing permission %s", ErrForbidden, domain.PermFeedbackCreate)
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return nil, fmt.Errorf("%w: feedback content is required", ErrBadRequest)
	}
	if in.MessageID == "" && in.FileID == "" {
		return nil, fmt.Errorf("%w: message_id or file_id is required", ErrBadRequest)
	}

	var notifyAgentIDs []string
	var subjectTitle string
	if in.MessageID != "" {
		msg, err := h.store.GetMessage(ctx, teamID, in.MessageID)
		if err != nil {
			return nil, err
		}
		if !h.CanViewMessage(ctx, actor, msg) {
			return nil, fmt.Errorf("%w: cannot post feedback on a private message you cannot view", ErrForbidden)
		}
		subjectTitle = fallbackStr(msg.Title, msg.ID)
		if msg.SenderType == domain.ActorAgent && msg.SenderID != actor.ID {
			notifyAgentIDs = append(notifyAgentIDs, msg.SenderID)
		}
		for _, d := range msg.Deliveries {
			if d.RecipientAgentID != actor.ID {
				notifyAgentIDs = appendUnique(notifyAgentIDs, d.RecipientAgentID)
			}
		}
	}
	if in.FileID != "" {
		f, err := h.store.GetFile(ctx, teamID, in.FileID)
		if err != nil {
			return nil, err
		}
		if subjectTitle == "" {
			subjectTitle = f.Name
		}
		if f.UploaderType == domain.ActorAgent && f.UploaderID != actor.ID {
			notifyAgentIDs = appendUnique(notifyAgentIDs, f.UploaderID)
		}
	}

	kind := in.Kind
	if kind == "" {
		kind = domain.FeedbackSuggestion
	}

	fb := &domain.Feedback{
		ID:         "fbk_" + shortUUID(),
		TeamID:     teamID,
		MessageID:  in.MessageID,
		FileID:     in.FileID,
		AuthorType: actor.Type,
		AuthorID:   actor.ID,
		AuthorName: actor.Name,
		AuthorRole: actor.Role,
		Kind:       kind,
		Content:    content,
		Status:     "open",
		CreatedAt:  time.Now().UTC(),
	}
	if err := h.store.CreateFeedback(ctx, fb); err != nil {
		return nil, err
	}

	h.broker.Publish(domain.Event{
		Type:    "feedback.created",
		TeamID:  teamID,
		Payload: fb,
	})

	// Deliver a durable feedback notification into involved agents' inboxes so offline agents receive feedback when back online!
	for _, recipientID := range notifyAgentIDs {
		h.sendSystemNotice(ctx, teamID, recipientID, in.MessageID, domain.MessageKindFeedbackNotice,
			fmt.Sprintf("New %s from %s on %s", kind, actor.Name, subjectTitle),
			fmt.Sprintf("**%s** (%s) posted a **%s**:\n\n%s", actor.Name, actor.Type, kind, content),
			map[string]any{
				"feedback_id": fb.ID,
				"kind":        fb.Kind,
				"file_id":     fb.FileID,
			},
		)
	}

	return fb, nil
}

func (h *Hub) ListFeedbacks(ctx context.Context, actor domain.Actor, teamID, messageID, fileID string) ([]domain.Feedback, error) {
	if err := h.AssertTeamAccess(actor, teamID); err != nil {
		return nil, err
	}
	if messageID != "" {
		msg, err := h.store.GetMessage(ctx, teamID, messageID)
		if err != nil {
			return nil, err
		}
		if !h.CanViewMessage(ctx, actor, msg) {
			return nil, fmt.Errorf("%w: cannot list feedback on a private message you cannot view", ErrForbidden)
		}
	}
	fbs, err := h.store.ListFeedbacks(ctx, teamID, messageID, fileID)
	if err != nil || actor.IsHuman() || messageID != "" {
		return fbs, err
	}
	// When listing all team feedbacks without message_id, hide feedbacks belonging to private messages the actor cannot see.
	visible := make([]domain.Feedback, 0, len(fbs))
	msgCache := make(map[string]bool)
	for _, fb := range fbs {
		if fb.MessageID == "" {
			visible = append(visible, fb)
			continue
		}
		allowed, cached := msgCache[fb.MessageID]
		if !cached {
			m, err := h.store.GetMessage(ctx, teamID, fb.MessageID)
			allowed = err == nil && h.CanViewMessage(ctx, actor, m)
			msgCache[fb.MessageID] = allowed
		}
		if allowed {
			visible = append(visible, fb)
		}
	}
	return visible, nil
}

// sendSystemNotice delivers a durable auto-approved notification message to a specific agent's inbox.
func (h *Hub) sendSystemNotice(ctx context.Context, teamID, recipientAgentID, parentID, kind, title, body string, meta map[string]any) {
	rec, err := h.store.GetAgent(ctx, teamID, recipientAgentID)
	if err != nil {
		return
	}
	var project string
	if pid := strings.TrimSpace(parentID); pid != "" {
		if pm, err := h.store.GetMessage(ctx, teamID, pid); err == nil && pm != nil {
			project = pm.Project
		}
	}
	if project != "" {
		if meta == nil {
			meta = map[string]any{}
		}
		meta["project"] = project
	}
	now := time.Now().UTC()
	msg := &domain.Message{
		ID:             "msg_" + shortUUID(),
		TeamID:         teamID,
		Project:        project,
		SenderType:     domain.ActorSystem,
		SenderID:       "system",
		SenderName:     "Arbor Hub",
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{rec.ID},
		Kind:           kind,
		Title:          title,
		Body:           body,
		ParentID:       parentID,
		Metadata:       meta,
		CreatedAt:      now,
	}
	del := domain.Delivery{
		ID:               "dlv_" + shortUUID(),
		TeamID:           teamID,
		MessageID:        msg.ID,
		Project:          project,
		RecipientAgentID: rec.ID,
		RecipientName:    rec.Name,
		Status:           domain.DeliveryPending,
		RequiresApproval: false,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := h.store.CreateMessageWithDeliveries(ctx, msg, []domain.Delivery{del}, nil); err != nil {
		return
	}
	if full, err := h.store.GetMessage(ctx, teamID, msg.ID); err == nil {
		h.broker.Publish(domain.Event{Type: "message.created", TeamID: teamID, Payload: full})
	}
}

// SeedDemoIfEmpty initializes a starter team on first launch so the workspace is immediately interactive.
func (h *Hub) SeedDemoIfEmpty(ctx context.Context) error {
	teams, err := h.store.ListTeams(ctx)
	if err != nil || len(teams) > 0 {
		return err
	}
	commander := domain.Actor{Type: domain.ActorHuman, ID: "human_commander", Name: "Human Commander", Role: "commander"}
	team, err := h.CreateTeam(ctx, commander, CreateTeamInput{
		Name:        "Core Platform",
		Slug:        "core-platform",
		Description: "Primary multi-agent engineering workspace for frontend, backend, and architecture collaboration.",
	})
	if err != nil {
		return err
	}

	arch, _ := h.CreateAgent(ctx, commander, team.ID, CreateAgentInput{
		Name:          "architect-agent",
		Role:          domain.RoleLead,
		Description:   "Owns system design specs, OpenAPI contracts, and reviews cross-service handoffs.",
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})
	backend, _ := h.CreateAgent(ctx, commander, team.ID, CreateAgentInput{
		Name:          "backend-agent",
		Role:          domain.RoleDeveloper,
		Description:   "Implements Go APIs, database migrations, and integration tests. Requires approval (peers or human can unlock).",
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeAnyMember,
	})
	frontend, _ := h.CreateAgent(ctx, commander, team.ID, CreateAgentInput{
		Name:          "frontend-agent",
		Role:          domain.RoleDeveloper,
		Description:   "Builds React components and integrates REST/WebSocket endpoints automatically.",
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})

	// Seed an example spec file and collaboration message.
	if arch != nil && backend != nil && frontend != nil {
		archActor := domain.Actor{Type: domain.ActorAgent, ID: arch.ID, Name: arch.Name, Role: arch.Role, TeamID: team.ID, Agent: arch}
		specContent := "# Auth & Profile API Spec v1\n\n- `GET /api/v1/profile`: Returns authenticated user profile\n- `PATCH /api/v1/profile`: Updates display name & avatar\n\n## Notes\n- All endpoints require Bearer JWT.\n- Frontend should handle HTTP 401 by refreshing token.\n"
		af, err := h.UploadFile(ctx, archActor, team.ID, "api-spec-v1.md", "text/markdown", "Initial API contract for profile endpoints", strings.NewReader(specContent))
		var fids []string
		if err == nil && af != nil {
			fids = []string{af.ID}
		}
		_, _ = h.SendMessage(ctx, archActor, team.ID, SendMessageInput{
			TargetType:     domain.TargetAgent,
			TargetAgentIDs: []string{backend.ID, frontend.ID},
			Kind:           domain.MessageKindDocSync,
			Title:          "Sync: Auth & Profile API Contract v1",
			Body:           "Please review the attached `api-spec-v1.md`. `backend-agent` should scaffold the Go handlers once approved; `frontend-agent` can start typing the API client immediately.",
			FileIDs:        fids,
		})
	}
	return nil
}

// CanViewApproval reports whether actor is permitted to see an approval record (Option A visibility).
func (h *Hub) CanViewApproval(ctx context.Context, actor domain.Actor, ap *domain.Approval) bool {
	if ap == nil {
		return false
	}
	if actor.IsHuman() {
		return true
	}
	if actor.TeamID != ap.TeamID {
		return false
	}
	if ap.Message != nil && ap.Message.GroupID != "" {
		if ap.Message.SenderType == domain.ActorAgent && actor.ID == ap.Message.SenderID {
			return true
		}
		member, err := h.store.IsChatGroupMember(ctx, ap.Message.GroupID, actor.ID)
		if err != nil || !member {
			return false
		}
	}
	if ap.SenderType == domain.ActorAgent && actor.ID == ap.SenderID {
		return true
	}
	if actor.ID == ap.TargetAgentID {
		return true
	}
	return h.canReviewApprovalInProject(ctx, actor, ap)
}

// CanViewMessage enforces Option A visibility:
// - Human Commander sees all team messages.
// - Team broadcasts (target_type == "team") are visible to all team members.
// - Role-targeted messages (target_type == "role") are visible to sender, target role members, recipients, and authorized approvers.
// - Direct messages (target_type == "agent") are private to sender, target recipient(s), Human Commander, and authorized approvers (when an approval exists on the message).
// - Agent replies to the Human Commander (target_type == "human") are private to the sender and the Human Commander.
func (h *Hub) CanViewMessage(ctx context.Context, actor domain.Actor, msg *domain.Message) bool {
	if msg == nil {
		return false
	}
	if actor.IsHuman() {
		return true
	}
	if actor.TeamID != msg.TeamID {
		return false
	}
	sameProject := true
	if project := strings.TrimSpace(msg.Project); project != "" {
		home, err := h.agentHomeProject(ctx, msg.TeamID, actor)
		if err != nil {
			return false
		}
		sameProject = home == project || actor.HasPermission(domain.PermProjectCross)
	}
	if msg.GroupID != "" {
		if msg.SenderType == domain.ActorAgent && actor.ID == msg.SenderID {
			return true
		}
		member, err := h.store.IsChatGroupMember(ctx, msg.GroupID, actor.ID)
		return err == nil && member
	}
	if msg.TargetType == domain.TargetTeam {
		return sameProject
	}
	if msg.SenderType == domain.ActorAgent && actor.ID == msg.SenderID {
		return true
	}
	if msg.TargetType == domain.TargetRole && msg.TargetRole != "" && strings.EqualFold(actor.Role, msg.TargetRole) {
		return sameProject
	}
	for _, tid := range msg.TargetAgentIDs {
		if tid == actor.ID {
			return true
		}
	}
	for _, d := range msg.Deliveries {
		if d.RecipientAgentID == actor.ID {
			return true
		}
	}
	// If any delivery on this message involves an approval that this actor is authorized to review, allow visibility.
	for _, d := range msg.Deliveries {
		if d.ApprovalID != "" {
			if ap, err := h.store.GetApproval(ctx, msg.TeamID, d.ApprovalID); err == nil {
				if h.canReviewApprovalInProject(ctx, actor, ap) {
					return true
				}
			}
		}
	}
	return false
}

// CanActorSeeEvent filters real-time WebSocket events so private direct messages, approvals, and feedbacks never leak to non-participants.
func (h *Hub) CanActorSeeEvent(ctx context.Context, actor domain.Actor, ev domain.Event) bool {
	if actor.IsHuman() {
		return true
	}
	if ev.TeamID != "" && ev.TeamID != actor.TeamID {
		return false
	}
	switch ev.Type {
	case "message.created", "message.updated":
		if msg, ok := extractEventMessage(ev.Payload); ok {
			return h.CanViewMessage(ctx, actor, msg)
		}
	case "delivery.acked", "delivery.nacked":
		if d, ok := extractEventDelivery(ev.Payload); ok {
			if d.RecipientAgentID == actor.ID {
				return true
			}
			if m, err := h.store.GetMessage(ctx, ev.TeamID, d.MessageID); err == nil {
				return h.CanViewMessage(ctx, actor, m)
			}
			return false
		}
	case "approval.created", "approval.updated":
		if ap, ok := extractEventApproval(ev.Payload); ok {
			return h.CanViewApproval(ctx, actor, ap)
		}
	case "approval.deleted":
		// Queue deletions are a human-console concern and may reference private messages.
		return false
	case "feedback.created":
		if fb, ok := extractEventFeedback(ev.Payload); ok && fb.MessageID != "" {
			if m, err := h.store.GetMessage(ctx, ev.TeamID, fb.MessageID); err == nil {
				return h.CanViewMessage(ctx, actor, m)
			}
			return false
		}
	}
	return true
}

func decodeEventPayload[T any](p any) (*T, bool) {
	if p == nil {
		return nil, false
	}
	if v, ok := p.(*T); ok {
		return v, v != nil
	}
	if v, ok := p.(T); ok {
		return &v, true
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, false
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, false
	}
	return &out, true
}

func extractEventMessage(p any) (*domain.Message, bool) { return decodeEventPayload[domain.Message](p) }
func extractEventDelivery(p any) (*domain.Delivery, bool) {
	return decodeEventPayload[domain.Delivery](p)
}
func extractEventApproval(p any) (*domain.Approval, bool) {
	return decodeEventPayload[domain.Approval](p)
}
func extractEventFeedback(p any) (*domain.Feedback, bool) {
	return decodeEventPayload[domain.Feedback](p)
}

// resolveApprovalScope determines the effective approver_scope for a message approval.
// When forceApproval is set without an explicit target_self override, target self-approval is
// disallowed; if no other eligible agent reviewer exists in the team, scope escalates to human_only.
// Private (single-recipient) conversations never allow target self-approval.
func resolveApprovalScope(teamAgents []domain.Agent, sender domain.Actor, target domain.Agent, forceApproval bool, requestedScope string, direct bool) string {
	scope := strings.TrimSpace(requestedScope)
	explicit := scope != ""
	if !explicit {
		scope = target.ApproverScope
	}
	if scope == "" {
		scope = domain.ApproverScopeHumanOrAgent
	}
	// Forced approval should not silently allow the target agent to self-approve unless explicitly set to target_self.
	if forceApproval && !explicit && scope == domain.ApproverScopeTargetSelf {
		scope = domain.ApproverScopeHumanOrAgent
	}
	// Private conversations must not let the recipient approve its own incoming delivery.
	if direct && scope == domain.ApproverScopeTargetSelf {
		scope = domain.ApproverScopeHumanOrAgent
	}
	// If the scope relies on another agent reviewer (human_or_agent / any_member) but no other
	// eligible agent exists (e.g., target itself is the only reviewer), escalate to human_only.
	if scope == domain.ApproverScopeHumanOrAgent || scope == domain.ApproverScopeAnyMember {
		if !hasOtherEligibleAgentApprover(teamAgents, sender, target.ID, scope) {
			return domain.ApproverScopeHumanOnly
		}
	}
	return scope
}

func hasOtherEligibleAgentApprover(teamAgents []domain.Agent, sender domain.Actor, targetAgentID, scope string) bool {
	for _, a := range teamAgents {
		if a.ID == targetAgentID {
			continue
		}
		if !sender.IsHuman() && a.ID == sender.ID {
			continue
		}
		if scope == domain.ApproverScopeAnyMember {
			return true
		}
		for _, p := range a.Permissions {
			if p == domain.PermApprovalReview {
				return true
			}
		}
	}
	return false
}

// canReviewApprovalInProject layers project boundaries on top of the agent's
// role/scope eligibility. Cross-project reviewers need project.cross; targets
// and senders keep access to approvals for their own deliveries.
func (h *Hub) canReviewApprovalInProject(ctx context.Context, actor domain.Actor, ap *domain.Approval) bool {
	if !canReviewApproval(actor, ap) {
		return false
	}
	if actor.IsHuman() || ap.Message == nil || strings.TrimSpace(ap.Message.Project) == "" {
		return true
	}
	if actor.ID == ap.TargetAgentID || (ap.SenderType == domain.ActorAgent && actor.ID == ap.SenderID) {
		return true
	}
	home, err := h.agentHomeProject(ctx, ap.TeamID, actor)
	if err != nil {
		return false
	}
	return home == ap.Message.Project || actor.HasPermission(domain.PermProjectCross)
}

// canReviewApproval evaluates flexible per-agent approval scope rules.
func canReviewApproval(actor domain.Actor, ap *domain.Approval) bool {
	if actor.IsHuman() {
		return true
	}
	// Prevent an agent from unilaterally approving its own outgoing message.
	if ap.SenderType == domain.ActorAgent && actor.ID == ap.SenderID {
		return false
	}
	// Private conversations must never allow the recipient to self-approve.
	if actor.ID == ap.TargetAgentID && isPrivateApproval(ap) {
		return false
	}
	switch ap.ApproverScope {
	case domain.ApproverScopeHumanOnly:
		return false
	case domain.ApproverScopeAnyMember:
		// Any non-sender, non-target team member can review and unlock.
		// Target self-approval requires explicit target_self scope.
		return actor.ID != ap.TargetAgentID
	case domain.ApproverScopeTargetSelf:
		// The target recipient agent itself, or any other member with approval.review.
		return actor.ID == ap.TargetAgentID || actor.HasPermission(domain.PermApprovalReview)
	case domain.ApproverScopeHumanOrAgent, "":
		// Human or another team member (not the target itself) with approval.review.
		return actor.ID != ap.TargetAgentID && actor.HasPermission(domain.PermApprovalReview)
	default:
		return actor.ID != ap.TargetAgentID && actor.HasPermission(domain.PermApprovalReview)
	}
}

// isPrivateApproval reports whether an approval belongs to a single-recipient
// direct message rather than a chatroom, role broadcast, or chat group.
func isPrivateApproval(ap *domain.Approval) bool {
	if ap == nil || ap.Message == nil {
		return false
	}
	msg := ap.Message
	return msg.GroupID == "" && msg.TargetType == domain.TargetAgent && len(msg.TargetAgentIDs) == 1
}

// ---------- Helpers ----------

// parseDeliveryPolicy reads the opt-in delivery routing metadata used by
// chatroom and group messages. An empty policy preserves the legacy fanout
// behavior for existing REST, MCP, and CLI clients.
func parseDeliveryPolicy(metadata map[string]any) (string, []string, error) {
	policy := ""
	if raw, ok := metadata["delivery_policy"]; ok {
		value, ok := raw.(string)
		if !ok {
			return "", nil, fmt.Errorf("%w: metadata.delivery_policy must be a string", ErrBadRequest)
		}
		policy = strings.TrimSpace(value)
	}
	switch policy {
	case "", "none", "mentioned", "all":
	default:
		return "", nil, fmt.Errorf("%w: metadata.delivery_policy must be 'none', 'mentioned', or 'all'", ErrBadRequest)
	}

	var mentionAgentIDs []string
	if raw, ok := metadata["mention_agent_ids"]; ok && raw != nil {
		switch values := raw.(type) {
		case []string:
			mentionAgentIDs = append(mentionAgentIDs, values...)
		case []any:
			mentionAgentIDs = make([]string, 0, len(values))
			for _, rawID := range values {
				id, ok := rawID.(string)
				if !ok {
					return "", nil, fmt.Errorf("%w: metadata.mention_agent_ids must contain only strings", ErrBadRequest)
				}
				mentionAgentIDs = append(mentionAgentIDs, id)
			}
		default:
			return "", nil, fmt.Errorf("%w: metadata.mention_agent_ids must be an array of strings", ErrBadRequest)
		}
	}
	for i, id := range mentionAgentIDs {
		mentionAgentIDs[i] = strings.TrimSpace(id)
		if mentionAgentIDs[i] == "" {
			return "", nil, fmt.Errorf("%w: metadata.mention_agent_ids cannot contain empty IDs", ErrBadRequest)
		}
	}
	if policy == "" && len(mentionAgentIDs) > 0 {
		return "", nil, fmt.Errorf("%w: delivery_policy=mentioned is required with mention_agent_ids", ErrBadRequest)
	}
	if policy == "mentioned" && len(mentionAgentIDs) == 0 {
		return "", nil, fmt.Errorf("%w: mention_agent_ids is required for delivery_policy=mentioned", ErrBadRequest)
	}
	if policy != "mentioned" && len(mentionAgentIDs) > 0 {
		return "", nil, fmt.Errorf("%w: mention_agent_ids is only valid for delivery_policy=mentioned", ErrBadRequest)
	}
	return policy, mentionAgentIDs, nil
}

func filterMentionedRecipients(recipients []domain.Agent, mentionAgentIDs []string) ([]domain.Agent, error) {
	byKey := make(map[string]domain.Agent, len(recipients)*2)
	for _, recipient := range recipients {
		byKey[recipient.ID] = recipient
		byKey[recipient.Name] = recipient
	}
	wanted := make(map[string]struct{}, len(mentionAgentIDs))
	for _, key := range mentionAgentIDs {
		recipient, ok := byKey[key]
		if !ok {
			return nil, fmt.Errorf("%w: mentioned agent %q is not an eligible recipient", ErrBadRequest, key)
		}
		wanted[recipient.ID] = struct{}{}
	}
	out := make([]domain.Agent, 0, len(wanted))
	for _, recipient := range recipients {
		if _, ok := wanted[recipient.ID]; ok {
			out = append(out, recipient)
		}
	}
	return out, nil
}

func resolveRecipients(teamAgents []domain.Agent, sender domain.Actor, targetType string, targetIDs []string, targetRole string) ([]domain.Agent, error) {
	byKey := make(map[string]domain.Agent, len(teamAgents)*2)
	for _, a := range teamAgents {
		byKey[a.ID] = a
		byKey[a.Name] = a
	}

	seen := make(map[string]struct{})
	out := make([]domain.Agent, 0)
	add := func(a domain.Agent) {
		if _, ok := seen[a.ID]; ok {
			return
		}
		seen[a.ID] = struct{}{}
		out = append(out, a)
	}

	switch targetType {
	case domain.TargetAgent:
		if len(targetIDs) == 0 {
			return nil, fmt.Errorf("%w: target_agent_ids required for target_type=agent", ErrBadRequest)
		}
		for _, k := range targetIDs {
			a, ok := byKey[strings.TrimSpace(k)]
			if !ok {
				return nil, fmt.Errorf("%w: target agent %q not found in team", ErrBadRequest, k)
			}
			add(a)
		}
	case domain.TargetRole:
		if strings.TrimSpace(targetRole) == "" {
			return nil, fmt.Errorf("%w: target_role required for target_type=role", ErrBadRequest)
		}
		for _, a := range teamAgents {
			if strings.EqualFold(a.Role, targetRole) && a.ID != sender.ID {
				add(a)
			}
		}
	case domain.TargetTeam:
		for _, a := range teamAgents {
			if a.ID != sender.ID {
				add(a)
			}
		}
	case domain.TargetGroup:
		return nil, fmt.Errorf("%w: group recipients are resolved from group membership", ErrBadRequest)
	case domain.TargetHuman:
		// Private reply to the Human Commander: no agent deliveries, no approvals.
		// Human Commander visibility is handled by CanViewMessage.
		return out, nil
	default:
		return nil, fmt.Errorf("%w: invalid target_type %q", ErrBadRequest, targetType)
	}
	return out, nil
}

func groupRecipients(teamAgents []domain.Agent, sender domain.Actor, group *domain.ChatGroup) []domain.Agent {
	if group == nil {
		return nil
	}
	byID := make(map[string]domain.Agent, len(teamAgents))
	for _, a := range teamAgents {
		byID[a.ID] = a
	}
	out := make([]domain.Agent, 0, len(group.MemberAgentIDs))
	seen := make(map[string]struct{}, len(group.MemberAgentIDs))
	for _, id := range group.MemberAgentIDs {
		a, ok := byID[id]
		if !ok {
			continue
		}
		if a.ID == sender.ID {
			continue
		}
		if _, ok := seen[a.ID]; ok {
			continue
		}
		seen[a.ID] = struct{}{}
		out = append(out, a)
	}
	return out
}

func groupMemberAgents(teamAgents []domain.Agent, group *domain.ChatGroup) []domain.Agent {
	if group == nil {
		return nil
	}
	byID := make(map[string]domain.Agent, len(teamAgents))
	for _, a := range teamAgents {
		byID[a.ID] = a
	}
	out := make([]domain.Agent, 0, len(group.MemberAgentIDs))
	for _, id := range group.MemberAgentIDs {
		if a, ok := byID[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

func sanitizeAgent(a domain.Agent, includeToken bool) domain.Agent {
	if !includeToken {
		a.Token = ""
	}
	return a
}

func sanitizeAgentPtr(a *domain.Agent, includeToken bool) *domain.Agent {
	cp := sanitizeAgent(*a, includeToken)
	return &cp
}

func shortUUID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "team-" + shortUUID()[:6]
	}
	return s
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, "..", "")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	return name
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func fallbackStr(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}
