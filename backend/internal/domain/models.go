package domain

import "time"

// Fine-grained team permissions.
const (
	PermMessageSend      = "message.send"
	PermMessageBroadcast = "message.broadcast"
	PermFileUpload       = "file.upload"
	PermFileRead         = "file.read"
	PermApprovalReview   = "approval.review"
	PermFeedbackCreate   = "feedback.create"
	PermAgentManage      = "agent.manage"
	PermAgentWake        = "agent.wake"
	PermProjectManage    = "project.manage"
	PermProjectCross     = "project.cross"
)

var AllPermissions = []string{
	PermMessageSend,
	PermMessageBroadcast,
	PermFileUpload,
	PermFileRead,
	PermApprovalReview,
	PermFeedbackCreate,
	PermAgentManage,
	PermAgentWake,
	PermProjectManage,
	PermProjectCross,
}

// Role presets.
const (
	RoleLead      = "lead"
	RoleDeveloper = "developer"
	RoleReviewer  = "reviewer"
	RoleObserver  = "observer"
	RoleCustom    = "custom"
)

func DefaultPermissionsForRole(role string) []string {
	switch role {
	case RoleLead:
		return append([]string{}, AllPermissions...)
	case RoleDeveloper:
		return []string{
			PermMessageSend,
			PermMessageBroadcast,
			PermFileUpload,
			PermFileRead,
			PermFeedbackCreate,
			PermAgentWake,
		}
	case RoleReviewer:
		return []string{
			PermMessageSend,
			PermFileUpload,
			PermFileRead,
			PermApprovalReview,
			PermFeedbackCreate,
			PermAgentWake,
		}
	case RoleObserver:
		return []string{
			PermFileRead,
			PermFeedbackCreate,
		}
	default:
		return []string{
			PermMessageSend,
			PermFileRead,
			PermFeedbackCreate,
		}
	}
}

// Agent-level collaboration approval mode.
const (
	ApprovalModeAuto            = "auto"
	ApprovalModeRequireApproval = "require_approval"
)

// Who is allowed to review approval requests for an agent.
const (
	ApproverScopeHumanOnly    = "human_only"
	ApproverScopeHumanOrAgent = "human_or_agent" // Human or team agents with approval.review permission
	ApproverScopeTargetSelf   = "target_self"    // Human, approval.review agents, or the target recipient agent itself
	ApproverScopeAnyMember    = "any_member"     // Human or any non-sender agent in the same team (developers can unlock each other)
)

func IsValidApproverScope(scope string) bool {
	switch scope {
	case ApproverScopeHumanOnly, ApproverScopeHumanOrAgent, ApproverScopeTargetSelf, ApproverScopeAnyMember:
		return true
	default:
		return false
	}
}

// Delivery lifecycle statuses.
const (
	DeliveryAwaitingApproval = "awaiting_approval"
	DeliveryPending          = "pending"
	DeliveryDelivered        = "delivered"
	DeliveryAcked            = "acked"
	DeliveryRejected         = "rejected"
	DeliveryChangesRequested = "changes_requested"
)

// Approval statuses.
const (
	ApprovalPending          = "pending"
	ApprovalApproved         = "approved"
	ApprovalRejected         = "rejected"
	ApprovalChangesRequested = "changes_requested"
)

// Actor types.
const (
	ActorHuman  = "human"
	ActorAgent  = "agent"
	ActorSystem = "system"
)

// Message target types.
const (
	TargetAgent = "agent"
	TargetRole  = "role"
	TargetTeam  = "team"
	// TargetGroup addresses all current members of a chat group.
	TargetGroup = "group"
	// TargetHuman addresses the Human Commander directly. It is used by agents to
	// reply privately; such messages are visible to the human and the sender only.
	TargetHuman = "human"
)

