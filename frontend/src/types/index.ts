export type Role = 'lead' | 'developer' | 'reviewer' | 'observer' | 'custom' | string;

export type ApprovalMode = 'auto' | 'require_approval';
export type ApproverScope = 'human_only' | 'human_or_agent' | 'target_self' | 'any_member';

export const APPROVER_SCOPE_OPTIONS: { value: ApproverScope; label: string; desc: string }[] = [
  {
    value: 'any_member',
    label: '团队成员互审（Developer 可互相解锁）',
    desc: '人工或同团队任意非发送方 Agent（含 Developer 互审）均可审批解锁',
  },
  {
    value: 'target_self',
    label: '接收方自审（仅群聊/多人）',
    desc: '群聊或多接收方消息中，目标接收 Agent、Reviewer/Lead 或人工均可审批；私聊始终不可自审',
  },
  {
    value: 'human_or_agent',
    label: '仅人工或 Reviewer / Lead 审批',
    desc: '需人工或具备 approval.review 权限的 Agent 审批',
  },
  {
    value: 'human_only',
    label: '仅限人工审批（Human Commander）',
    desc: '严格仅限人类指挥官审批后投递',
  },
];

export interface Team {
  id: string;
  name: string;
  slug: string;
  description: string;
  agent_count?: number;
  pending_approvals?: number;
  created_at: string;
  updated_at: string;
}

export interface Project {
  id: string;
  team_id: string;
  name: string;
  key: string;
  description: string;
  working_dir?: string;
  agent_count?: number;
  message_count?: number;
  created_at: string;
  updated_at: string;
}

export interface TeamRole {
  id: string;
  team_id: string;
  name: string;
  description: string;
  permissions: string[];
  created_at: string;
  updated_at: string;
}

export interface ChatGroup {
  id: string;
  team_id: string;
  name: string;
  description: string;
  member_agent_ids: string[];
  created_by_type: string;
  created_by_id: string;
  created_by_name: string;
  created_at: string;
  updated_at: string;
}

