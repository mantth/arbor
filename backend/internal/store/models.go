package store

import (
	"encoding/json"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

type TeamModel struct {
	ID          string    `gorm:"primaryKey;type:text"`
	Name        string    `gorm:"type:text;not null"`
	Slug        string    `gorm:"type:text;not null;uniqueIndex"`
	Description string    `gorm:"type:text;not null;default:''"`
	CreatedAt   time.Time `gorm:"not null"`
	UpdatedAt   time.Time `gorm:"not null"`
}

func (TeamModel) TableName() string { return "teams" }

// ProjectModel is a team-scoped collaboration container. Key is stable and
// immutable so messages can reference it without a second lookup.
type ProjectModel struct {
	ID          string    `gorm:"primaryKey;type:text"`
	TeamID      string    `gorm:"type:text;not null;index:idx_projects_team;uniqueIndex:idx_project_team_key"`
	Key         string    `gorm:"type:text;not null;uniqueIndex:idx_project_team_key"`
	Name        string    `gorm:"type:text;not null"`
	Description string    `gorm:"type:text;not null;default:''"`
	WorkingDir  string    `gorm:"type:text;not null;default:''"`
	CreatedAt   time.Time `gorm:"not null"`
	UpdatedAt   time.Time `gorm:"not null"`
	Team        TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (ProjectModel) TableName() string { return "projects" }

// SettingModel stores one-off migration markers and internal settings.
type SettingModel struct {
	Key       string    `gorm:"primaryKey;type:text"`
	Value     string    `gorm:"type:text;not null"`
	UpdatedAt time.Time `gorm:"not null"`
}

func (SettingModel) TableName() string { return "settings" }

type TeamSequenceModel struct {
	TeamID  string    `gorm:"primaryKey;type:text"`
	LastSeq int64     `gorm:"not null;default:0"`
	Team    TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (TeamSequenceModel) TableName() string { return "team_sequences" }

type TeamRoleModel struct {
	ID              string    `gorm:"primaryKey;type:text"`
	TeamID          string    `gorm:"type:text;not null;index:idx_team_roles_team;uniqueIndex:idx_team_role_name"`
	Name            string    `gorm:"type:text;not null;uniqueIndex:idx_team_role_name"`
	Description     string    `gorm:"type:text;not null;default:''"`
	PermissionsJSON string    `gorm:"column:permissions_json;type:text;not null;default:'[]'"`
	CreatedAt       time.Time `gorm:"not null"`
	UpdatedAt       time.Time `gorm:"not null"`
	Team            TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (TeamRoleModel) TableName() string { return "team_roles" }

type ChatGroupModel struct {
	ID            string                 `gorm:"primaryKey;type:text"`
	TeamID        string                 `gorm:"type:text;not null;index:idx_chat_groups_team"`
	Name          string                 `gorm:"type:text;not null;index:idx_chat_groups_name"`
	Description   string                 `gorm:"type:text;not null;default:''"`
	CreatedByType string                 `gorm:"type:text;not null;default:'human'"`
	CreatedByID   string                 `gorm:"type:text;not null;default:''"`
	CreatedByName string                 `gorm:"type:text;not null;default:''"`
	CreatedAt     time.Time              `gorm:"not null"`
	UpdatedAt     time.Time              `gorm:"not null"`
	Team          TeamModel              `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Members       []ChatGroupMemberModel `gorm:"foreignKey:GroupID"`
}

func (ChatGroupModel) TableName() string { return "chat_groups" }

type ChatGroupMemberModel struct {
	GroupID   string         `gorm:"primaryKey;type:text;index:idx_chat_group_members_group"`
	AgentID   string         `gorm:"primaryKey;type:text;index:idx_chat_group_members_agent"`
	CreatedAt time.Time      `gorm:"not null"`
	Group     ChatGroupModel `gorm:"foreignKey:GroupID;references:ID;constraint:OnDelete:CASCADE"`
	Agent     AgentModel     `gorm:"foreignKey:AgentID;references:ID;constraint:OnDelete:CASCADE"`
}

func (ChatGroupMemberModel) TableName() string { return "chat_group_members" }

type AgentModel struct {
	ID               string `gorm:"primaryKey;type:text"`
	TeamID           string `gorm:"type:text;not null;index:idx_agents_team;uniqueIndex:idx_agent_team_name"`
	Project          string `gorm:"type:text;not null;default:'';index:idx_agents_project"`
	Name             string `gorm:"type:text;not null;uniqueIndex:idx_agent_team_name"`
	Role             string `gorm:"type:text;not null"`
	PermissionsJSON  string `gorm:"column:permissions_json;type:text;not null;default:'[]'"`
	Description      string `gorm:"type:text;not null;default:''"`
	ApprovalMode     string `gorm:"type:text;not null;default:'auto'"`
	ApproverScope    string `gorm:"type:text;not null;default:'human_or_agent'"`
	StrictFIFO       bool   `gorm:"not null;default:true"`
	Token            string `gorm:"type:text;not null;uniqueIndex:idx_agents_token"`
	LastSeenAt       *time.Time
	RuntimeType      string    `gorm:"type:text;not null;default:'external'"`
	BinaryPath       string    `gorm:"type:text;not null;default:''"`
	TerminalCommand  string    `gorm:"type:text;not null;default:''"`
	WorkingDir       string    `gorm:"type:text;not null;default:''"`
	WorktreeEnabled  bool      `gorm:"not null;default:false"`
	AutoDispatch     bool      `gorm:"not null;default:false"`
	ExtraArgsJSON    string    `gorm:"column:extra_args_json;type:text;not null;default:'[]'"`
	EnvOverridesJSON string    `gorm:"column:env_overrides_json;type:text;not null;default:'{}'"`
	SessionID        string    `gorm:"type:text;not null;default:''"`
	MaxHops          int       `gorm:"not null;default:6"`
	CreatedAt        time.Time `gorm:"not null"`
	UpdatedAt        time.Time `gorm:"not null"`
	Team             TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (AgentModel) TableName() string { return "agents" }

type DMSessionModel struct {
	ID               string     `gorm:"primaryKey;type:text"`
	TeamID           string     `gorm:"type:text;not null;index:idx_dm_sessions_team_agent"`
	AgentID          string     `gorm:"type:text;not null;index:idx_dm_sessions_team_agent"`
	Title            string     `gorm:"type:text;not null;default:''"`
	WorkingDir       string     `gorm:"type:text;not null;default:''"`
	WorktreeEnabled  *bool      `gorm:"type:boolean"`
	ACPMode          string     `gorm:"type:text;not null;default:''"`
	RuntimeSessionID string     `gorm:"type:text;not null;default:''"`
	ResetAt          *time.Time
	CreatedAt        time.Time  `gorm:"not null"`
	UpdatedAt        time.Time  `gorm:"not null"`
	Team             TeamModel  `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Agent            AgentModel `gorm:"foreignKey:AgentID;references:ID;constraint:OnDelete:CASCADE"`
}

func (DMSessionModel) TableName() string { return "dm_sessions" }

type GroupSessionModel struct {
	ID        string         `gorm:"primaryKey;type:text"`
	TeamID    string         `gorm:"type:text;not null;index:idx_group_sessions_team_group"`
	GroupID   string         `gorm:"type:text;not null;index:idx_group_sessions_team_group"`
	Title     string         `gorm:"type:text;not null;default:''"`
	CreatedAt time.Time      `gorm:"not null"`
	UpdatedAt time.Time      `gorm:"not null"`
	Team      TeamModel      `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Group     ChatGroupModel `gorm:"foreignKey:GroupID;references:ID;constraint:OnDelete:CASCADE"`
}

func (GroupSessionModel) TableName() string { return "group_sessions" }

// GroupSessionAgentModel binds an Arbor group session ID to each participating
// agent's own runtime session ID.
type GroupSessionAgentModel struct {
	GroupSessionID   string            `gorm:"primaryKey;type:text;index:idx_group_session_agents_session"`
	AgentID          string            `gorm:"primaryKey;type:text;index:idx_group_session_agents_agent"`
	TeamID           string            `gorm:"type:text;not null;index:idx_group_session_agents_team"`
	GroupID          string            `gorm:"type:text;not null;index:idx_group_session_agents_group"`
	RuntimeSessionID string            `gorm:"type:text;not null;default:''"`
	UpdatedAt        time.Time         `gorm:"not null"`
	GroupSession     GroupSessionModel `gorm:"foreignKey:GroupSessionID;references:ID;constraint:OnDelete:CASCADE"`
	Agent            AgentModel        `gorm:"foreignKey:AgentID;references:ID;constraint:OnDelete:CASCADE"`
}

func (GroupSessionAgentModel) TableName() string { return "group_session_agents" }

type FileModel struct {
	ID           string    `gorm:"primaryKey;type:text"`
	TeamID       string    `gorm:"type:text;not null;index:idx_files_team"`
	Name         string    `gorm:"type:text;not null"`
	ContentType  string    `gorm:"type:text;not null"`
	SizeBytes    int64     `gorm:"not null"`
	SHA256       string    `gorm:"column:sha256;type:text;not null"`
	StoragePath  string    `gorm:"type:text;not null"`
	Description  string    `gorm:"type:text;not null;default:''"`
	UploaderType string    `gorm:"type:text;not null"`
	UploaderID   string    `gorm:"type:text;not null"`
	UploaderName string    `gorm:"type:text;not null"`
	Version      int       `gorm:"not null;default:1"`
	CreatedAt    time.Time `gorm:"not null;index:idx_files_team"`
	Team         TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (FileModel) TableName() string { return "files" }

type MessageModel struct {
	ID                 string `gorm:"primaryKey;type:text"`
	TeamID             string `gorm:"type:text;not null;uniqueIndex:idx_messages_team_seq;index:idx_messages_parent"`
	Seq                int64  `gorm:"not null;uniqueIndex:idx_messages_team_seq"`
	GroupID            string `gorm:"type:text;not null;default:'';index:idx_messages_group"`
	GroupSessionID     string `gorm:"column:group_session_id;type:text;not null;default:'';index:idx_messages_group_session"`
	DMSessionID        string `gorm:"column:dm_session_id;type:text;not null;default:'';index:idx_messages_dm_session"`
	Project            string `gorm:"type:text;not null;default:'';index:idx_messages_project"`
	SenderType         string `gorm:"type:text;not null"`
	SenderID           string `gorm:"type:text;not null"`
	SenderName         string `gorm:"type:text;not null"`
	SenderRole         string `gorm:"type:text;not null;default:''"`
	TargetType         string `gorm:"type:text;not null"`
	TargetAgentIDsJSON string `gorm:"column:target_agent_ids_json;type:text;not null;default:'[]'"`
	TargetRole         string `gorm:"type:text;not null;default:''"`
	Kind               string `gorm:"type:text;not null;default:'update'"`
	Title              string `gorm:"type:text;not null;default:''"`
	Body               string `gorm:"type:text;not null"`
	FileIDsJSON        string `gorm:"column:file_ids_json;type:text;not null;default:'[]'"`
	ParentID           string `gorm:"type:text;not null;default:'';index:idx_messages_parent"`
	MetadataJSON       string `gorm:"column:metadata_json;type:text;not null;default:'{}'"`
	EditedAt           *time.Time
	CreatedAt          time.Time `gorm:"not null"`
	Team               TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (MessageModel) TableName() string { return "messages" }

type DeliveryModel struct {
	ID               string `gorm:"primaryKey;type:text"`
	TeamID           string `gorm:"type:text;not null;index:idx_deliveries_inbox"`
	MessageID        string `gorm:"type:text;not null;uniqueIndex:idx_delivery_msg_recipient;index:idx_deliveries_msg"`
	MessageSeq       int64  `gorm:"not null;index:idx_deliveries_inbox"`
	Project          string `gorm:"type:text;not null;default:'';index:idx_deliveries_inbox"`
	RecipientAgentID string `gorm:"type:text;not null;uniqueIndex:idx_delivery_msg_recipient;index:idx_deliveries_inbox"`
	Status           string `gorm:"type:text;not null;index:idx_deliveries_inbox"`
	RequiresApproval bool   `gorm:"not null;default:false"`
	ApprovalID       string `gorm:"type:text;not null;default:''"`
	Attempts         int    `gorm:"not null;default:0"`
	LastDeliveredAt  *time.Time
	AckedAt          *time.Time
	AckNote          string       `gorm:"type:text;not null;default:''"`
	CreatedAt        time.Time    `gorm:"not null"`
	UpdatedAt        time.Time    `gorm:"not null"`
	Team             TeamModel    `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Message          MessageModel `gorm:"foreignKey:MessageID;references:ID;constraint:OnDelete:CASCADE"`
	Recipient        AgentModel   `gorm:"foreignKey:RecipientAgentID;references:ID;constraint:OnDelete:CASCADE"`
}

func (DeliveryModel) TableName() string { return "deliveries" }

type ApprovalModel struct {
	ID              string `gorm:"primaryKey;type:text"`
	TeamID          string `gorm:"type:text;not null;index:idx_approvals_team_status"`
	MessageID       string `gorm:"type:text;not null"`
	DeliveryID      string `gorm:"type:text;not null"`
	SenderType      string `gorm:"type:text;not null"`
	SenderID        string `gorm:"type:text;not null"`
	SenderName      string `gorm:"type:text;not null"`
	TargetAgentID   string `gorm:"type:text;not null"`
	TargetAgentName string `gorm:"type:text;not null"`
	ApproverScope   string `gorm:"type:text;not null;default:'human_or_agent'"`
	Status          string `gorm:"type:text;not null;default:'pending';index:idx_approvals_team_status"`
	ReviewerType    string `gorm:"type:text;not null;default:''"`
	ReviewerID      string `gorm:"type:text;not null;default:''"`
	ReviewerName    string `gorm:"type:text;not null;default:''"`
	ReviewNote      string `gorm:"type:text;not null;default:''"`
	ReviewedAt      *time.Time
	CreatedAt       time.Time     `gorm:"not null;index:idx_approvals_team_status"`
	UpdatedAt       time.Time     `gorm:"not null"`
	Team            TeamModel     `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Message         MessageModel  `gorm:"foreignKey:MessageID;references:ID;constraint:OnDelete:CASCADE"`
	Delivery        DeliveryModel `gorm:"foreignKey:DeliveryID;references:ID;constraint:OnDelete:CASCADE"`
}

func (ApprovalModel) TableName() string { return "approvals" }

type FeedbackModel struct {
	ID         string    `gorm:"primaryKey;type:text"`
	TeamID     string    `gorm:"type:text;not null;index:idx_feedbacks_team_msg;index:idx_feedbacks_team_file"`
	MessageID  string    `gorm:"type:text;not null;default:'';index:idx_feedbacks_team_msg"`
	FileID     string    `gorm:"type:text;not null;default:'';index:idx_feedbacks_team_file"`
	ApprovalID string    `gorm:"type:text;not null;default:''"`
	AuthorType string    `gorm:"type:text;not null"`
	AuthorID   string    `gorm:"type:text;not null"`
	AuthorName string    `gorm:"type:text;not null"`
	AuthorRole string    `gorm:"type:text;not null;default:''"`
	Kind       string    `gorm:"type:text;not null;default:'comment'"`
	Content    string    `gorm:"type:text;not null"`
	Status     string    `gorm:"type:text;not null;default:'open'"`
	CreatedAt  time.Time `gorm:"not null"`
	Team       TeamModel `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
}

func (FeedbackModel) TableName() string { return "feedbacks" }

type AgentRunModel struct {
	ID           string `gorm:"primaryKey;type:text"`
	TeamID       string `gorm:"type:text;not null;index:idx_agent_runs_team_created"`
	AgentID      string `gorm:"type:text;not null;index:idx_agent_runs_agent"`
	AgentName    string `gorm:"type:text;not null;default:''"`
	DeliveryID   string `gorm:"type:text;not null;default:'';index:idx_agent_runs_delivery"`
	MessageID    string `gorm:"type:text;not null;default:''"`
	RuntimeType  string `gorm:"type:text;not null"`
	Status       string `gorm:"type:text;not null;index:idx_agent_runs_team_created"`
	PID          int    `gorm:"column:pid;not null;default:0"`
	ExitCode     int    `gorm:"not null;default:0"`
	WorkspaceDir string `gorm:"type:text;not null;default:''"`
	LogPath      string `gorm:"type:text;not null;default:''"`
	SessionID    string `gorm:"type:text;not null;default:''"`
	Summary      string `gorm:"type:text;not null;default:''"`
	ErrorMessage string `gorm:"type:text;not null;default:''"`
	StartedAt    *time.Time
	FinishedAt   *time.Time
	CreatedAt    time.Time  `gorm:"not null;index:idx_agent_runs_team_created"`
	Team         TeamModel  `gorm:"foreignKey:TeamID;references:ID;constraint:OnDelete:CASCADE"`
	Agent        AgentModel `gorm:"foreignKey:AgentID;references:ID;constraint:OnDelete:CASCADE"`
}

func (AgentRunModel) TableName() string { return "agent_runs" }

// ---------- Domain Conversions ----------

func (m TeamModel) toDomain(agentCount, pendingApps int) domain.Team {
	return domain.Team{
		ID:          m.ID,
		Name:        m.Name,
		Slug:        m.Slug,
		Description: m.Description,
		AgentCount:  agentCount,
		PendingApps: pendingApps,
		CreatedAt:   m.CreatedAt.UTC(),
		UpdatedAt:   m.UpdatedAt.UTC(),
	}
}

func (m TeamRoleModel) toDomain() domain.TeamRole {
	var perms []string
	_ = json.Unmarshal([]byte(m.PermissionsJSON), &perms)
	if perms == nil {
		perms = []string{}
	}
	return domain.TeamRole{
		ID:          m.ID,
		TeamID:      m.TeamID,
		Name:        m.Name,
		Description: m.Description,
		Permissions: perms,
		CreatedAt:   m.CreatedAt.UTC(),
		UpdatedAt:   m.UpdatedAt.UTC(),
	}
}

func (m ChatGroupModel) toDomain() domain.ChatGroup {
	memberIDs := make([]string, 0, len(m.Members))
	for _, member := range m.Members {
		memberIDs = append(memberIDs, member.AgentID)
	}
	return domain.ChatGroup{
		ID:             m.ID,
		TeamID:         m.TeamID,
		Name:           m.Name,
		Description:    m.Description,
		MemberAgentIDs: memberIDs,
		CreatedByType:  m.CreatedByType,
		CreatedByID:    m.CreatedByID,
		CreatedByName:  m.CreatedByName,
		CreatedAt:      m.CreatedAt.UTC(),
		UpdatedAt:      m.UpdatedAt.UTC(),
	}
}

func (m AgentModel) toDomain(pendingCount, awaitingCount int) domain.Agent {
	var perms []string
	_ = json.Unmarshal([]byte(m.PermissionsJSON), &perms)
	if perms == nil {
		perms = []string{}
	}
	var extraArgs []string
	if m.ExtraArgsJSON != "" {
		_ = json.Unmarshal([]byte(m.ExtraArgsJSON), &extraArgs)
	}
	var envOverrides map[string]string
	if m.EnvOverridesJSON != "" {
		_ = json.Unmarshal([]byte(m.EnvOverridesJSON), &envOverrides)
	}
	rt := m.RuntimeType
	if rt == "" {
		rt = domain.RuntimeExternal
	}
	maxHops := m.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	return domain.Agent{
		ID:                    m.ID,
		TeamID:                m.TeamID,
		Project:               m.Project,
		Name:                  m.Name,
		Role:                  m.Role,
		Permissions:           perms,
		Description:           m.Description,
		ApprovalMode:          m.ApprovalMode,
		ApproverScope:         m.ApproverScope,
		StrictFIFO:            m.StrictFIFO,
		Token:                 m.Token,
		LastSeenAt:            m.LastSeenAt,
		PendingCount:          pendingCount,
		AwaitingApprovalCount: awaitingCount,
		RuntimeType:           rt,
		BinaryPath:            m.BinaryPath,
		TerminalCommand:       m.TerminalCommand,
		WorkingDir:            m.WorkingDir,
		WorktreeEnabled:       m.WorktreeEnabled,
		AutoDispatch:          m.AutoDispatch,
		ExtraArgs:             extraArgs,
		EnvOverrides:          envOverrides,
		SessionID:             m.SessionID,
		MaxHops:               maxHops,
		CreatedAt:             m.CreatedAt.UTC(),
		UpdatedAt:             m.UpdatedAt.UTC(),
	}
}

func (m AgentRunModel) toDomain() domain.AgentRun {
	return domain.AgentRun{
		ID:           m.ID,
		TeamID:       m.TeamID,
		AgentID:      m.AgentID,
		AgentName:    m.AgentName,
		DeliveryID:   m.DeliveryID,
		MessageID:    m.MessageID,
		RuntimeType:  m.RuntimeType,
		Status:       m.Status,
		PID:          m.PID,
		ExitCode:     m.ExitCode,
		WorkspaceDir: m.WorkspaceDir,
		LogPath:      m.LogPath,
		SessionID:    m.SessionID,
		Summary:      m.Summary,
		ErrorMessage: m.ErrorMessage,
		StartedAt:    m.StartedAt,
		FinishedAt:   m.FinishedAt,
		CreatedAt:    m.CreatedAt.UTC(),
	}
}

func (m FileModel) toDomain() domain.ArtifactFile {
	return domain.ArtifactFile{
		ID:           m.ID,
		TeamID:       m.TeamID,
		Name:         m.Name,
		ContentType:  m.ContentType,
		SizeBytes:    m.SizeBytes,
		SHA256:       m.SHA256,
		StoragePath:  m.StoragePath,
		Description:  m.Description,
		UploaderType: m.UploaderType,
		UploaderID:   m.UploaderID,
		UploaderName: m.UploaderName,
		Version:      m.Version,
		CreatedAt:    m.CreatedAt.UTC(),
	}
}

func (m DMSessionModel) toDomain() domain.DMSession {
	var resetAt *time.Time
	if m.ResetAt != nil {
		t := m.ResetAt.UTC()
		resetAt = &t
	}
	return domain.DMSession{
		ID:               m.ID,
		TeamID:           m.TeamID,
		AgentID:          m.AgentID,
		Title:            m.Title,
		WorkingDir:       m.WorkingDir,
		WorktreeEnabled:  m.WorktreeEnabled,
		ACPMode:          m.ACPMode,
		RuntimeSessionID: m.RuntimeSessionID,
		ResetAt:          resetAt,
		CreatedAt:        m.CreatedAt.UTC(),
		UpdatedAt:        m.UpdatedAt.UTC(),
	}
}

func (m GroupSessionModel) toDomain() domain.GroupSession {
	return domain.GroupSession{
		ID:        m.ID,
		TeamID:    m.TeamID,
		GroupID:   m.GroupID,
		Title:     m.Title,
		CreatedAt: m.CreatedAt.UTC(),
		UpdatedAt: m.UpdatedAt.UTC(),
	}
}

func (m MessageModel) toDomain() domain.Message {
	var targetIDs []string
	var fileIDs []string
	var meta map[string]any
	_ = json.Unmarshal([]byte(m.TargetAgentIDsJSON), &targetIDs)
	_ = json.Unmarshal([]byte(m.FileIDsJSON), &fileIDs)
	_ = json.Unmarshal([]byte(m.MetadataJSON), &meta)
	return domain.Message{
		ID:             m.ID,
		TeamID:         m.TeamID,
		Seq:            m.Seq,
		GroupID:        m.GroupID,
		GroupSessionID: m.GroupSessionID,
		DMSessionID:    m.DMSessionID,
		Project:        m.Project,
		SenderType:     m.SenderType,
		SenderID:       m.SenderID,
		SenderName:     m.SenderName,
		SenderRole:     m.SenderRole,
		TargetType:     m.TargetType,
		TargetAgentIDs: targetIDs,
		TargetRole:     m.TargetRole,
		Kind:           m.Kind,
		Title:          m.Title,
		Body:           m.Body,
		FileIDs:        fileIDs,
		ParentID:       m.ParentID,
		Metadata:       meta,
		EditedAt:       m.EditedAt,
		CreatedAt:      m.CreatedAt.UTC(),
	}
}

func (m DeliveryModel) toDomain(recipientName string) domain.Delivery {
	return domain.Delivery{
		ID:               m.ID,
		TeamID:           m.TeamID,
		MessageID:        m.MessageID,
		MessageSeq:       m.MessageSeq,
		Project:          m.Project,
		RecipientAgentID: m.RecipientAgentID,
		RecipientName:    recipientName,
		Status:           m.Status,
		RequiresApproval: m.RequiresApproval,
		ApprovalID:       m.ApprovalID,
		Attempts:         m.Attempts,
		LastDeliveredAt:  m.LastDeliveredAt,
		AckedAt:          m.AckedAt,
		AckNote:          m.AckNote,
		CreatedAt:        m.CreatedAt.UTC(),
		UpdatedAt:        m.UpdatedAt.UTC(),
	}
}

func (m ApprovalModel) toDomain() domain.Approval {
	return domain.Approval{
		ID:              m.ID,
		TeamID:          m.TeamID,
		MessageID:       m.MessageID,
		DeliveryID:      m.DeliveryID,
		SenderType:      m.SenderType,
		SenderID:        m.SenderID,
		SenderName:      m.SenderName,
		TargetAgentID:   m.TargetAgentID,
		TargetAgentName: m.TargetAgentName,
		ApproverScope:   m.ApproverScope,
		Status:          m.Status,
		ReviewerType:    m.ReviewerType,
		ReviewerID:      m.ReviewerID,
		ReviewerName:    m.ReviewerName,
		ReviewNote:      m.ReviewNote,
		ReviewedAt:      m.ReviewedAt,
		CreatedAt:       m.CreatedAt.UTC(),
		UpdatedAt:       m.UpdatedAt.UTC(),
	}
}

func (m FeedbackModel) toDomain() domain.Feedback {
	return domain.Feedback{
		ID:         m.ID,
		TeamID:     m.TeamID,
		MessageID:  m.MessageID,
		FileID:     m.FileID,
		ApprovalID: m.ApprovalID,
		AuthorType: m.AuthorType,
		AuthorID:   m.AuthorID,
		AuthorName: m.AuthorName,
		AuthorRole: m.AuthorRole,
		Kind:       m.Kind,
		Content:    m.Content,
		Status:     m.Status,
		CreatedAt:  m.CreatedAt.UTC(),
	}
}