// ChatGroup is a named, persistent conversation scoped to one team.
// The Human Commander is always an implicit member.
type ChatGroup struct {
	ID             string    `json:"id"`
	TeamID         string    `json:"team_id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	MemberAgentIDs []string  `json:"member_agent_ids"`
	CreatedByType  string    `json:"created_by_type"`
	CreatedByID    string    `json:"created_by_id"`
	CreatedByName  string    `json:"created_by_name"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Message kinds.
const (
	MessageKindTask           = "task"
	MessageKindHandoff        = "handoff"
	MessageKindDocSync        = "doc_sync"
	MessageKindQuestion       = "question"
	MessageKindUpdate         = "update"
	MessageKindFeedbackNotice = "feedback_notice"
	MessageKindApprovalNotice = "approval_notice"
)

// Feedback kinds.
const (
	FeedbackSuggestion    = "suggestion"
	FeedbackQuestion      = "question"
	FeedbackIssue         = "issue"
	FeedbackChangeRequest = "change_request"
	FeedbackComment       = "comment"
	FeedbackPraise        = "praise"
)

type Team struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	AgentCount  int       `json:"agent_count,omitempty"`
	PendingApps int       `json:"pending_approvals,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Project is a team-scoped collaboration container. Messages, deliveries, and
// agents are assigned to exactly one project by its stable key.
type Project struct {
	ID           string    `json:"id"`
	TeamID       string    `json:"team_id"`
	Name         string    `json:"name"`
	Key          string    `json:"key"`
	Description  string    `json:"description"`
	WorkingDir   string    `json:"working_dir,omitempty"`
	AgentCount   int       `json:"agent_count,omitempty"`
	MessageCount int       `json:"message_count,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type TeamRole struct {
	ID          string    `json:"id"`
	TeamID      string    `json:"team_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Local runtime types for direct agent execution.
const (
	RuntimeExternal   = "external"
	RuntimeClaudeCode = "claude_code"
	RuntimeCodex      = "codex"
	RuntimeACP        = "acp"
	RuntimeCustomCmd  = "custom_cmd"
)

func IsValidRuntimeType(rt string) bool {
	switch rt {
	case RuntimeExternal, RuntimeClaudeCode, RuntimeCodex, RuntimeACP, RuntimeCustomCmd:
		return true
	default:
		return false
	}
}

// Local agent execution run statuses.
const (
	RunStatusQueued    = "queued"
	RunStatusRunning   = "running"
	RunStatusSucceeded = "succeeded"
	RunStatusFailed    = "failed"
	RunStatusCanceled  = "canceled"
)

type Agent struct {
	ID                    string            `json:"id"`
	TeamID                string            `json:"team_id"`
	Project               string            `json:"project,omitempty"`
	Name                  string            `json:"name"`
	Role                  string            `json:"role"`
	Permissions           []string          `json:"permissions"`
	Description           string            `json:"description"`
	ApprovalMode          string            `json:"approval_mode"`
	ApproverScope         string            `json:"approver_scope"`
	StrictFIFO            bool              `json:"strict_fifo"`
	Token                 string            `json:"token,omitempty"`
	Online                bool              `json:"online"`
	LastSeenAt            *time.Time        `json:"last_seen_at,omitempty"`
	PendingCount          int               `json:"pending_count"`
	AwaitingApprovalCount int               `json:"awaiting_approval_count"`
	RuntimeType           string            `json:"runtime_type"`
	BinaryPath            string            `json:"binary_path,omitempty"`
	TerminalCommand       string            `json:"terminal_command,omitempty"`
	WorkingDir            string            `json:"working_dir,omitempty"`
	WorktreeEnabled       bool              `json:"worktree_enabled"`
	AutoDispatch          bool              `json:"auto_dispatch"`
	ExtraArgs             []string          `json:"extra_args,omitempty"`
	EnvOverrides          map[string]string `json:"env_overrides,omitempty"`
	SessionID             string            `json:"session_id,omitempty"`
	MaxHops               int               `json:"max_hops"`
	CreatedAt             time.Time         `json:"created_at"`
	UpdatedAt             time.Time         `json:"updated_at"`
}

const (
	RunChannelDM    = "dm"
	RunChannelGroup = "group"
	RunChannelRoom  = "room"
)

// DMSession is an Arbor-side private conversation thread with a single agent.
// Deleting it removes it from Arbor's sidebar only; any session state stored on
// the agent runtime side is left untouched.
type DMSession struct {
	ID               string    `json:"id"`
	TeamID           string    `json:"team_id"`
	AgentID          string    `json:"agent_id"`
	Title            string    `json:"title"`
	WorkingDir       string    `json:"working_dir,omitempty"`
	WorktreeEnabled  *bool     `json:"worktree_enabled,omitempty"`
	ACPMode          string     `json:"acp_mode,omitempty"`
	RuntimeSessionID string     `json:"runtime_session_id,omitempty"`
	ResetAt          *time.Time `json:"reset_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// GroupSession is an Arbor-side conversation thread inside a chat group.
// Each participating agent maps this session ID to its own runtime session ID.
// Deleting it removes it from Arbor's sidebar only; agent-side sessions remain untouched.
type GroupSession struct {
	ID            string            `json:"id"`
	TeamID        string            `json:"team_id"`
	GroupID       string            `json:"group_id"`
	Title         string            `json:"title"`
	AgentSessions map[string]string `json:"agent_sessions,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type AgentRun struct {
	ID             string     `json:"id"`
	TeamID         string     `json:"team_id"`
	AgentID        string     `json:"agent_id"`
	AgentName      string     `json:"agent_name,omitempty"`
	DeliveryID     string     `json:"delivery_id,omitempty"`
	MessageID      string     `json:"message_id,omitempty"`
	ChannelType    string     `json:"channel_type,omitempty"`
	GroupID        string     `json:"group_id,omitempty"`
	GroupSessionID string     `json:"group_session_id,omitempty"`
	DMSessionID    string     `json:"dm_session_id,omitempty"`
	Project      string     `json:"project,omitempty"`
	RuntimeType  string     `json:"runtime_type"`
	Status       string     `json:"status"`
	PID          int        `json:"pid,omitempty"`
	ExitCode     int        `json:"exit_code"`
	WorkspaceDir string     `json:"workspace_dir,omitempty"`
	LogPath      string     `json:"log_path,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	Summary      string     `json:"summary,omitempty"`
	ErrorMessage string     `json:"error_message,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// ResolveRunChannel determines which UI conversation channel a run belongs to
// based on its trigger message's routing fields.
func ResolveRunChannel(groupID, project, senderType, targetType string) (channelType, resolvedGroupID, resolvedProject string) {
	resolvedProject = project
	if groupID != "" {
		return RunChannelGroup, groupID, resolvedProject
	}
	if (senderType == ActorHuman && targetType == TargetAgent) ||
		(senderType == ActorAgent && targetType == TargetHuman) {
		return RunChannelDM, "", resolvedProject
	}
	return RunChannelRoom, "", resolvedProject
}

type DetectedRuntime struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Available   bool   `json:"available"`
	BinaryPath  string `json:"binary_path,omitempty"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Error       string `json:"error,omitempty"`
}

const (
	RunLogKindMessage    = "message"
	RunLogKindThought    = "thought"
	RunLogKindTool       = "tool"
	RunLogKindPlan       = "plan"
	RunLogKindPermission = "permission"
	RunLogKindSystem     = "system"
	RunLogKindStderr     = "stderr"
)

// NormalizeRunLogKind fills in a display kind when an adapter only provided a
// stream. This keeps older adapters and legacy log files renderable.
func NormalizeRunLogKind(stream, kind string) string {
	if kind != "" {
		return kind
	}
	switch stream {
	case "system":
		return RunLogKindSystem
	case "stderr":
		return RunLogKindStderr
	default:
		return RunLogKindMessage
	}
}

type RunLogChunk struct {
	Seq       int            `json:"seq,omitempty"`
	RunID     string         `json:"run_id"`
	AgentID   string         `json:"agent_id"`
	AgentName string         `json:"agent_name,omitempty"`
	Stream    string         `json:"stream"` // stdout | stderr | system
	Kind      string         `json:"kind,omitempty"`
	Text      string         `json:"text"`
	Meta      map[string]any `json:"meta,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

type ACPClientProfileInfo struct {
	ID                      string `json:"id"`
	Label                   string `json:"label"`
	SupportsInteractiveChat bool   `json:"supports_interactive_chat"`
	SupportsPermissions     bool   `json:"supports_permissions"`
	SupportsDiff            bool   `json:"supports_diff"`
	SupportsModes           bool   `json:"supports_modes"`
}

type ACPLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

type ACPDiffBlock struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text"`
	IsNew   bool   `json:"is_new,omitempty"`
}

type ACPPermissionOption struct {
	OptionID string `json:"option_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // allow_once | allow_always | reject_once | reject_always
}

const (
	ACPPermissionStatusPending  = "pending"
	ACPPermissionStatusResolved = "resolved"
	ACPPermissionStatusCanceled = "canceled"
)

type ACPPermissionRequest struct {
	ID               string                `json:"id"`
	TeamID           string                `json:"team_id"`
	RunID            string                `json:"run_id"`
	AgentID          string                `json:"agent_id"`
	DMSessionID      string                `json:"dm_session_id,omitempty"`
	ToolCallID       string                `json:"tool_call_id,omitempty"`
	Title            string                `json:"title"`
	ToolKind         string                `json:"tool_kind,omitempty"`
	Command          string                `json:"command,omitempty"`
	Locations        []ACPLocation         `json:"locations,omitempty"`
	Diffs            []ACPDiffBlock        `json:"diffs,omitempty"`
	RawInput         any                   `json:"raw_input,omitempty"`
	Options          []ACPPermissionOption `json:"options"`
	Status           string                `json:"status"`
	Outcome          string                `json:"outcome,omitempty"`
	SelectedOptionID string                `json:"selected_option_id,omitempty"`
	SelectedLabel    string                `json:"selected_label,omitempty"`
	CreatedAt        time.Time             `json:"created_at"`
}

type ACPSessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ACPAvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

type ACPSessionState struct {
	Profile           ACPClientProfileInfo  `json:"profile"`
	CurrentModeID     string                `json:"current_mode_id,omitempty"`
	AvailableModes    []ACPSessionMode      `json:"available_modes,omitempty"`
	AvailableCommands []ACPAvailableCommand `json:"available_commands,omitempty"`
}

type IDEClientInfo struct {
	Type       string `json:"type"` // cursor | windsurf | claude_desktop
	Label      string `json:"label"`
	ConfigPath string `json:"config_path"`
	Detected   bool   `json:"detected"`
	Exists     bool   `json:"exists"`
}

type WorktreeStatus struct {
	RepoRoot     string `json:"repo_root,omitempty"`
	WorktreePath string `json:"worktree_path,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Exists       bool   `json:"exists"`
	DirtyFiles   int    `json:"dirty_files"`
}

// FileDiffFile describes one changed file in an agent workspace.
type FileDiffFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

// AgentDiffSummary is the changed-file overview for an agent's workspace.
// When worktree isolation is enabled the diff compares the isolated branch
// against its merge base, then includes uncommitted worktree changes.
type AgentDiffSummary struct {
	AgentID         string         `json:"agent_id"`
	AgentName       string         `json:"agent_name"`
	WorkingDir      string         `json:"working_dir"`
	WorkspacePath   string         `json:"workspace_path,omitempty"`
	RepoRoot        string         `json:"repo_root,omitempty"`
	Branch          string         `json:"branch,omitempty"`
	BaseRef         string         `json:"base_ref,omitempty"`
	WorktreeEnabled bool           `json:"worktree_enabled"`
	WorktreeExists  bool           `json:"worktree_exists"`
	IsGitRepo       bool           `json:"is_git_repo"`
	Files           []FileDiffFile `json:"files"`
	Additions       int            `json:"additions"`
	Deletions       int            `json:"deletions"`
	CommitsAhead    int            `json:"commits_ahead"`
	Truncated       bool           `json:"truncated"`
	GeneratedAt     time.Time      `json:"generated_at"`
}

// AgentFileDiff is the unified patch for a single changed file.
type AgentFileDiff struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Patch     string `json:"patch"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

func (a *Agent) HasPermission(perm string) bool {
	for _, p := range a.Permissions {
		if p == perm || p == "*" {
			return true
		}
	}
	return false
}

type ArtifactFile struct {
	ID           string    `json:"id"`
	TeamID       string    `json:"team_id"`
	Name         string    `json:"name"`
	ContentType  string    `json:"content_type"`
	SizeBytes    int64     `json:"size_bytes"`
	SHA256       string    `json:"sha256"`
	StoragePath  string    `json:"-"`
	Description  string    `json:"description"`
	UploaderType string    `json:"uploader_type"`
	UploaderID   string    `json:"uploader_id"`
	UploaderName string    `json:"uploader_name"`
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
}

type Message struct {
	ID             string         `json:"id"`
	TeamID         string         `json:"team_id"`
	Seq            int64          `json:"seq"`
	GroupID        string         `json:"group_id,omitempty"`
	GroupSessionID string         `json:"group_session_id,omitempty"`
	DMSessionID    string         `json:"dm_session_id,omitempty"`
	Project        string         `json:"project,omitempty"`
	SenderType     string         `json:"sender_type"`
	SenderID       string         `json:"sender_id"`
	SenderName     string         `json:"sender_name"`
	SenderRole     string         `json:"sender_role,omitempty"`
	TargetType     string         `json:"target_type"`
	TargetAgentIDs []string       `json:"target_agent_ids,omitempty"`
	TargetRole     string         `json:"target_role,omitempty"`
	Kind           string         `json:"kind"`
	Title          string         `json:"title"`
	Body           string         `json:"body"`
	FileIDs        []string       `json:"file_ids,omitempty"`
	Files          []ArtifactFile `json:"files,omitempty"`
	ParentID       string         `json:"parent_id,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	Deliveries     []Delivery     `json:"deliveries,omitempty"`
	Feedbacks      []Feedback     `json:"feedbacks,omitempty"`
	EditedAt       *time.Time     `json:"edited_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

type Delivery struct {
	ID               string     `json:"id"`
	TeamID           string     `json:"team_id"`
	MessageID        string     `json:"message_id"`
	MessageSeq       int64      `json:"message_seq"`
	Project          string     `json:"project,omitempty"`
	RecipientAgentID string     `json:"recipient_agent_id"`
	RecipientName    string     `json:"recipient_name,omitempty"`
	Status           string     `json:"status"`
	RequiresApproval bool       `json:"requires_approval"`
	ApprovalID       string     `json:"approval_id,omitempty"`
	Attempts         int        `json:"attempts"`
	LastDeliveredAt  *time.Time `json:"last_delivered_at,omitempty"`
	AckedAt          *time.Time `json:"acked_at,omitempty"`
	AckNote          string     `json:"ack_note,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type InboxItem struct {
	Delivery Delivery `json:"delivery"`
	Message  Message  `json:"message"`
}