export interface DMSession {
  id: string;
  team_id: string;
  agent_id: string;
  title: string;
  working_dir?: string;
  worktree_enabled?: boolean;
  acp_mode?: string;
  runtime_session_id?: string;
  reset_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface GroupSession {
  id: string;
  team_id: string;
  group_id: string;
  title: string;
  agent_sessions?: Record<string, string>;
  created_at: string;
  updated_at: string;
}

export type RuntimeType = 'external' | 'claude_code' | 'codex' | 'acp' | 'custom_cmd';

export interface Agent {
  id: string;
  team_id: string;
  project?: string;
  name: string;
  role: Role;
  permissions: string[];
  description: string;
  approval_mode: ApprovalMode;
  approver_scope: ApproverScope;
  strict_fifo?: boolean;
  token?: string;
  online: boolean;
  last_seen_at?: string;
  pending_count: number;
  awaiting_approval_count: number;
  runtime_type: RuntimeType;
  binary_path?: string;
  terminal_command?: string;
  working_dir?: string;
  worktree_enabled?: boolean;
  auto_dispatch?: boolean;
  extra_args?: string[];
  env_overrides?: Record<string, string>;
  session_id?: string;
  max_hops?: number;
  created_at: string;
  updated_at: string;
}

export interface DetectedRuntime {
  type: RuntimeType;
  label: string;
  available: boolean;
  binary_path?: string;
  version?: string;
  description?: string;
  error?: string;
}

export interface AgentRun {
  id: string;
  team_id: string;
  agent_id: string;
  agent_name?: string;
  delivery_id?: string;
  message_id?: string;
  channel_type?: 'dm' | 'group' | 'room';
  group_id?: string;
  group_session_id?: string;
  dm_session_id?: string;
  project?: string;
  runtime_type: RuntimeType;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled';
  pid?: number;
  exit_code: number;
  workspace_dir?: string;
  log_path?: string;
  session_id?: string;
  summary?: string;
  error_message?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
}

export interface AgentTerminalStatus {
  agent_id: string;
  running: boolean;
  pid?: number;
  command?: string;
  started_at?: string;
  exited_at?: string;
  exit_code?: number;
  cols?: number;
  rows?: number;
  error?: string;
}

export interface TerminalShell {
  id: string;
  label: string;
  path?: string;
  args?: string[];
  available: boolean;
  default: boolean;
}

export interface TerminalShellsInfo {
  platform: string;
  default_id: string;
  shells: TerminalShell[];
}

export interface TerminalServerEvent {
  type: 'state' | 'output' | 'history' | 'exit' | 'error';
  data?: string;
  cols?: number;
  rows?: number;
  status?: AgentTerminalStatus;
  exit_code?: number;
  error?: string;
}

export interface RunLogChunk {
  seq?: number;
  run_id: string;
  agent_id: string;
  agent_name?: string;
  stream: 'stdout' | 'stderr' | 'system' | string;
  kind?: 'message' | 'thought' | 'tool' | 'plan' | 'permission' | 'system' | 'stderr' | string;
  text: string;
  meta?: Record<string, unknown>;
  timestamp: string;
}

export interface ACPClientProfileInfo {
  id: string;
  label: string;
  supports_interactive_chat: boolean;
  supports_permissions: boolean;
  supports_diff: boolean;
  supports_modes: boolean;
}

export interface ACPLocation {
  path: string;
  line?: number;
}

export interface ACPDiffBlock {
  path: string;
  old_text?: string;
  new_text: string;
  is_new?: boolean;
}

export interface ACPPermissionOption {
  option_id: string;
  name: string;
  kind: 'allow_once' | 'allow_always' | 'reject_once' | 'reject_always' | string;
}

export interface ACPPermissionRequest {
  id: string;
  team_id: string;
  run_id: string;
  agent_id: string;
  dm_session_id?: string;
  tool_call_id?: string;
  title: string;
  tool_kind?: string;
  command?: string;
  locations?: ACPLocation[];
  diffs?: ACPDiffBlock[];
  raw_input?: unknown;
  options: ACPPermissionOption[];
  status: 'pending' | 'resolved' | 'canceled' | string;
  outcome?: 'selected' | 'cancelled' | string;
  selected_option_id?: string;
  selected_label?: string;
  created_at: string;
}

export interface ACPSessionMode {
  id: string;
  name: string;
  description?: string;
}

export interface ACPAvailableCommand {
  name: string;
  description?: string;
  hint?: string;
}

export interface ACPSessionState {
  profile: ACPClientProfileInfo;
  current_mode_id?: string;
  available_modes?: ACPSessionMode[];
  available_commands?: ACPAvailableCommand[];
}

export interface IDEClientInfo {
  type: 'cursor' | 'windsurf' | 'claude_desktop' | string;
  label: string;
  config_path: string;
  detected: boolean;
  exists: boolean;
}

export interface AccessPlugin {
  id: string;
  label: string;
  icon: string;
  order: number;
  language: string;
  content: string;
}

export interface IDESyncResult {
  client_type: string;
  server_key: string;
  config_path: string;
  backup_path?: string;
}

export interface WorktreeStatus {
  repo_root?: string;
  worktree_path?: string;
  branch?: string;
  exists: boolean;
  dirty_files: number;
}

export interface FileDiffFile {
  path: string;
  old_path?: string;
  status: 'modified' | 'added' | 'deleted' | 'renamed' | 'copied' | 'untracked' | 'conflicted' | 'type_changed' | string;
  additions: number;
  deletions: number;
  binary: boolean;
}

export interface AgentDiffSummary {
  agent_id: string;
  agent_name: string;
  working_dir: string;
  workspace_path?: string;
  repo_root?: string;
  branch?: string;
  base_ref?: string;
  worktree_enabled: boolean;
  worktree_exists: boolean;
  is_git_repo: boolean;
  files: FileDiffFile[];
  additions: number;
  deletions: number;
  commits_ahead: number;
  truncated: boolean;
  generated_at: string;
}

export interface AgentFileDiff {
  path: string;
  old_path?: string;
  status: string;
  patch: string;
  additions: number;
  deletions: number;
  binary: boolean;
  truncated: boolean;
}

export interface ArtifactFile {
  id: string;
  team_id: string;
  name: string;
  content_type: string;
  size_bytes: number;
  sha256: string;
  description: string;
  uploader_type: 'human' | 'agent' | string;
  uploader_id: string;
  uploader_name: string;
  version: number;
  created_at: string;
}

export interface Delivery {
  id: string;
  team_id: string;
  message_id: string;
  message_seq: number;
  recipient_agent_id: string;
  recipient_name?: string;
  status: 'awaiting_approval' | 'pending' | 'delivered' | 'acked' | 'rejected' | 'changes_requested';
  requires_approval: boolean;
  approval_id?: string;
  attempts: number;
  last_delivered_at?: string;
  acked_at?: string;
  ack_note?: string;
  created_at: string;
  updated_at: string;
}

export interface Feedback {
  id: string;
  team_id: string;
  message_id?: string;
  file_id?: string;
  approval_id?: string;
  author_type: 'human' | 'agent' | string;
  author_id: string;
  author_name: string;
  author_role?: string;
  kind: 'suggestion' | 'question' | 'issue' | 'change_request' | 'comment' | 'praise';
  content: string;
  status: string;
  created_at: string;
}

export interface Message {
  id: string;
  team_id: string;
  seq: number;
  group_id?: string;
  group_session_id?: string;
  dm_session_id?: string;
  project?: string;
  sender_type: 'human' | 'agent' | 'system';
  sender_id: string;
  sender_name: string;
  sender_role?: string;
  target_type: 'agent' | 'role' | 'team' | 'group' | 'human';
  target_agent_ids?: string[];
  target_role?: string;
  kind: string;
  title: string;
  body: string;
  file_ids?: string[];
  files?: ArtifactFile[];
  parent_id?: string;
  metadata?: Record<string, unknown>;
  deliveries?: Delivery[];
  feedbacks?: Feedback[];
  edited_at?: string;
  created_at: string;
}

export interface Approval {
  id: string;
  team_id: string;
  message_id: string;
  delivery_id: string;
  sender_type: string;
  sender_id: string;
  sender_name: string;
  target_agent_id: string;
  target_agent_name: string;
  approver_scope: ApproverScope;
  status: 'pending' | 'approved' | 'rejected' | 'changes_requested';
  reviewer_type?: string;
  reviewer_id?: string;
  reviewer_name?: string;
  review_note?: string;
  reviewed_at?: string;
  created_at: string;
  updated_at: string;
  message?: Message;
}

export interface HealthInfo {
  status: string;
  db_driver: string;
  broker_backend: string;
}

export const ALL_PERMISSIONS = [
  { key: 'message.send', label: '发送定向/角色消息' },
  { key: 'message.broadcast', label: '项目广播' },
  { key: 'file.upload', label: '上传协作文件' },
  { key: 'file.read', label: '读取/下载文件' },
  { key: 'approval.review', label: '审批协作请求' },
  { key: 'feedback.create', label: '提出反馈/建议' },
  { key: 'agent.manage', label: '管理团队 Agent' },
  { key: 'agent.wake', label: '唤醒协作成员' },
  { key: 'project.manage', label: '管理项目' },
  { key: 'project.cross', label: '跨项目协作' },
] as const;

export const ROLE_PRESETS: Record<string, { label: string; permissions: string[] }> = {
  lead: {
    label: 'Lead / 架构师',
    permissions: ALL_PERMISSIONS.map((p) => p.key),
  },
  developer: {
    label: 'Developer / 开发者',
    permissions: ['message.send', 'message.broadcast', 'file.upload', 'file.read', 'feedback.create', 'agent.wake'],
  },
  reviewer: {
    label: 'Reviewer / 审核者',
    permissions: ['message.send', 'file.upload', 'file.read', 'approval.review', 'feedback.create', 'agent.wake'],
  },
  observer: {
    label: 'Observer / 观察者',
    permissions: ['file.read', 'feedback.create'],
  },
};

export interface MCPSettings {
  port: number;
  active_port: number;
  base_url: string;
  mcp_url: string;
  fixed: boolean;
  fallback_error?: string;
}