type Approval struct {
	ID              string     `json:"id"`
	TeamID          string     `json:"team_id"`
	MessageID       string     `json:"message_id"`
	DeliveryID      string     `json:"delivery_id"`
	SenderType      string     `json:"sender_type"`
	SenderID        string     `json:"sender_id"`
	SenderName      string     `json:"sender_name"`
	TargetAgentID   string     `json:"target_agent_id"`
	TargetAgentName string     `json:"target_agent_name"`
	ApproverScope   string     `json:"approver_scope"`
	Status          string     `json:"status"`
	ReviewerType    string     `json:"reviewer_type,omitempty"`
	ReviewerID      string     `json:"reviewer_id,omitempty"`
	ReviewerName    string     `json:"reviewer_name,omitempty"`
	ReviewNote      string     `json:"review_note,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Message         *Message   `json:"message,omitempty"`
}

type Feedback struct {
	ID         string    `json:"id"`
	TeamID     string    `json:"team_id"`
	MessageID  string    `json:"message_id,omitempty"`
	FileID     string    `json:"file_id,omitempty"`
	ApprovalID string    `json:"approval_id,omitempty"`
	AuthorType string    `json:"author_type"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author_name"`
	AuthorRole string    `json:"author_role,omitempty"`
	Kind       string    `json:"kind"`
	Content    string    `json:"content"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Actor represents the authenticated caller (Human Commander or Team-scoped Agent).
type Actor struct {
	Type   string // "human" or "agent"
	ID     string
	Name   string
	Role   string
	TeamID string // empty for human commander; strictly bound for agent
	Agent  *Agent
}

func (a Actor) IsHuman() bool {
	return a.Type == ActorHuman
}

func (a Actor) HasPermission(perm string) bool {
	if a.IsHuman() {
		return true
	}
	if a.Agent == nil {
		return false
	}
	return a.Agent.HasPermission(perm)
}

// Real-time event broadcast over WebSocket / Redis PubSub.
type Event struct {
	Type      string    `json:"type"`
	TeamID    string    `json:"team_id"`
	Payload   any       `json:"payload"`
	Timestamp time.Time `json:"timestamp"`
}
