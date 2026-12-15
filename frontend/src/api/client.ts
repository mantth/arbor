import type {
  ACPClientProfileInfo,
  ACPPermissionRequest,
  ACPSessionState,
  AccessPlugin,
  Agent,
  AgentDiffSummary,
  AgentFileDiff,
  AgentRun,
  AgentTerminalStatus,
  Approval,
  ArtifactFile,
  ChatGroup,
  DMSession,
  DetectedRuntime,
  Feedback,
  GroupSession,
  HealthInfo,
  IDEClientInfo,
  IDESyncResult,
  MCPSettings,
  Message,
  Project,
  RunLogChunk,
  RuntimeType,
  Team,
  TeamRole,
  TerminalServerEvent,
  TerminalShellsInfo,
  WorktreeStatus,
} from '../types';

const DEFAULT_TOKEN = 'ateam-commander-dev';
export const LOCAL_PROFILE_ID = '__local__';

const PROFILES_STORAGE_KEY = 'ateam_server_profiles';
const ACTIVE_PROFILE_STORAGE_KEY = 'ateam_active_profile_id';
const ACTOR_NAME_STORAGE_KEY = 'ateam_actor_name';

export interface ServerProfile {
  id: string;
  name: string;
  baseUrl: string;
  token: string;
  isLocal?: boolean;
}

export interface DesktopConnectionInfo {
  is_desktop: boolean;
  base_url: string;
  mcp_url: string;
  admin_token: string;
  data_dir: string;
}

let desktopInfo: DesktopConnectionInfo | null = null;
let desktopInitPromise: Promise<DesktopConnectionInfo | null> | null = null;

export function initDesktopBridge(): Promise<DesktopConnectionInfo | null> {
  if (desktopInitPromise) return desktopInitPromise;
  desktopInitPromise = fetch('/ateam-desktop-config.json', { cache: 'no-store' })
    .then(async (res) => {
      if (!res.ok) return null;
      const contentType = res.headers.get('content-type') || '';
      if (!contentType.includes('application/json')) return null;
      const data = (await res.json()) as DesktopConnectionInfo;
      if (data && data.is_desktop && data.base_url) {
        desktopInfo = data;
        return data;
      }
      return null;
    })
    .catch(() => null);
  return desktopInitPromise;
}

export function getDesktopInfo(): DesktopConnectionInfo | null {
  return desktopInfo;
}

export function getServerProfiles(): ServerProfile[] {
  try {
    const raw = localStorage.getItem(PROFILES_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (p): p is ServerProfile =>
        Boolean(p && typeof p.id === 'string' && typeof p.name === 'string' && typeof p.baseUrl === 'string'),
    );
  } catch {
    return [];
  }
}

export function saveServerProfiles(profiles: ServerProfile[]) {
  localStorage.setItem(PROFILES_STORAGE_KEY, JSON.stringify(profiles));
}

export function getActiveProfileId(): string {
  const saved = localStorage.getItem(ACTIVE_PROFILE_STORAGE_KEY);
  if (!saved || saved === LOCAL_PROFILE_ID) return LOCAL_PROFILE_ID;
  const exists = getServerProfiles().some((p) => p.id === saved);
  return exists ? saved : LOCAL_PROFILE_ID;
}

export function setActiveProfileId(id: string) {
  localStorage.setItem(ACTIVE_PROFILE_STORAGE_KEY, id || LOCAL_PROFILE_ID);
}

export function getActiveServerProfile(): ServerProfile {
  const activeId = getActiveProfileId();
  if (activeId !== LOCAL_PROFILE_ID) {
    const found = getServerProfiles().find((p) => p.id === activeId);
    if (found) return found;
  }
  return {
    id: LOCAL_PROFILE_ID,
    name: desktopInfo?.is_desktop ? 'Local Embedded Engine' : 'Default Local Server',
    baseUrl: desktopInfo?.base_url ? desktopInfo.base_url.replace(/\/+$/, '') : '',
    token: desktopInfo?.admin_token || localStorage.getItem('ateam_token') || DEFAULT_TOKEN,
    isLocal: true,
  };
}

export function isRemoteConnection(): boolean {
  return getActiveProfileId() !== LOCAL_PROFILE_ID;
}

export function getActorName(): string {
  return localStorage.getItem(ACTOR_NAME_STORAGE_KEY) || '';
}

export function setActorNameStorage(name: string) {
  const trimmed = name.trim();
  if (trimmed) {
    localStorage.setItem(ACTOR_NAME_STORAGE_KEY, trimmed);
  } else {
    localStorage.removeItem(ACTOR_NAME_STORAGE_KEY);
  }
}

export async function pickLocalDirectory(title?: string): Promise<string | null> {
  if (!desktopInfo?.is_desktop) return null;
  const res = await fetch('/ateam-desktop/pick-directory', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: title || 'Select Workspace Directory' }),
  });
  if (!res.ok) return null;
  const data = (await res.json()) as { path?: string };
  return data.path || null;
}

export function getStoredToken(): string {
  return getActiveServerProfile().token;
}

export function setStoredToken(token: string) {
  const activeId = getActiveProfileId();
  if (activeId !== LOCAL_PROFILE_ID) {
    const list = getServerProfiles().map((p) => (p.id === activeId ? { ...p, token } : p));
    saveServerProfiles(list);
    return;
  }
  localStorage.setItem('ateam_token', token);
}

export function getApiBase(): string {
  const active = getActiveServerProfile();
  return active.baseUrl ? active.baseUrl.replace(/\/+$/, '') : '';
}

export async function testServerConnection(
  baseUrl: string,
  token: string,
): Promise<{
  ok: boolean;
  health?: HealthInfo;
  actorName?: string;
  actorRole?: string;
  error?: string;
}> {
  const cleanBase = baseUrl.trim().replace(/\/+$/, '');
  try {
    const healthRes = await fetch(`${cleanBase}/api/v1/health`);
    if (!healthRes.ok) {
      return { ok: false, error: `Health check failed (HTTP ${healthRes.status})` };
    }
    const health = (await healthRes.json()) as HealthInfo;

    const meRes = await fetch(`${cleanBase}/api/v1/me`, {
      headers: token ? { Authorization: `Bearer ${token.trim()}` } : {},
    });
    if (!meRes.ok) {
      return {
        ok: false,
        health,
        error: meRes.status === 401 ? 'Token authentication failed (401 Unauthorized)' : `Auth check failed (HTTP ${meRes.status})`,
      };
    }
    const me = (await meRes.json()) as { name?: string; role?: string };
    return { ok: true, health, actorName: me.name, actorRole: me.role };
  } catch (err) {
    return { ok: false, error: (err as Error).message || 'Network error' };
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const token = getStoredToken();
  const actorName = getActorName();
  const headers = new Headers(init.headers);
  if (token) {
    headers.set('Authorization', `Bearer ${token}`);
  }
  if (actorName) {
    headers.set('X-Actor-Name', actorName);
  }
  if (!(init.body instanceof FormData) && !headers.has('Content-Type') && init.body) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(`${getApiBase()}${path}`, { ...init, headers });
  if (res.status === 204) {
    return undefined as unknown as T;
  }
  const text = await res.text();
  let data: unknown = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text };
  }
  if (!res.ok) {
    const msg = (data as { error?: string })?.error || `HTTP ${res.status}`;
    throw new Error(msg);
  }
  return data as T;
}

export const api = {
  health: () => request<HealthInfo>('/api/v1/health'),

  listLocalRuntimes: () =>
    request<{ runtimes: DetectedRuntime[] }>('/api/v1/local/runtimes').then((r) => r.runtimes || []),
  listACPProfiles: () =>
    request<{ profiles: ACPClientProfileInfo[] }>('/api/v1/local/acp-profiles').then(
      (r) => r.profiles || [],
    ),
  getAgentACPState: (teamId: string, agentId: string, dmSessionId?: string) => {
    const sp = new URLSearchParams();
    if (dmSessionId) sp.set('dm_session_id', dmSessionId);
    const qs = sp.toString();
    return request<{ state: ACPSessionState }>(
      `/api/v1/teams/${teamId}/agents/${agentId}/acp-state${qs ? `?${qs}` : ''}`,
    ).then((r) => r.state);
  },
  setAgentACPMode: (
    teamId: string,
    agentId: string,
    payload: { dm_session_id?: string; mode_id: string },
  ) =>
    request<{ state: ACPSessionState }>(`/api/v1/teams/${teamId}/agents/${agentId}/acp-mode`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }).then((r) => r.state),
  listACPPermissions: (
    teamId: string,
    params: { agent_id?: string; dm_session_id?: string; run_id?: string } = {},
  ) => {
    const sp = new URLSearchParams();
    if (params.agent_id) sp.set('agent_id', params.agent_id);
    if (params.dm_session_id) sp.set('dm_session_id', params.dm_session_id);
    if (params.run_id) sp.set('run_id', params.run_id);
    const qs = sp.toString();
    return request<{ permissions: ACPPermissionRequest[] }>(
      `/api/v1/teams/${teamId}/acp/permissions${qs ? `?${qs}` : ''}`,
    ).then((r) => r.permissions || []);
  },
  respondACPPermission: (
    teamId: string,
    permissionId: string,
    payload: { outcome: 'selected' | 'cancelled'; option_id?: string },
  ) =>
    request<{ permission: ACPPermissionRequest }>(
      `/api/v1/teams/${teamId}/acp/permissions/${permissionId}/respond`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ).then((r) => r.permission),
  listTerminalShells: () => request<TerminalShellsInfo>('/api/v1/local/terminal-shells'),
  testLocalRuntime: (payload: { runtime_type: RuntimeType; binary_path?: string }) =>
    request<{ runtime: DetectedRuntime }>('/api/v1/local/runtimes/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }).then((r) => r.runtime),
  listIDEClients: () =>
    request<{ clients: IDEClientInfo[] }>('/api/v1/local/ide-clients').then((r) => r.clients || []),
  getMCPSettings: () => request<MCPSettings>('/api/v1/local/mcp-settings'),
  updateMCPSettings: async (port: number) => {
    const res = await request<MCPSettings>('/api/v1/local/mcp-settings', {
      method: 'PUT',
      body: JSON.stringify({ port }),
    });
    if (desktopInfo && res.mcp_url) {
      desktopInfo = { ...desktopInfo, mcp_url: res.mcp_url };
    }
    return res;
  },
  getAgentAccess: (teamId: string, agentId: string, lang: string) =>
    request<{ plugins: AccessPlugin[]; sync_targets: IDEClientInfo[] }>(
      `/api/v1/teams/${teamId}/agents/${agentId}/access?lang=${encodeURIComponent(lang)}`,
    ).then((r) => ({ plugins: r.plugins || [], syncTargets: r.sync_targets || [] })),
  syncAgentAccess: (
    teamId: string,
    agentId: string,
    targetId: string,
    serverUrl?: string,
  ) =>
    request<IDESyncResult>(`/api/v1/teams/${teamId}/agents/${agentId}/access/sync`, {
      method: 'POST',
      body: JSON.stringify({ target_id: targetId, server_url: serverUrl }),
    }),
  syncIDEConfig: (payload: { client_type: string; team_id: string; agent_id: string; server_url?: string }) =>
    request<IDESyncResult>('/api/v1/local/ide-config/sync', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getAgentWorktree: (teamId: string, agentId: string) =>
    request<{ worktree: WorktreeStatus; error?: string }>(`/api/v1/teams/${teamId}/agents/${agentId}/worktree`),
  removeAgentWorktree: (teamId: string, agentId: string) =>
    request<{ ok: boolean }>(`/api/v1/teams/${teamId}/agents/${agentId}/worktree`, { method: 'DELETE' }),
  getAgentDiff: (teamId: string, agentId: string) =>
    request<{ diff: AgentDiffSummary }>(`/api/v1/teams/${teamId}/agents/${agentId}/diff`).then(
      (r) => r.diff,
    ),
  getAgentFileDiff: (teamId: string, agentId: string, path: string) => {
    const sp = new URLSearchParams({ path });
    return request<{ file: AgentFileDiff }>(
      `/api/v1/teams/${teamId}/agents/${agentId}/diff/file?${sp.toString()}`,
    ).then((r) => r.file);
  },

  listTeams: () => request<{ teams: Team[] }>('/api/v1/teams').then((r) => r.teams || []),
  createTeam: (payload: { name: string; slug?: string; description?: string }) =>
    request<Team>('/api/v1/teams', { method: 'POST', body: JSON.stringify(payload) }),
  updateTeam: (teamId: string, payload: Partial<{ name: string; description: string }>) =>
    request<Team>(`/api/v1/teams/${teamId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteTeam: (teamId: string) =>
    request<void>(`/api/v1/teams/${teamId}`, { method: 'DELETE' }),

  listProjects: (teamId: string) =>
    request<{ projects: Project[] }>(`/api/v1/teams/${teamId}/projects`).then((r) => r.projects || []),
  createProject: (
    teamId: string,
    payload: { name: string; key?: string; description?: string; working_dir?: string },
  ) =>
    request<Project>(`/api/v1/teams/${teamId}/projects`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateProject: (
    teamId: string,
    projectId: string,
    payload: Partial<{ name: string; description: string; working_dir: string }>,
  ) =>
    request<Project>(`/api/v1/teams/${teamId}/projects/${projectId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteProject: (teamId: string, projectId: string) =>
    request<void>(`/api/v1/teams/${teamId}/projects/${projectId}`, { method: 'DELETE' }),

  listRoles: (teamId: string) =>
    request<{ roles: TeamRole[] }>(`/api/v1/teams/${teamId}/roles`).then((r) => r.roles || []),
  createRole: (teamId: string, payload: { name: string; description?: string; permissions: string[] }) =>
    request<TeamRole>(`/api/v1/teams/${teamId}/roles`, { method: 'POST', body: JSON.stringify(payload) }),
  updateRole: (
    teamId: string,
    roleId: string,
    payload: { name: string; description?: string; permissions: string[] },
  ) =>
    request<TeamRole>(`/api/v1/teams/${teamId}/roles/${roleId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteRole: (teamId: string, roleId: string) =>
    request<void>(`/api/v1/teams/${teamId}/roles/${roleId}`, { method: 'DELETE' }),

  listChatGroups: (teamId: string) =>
    request<{ groups: ChatGroup[] }>(`/api/v1/teams/${teamId}/groups`).then((r) => r.groups || []),
  createChatGroup: (
    teamId: string,
    payload: { name: string; description?: string; member_agent_ids: string[] },
  ) =>
    request<ChatGroup>(`/api/v1/teams/${teamId}/groups`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateChatGroup: (
    teamId: string,
    groupId: string,
    payload: { name: string; description?: string; member_agent_ids: string[] },
  ) =>
    request<ChatGroup>(`/api/v1/teams/${teamId}/groups/${groupId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteChatGroup: (teamId: string, groupId: string) =>
    request<void>(`/api/v1/teams/${teamId}/groups/${groupId}`, { method: 'DELETE' }),

  listDMSessions: (teamId: string, agentId?: string) => {
    const sp = new URLSearchParams();
    if (agentId) sp.set('agent_id', agentId);
    const qs = sp.toString();
    return request<{ dm_sessions: DMSession[] }>(
      `/api/v1/teams/${teamId}/dm-sessions${qs ? `?${qs}` : ''}`,
    ).then((r) => r.dm_sessions || []);
  },
  createDMSession: (
    teamId: string,
    agentId: string,
    payload: { title?: string; working_dir?: string; worktree_enabled?: boolean } = {},
  ) =>
    request<DMSession>(`/api/v1/teams/${teamId}/agents/${agentId}/dm-sessions`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateDMSession: (
    teamId: string,
    sessionId: string,
    payload: { title?: string; working_dir?: string; worktree_enabled?: boolean },
  ) =>
    request<DMSession>(`/api/v1/teams/${teamId}/dm-sessions/${sessionId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  resetDMSession: (teamId: string, sessionId: string) =>
    request<DMSession>(`/api/v1/teams/${teamId}/dm-sessions/${sessionId}/reset`, {
      method: 'POST',
    }),
  deleteDMSession: (teamId: string, sessionId: string) =>
    request<void>(`/api/v1/teams/${teamId}/dm-sessions/${sessionId}`, { method: 'DELETE' }),

  listGroupSessions: (teamId: string, groupId?: string) => {
    const sp = new URLSearchParams();
    if (groupId) sp.set('group_id', groupId);
    const qs = sp.toString();
    return request<{ group_sessions: GroupSession[] }>(
      `/api/v1/teams/${teamId}/group-sessions${qs ? `?${qs}` : ''}`,
    ).then((r) => r.group_sessions || []);
  },
  createGroupSession: (teamId: string, groupId: string, payload: { title?: string } = {}) =>
    request<GroupSession>(`/api/v1/teams/${teamId}/groups/${groupId}/sessions`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateGroupSession: (teamId: string, sessionId: string, payload: { title: string }) =>
    request<GroupSession>(`/api/v1/teams/${teamId}/group-sessions/${sessionId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  resetGroupSessionAgent: (teamId: string, sessionId: string, agentId: string) =>
    request<GroupSession>(
      `/api/v1/teams/${teamId}/group-sessions/${sessionId}/agents/${agentId}/reset`,
      { method: 'POST' },
    ),
  deleteGroupSession: (teamId: string, sessionId: string) =>
    request<void>(`/api/v1/teams/${teamId}/group-sessions/${sessionId}`, { method: 'DELETE' }),

  listAgents: (teamId: string) =>
    request<{ agents: Agent[] }>(`/api/v1/teams/${teamId}/agents`).then((r) => r.agents || []),
  createAgent: (
    teamId: string,
    payload: {
      name: string;
      project?: string;
      role: string;
      permissions?: string[];
      description?: string;
      approval_mode: string;
      approver_scope: string;
      strict_fifo?: boolean;
      runtime_type?: RuntimeType;
      binary_path?: string;
      terminal_command?: string;
      working_dir?: string;
      worktree_enabled?: boolean;
      auto_dispatch?: boolean;
      extra_args?: string[];
      max_hops?: number;
    },
  ) => request<Agent>(`/api/v1/teams/${teamId}/agents`, { method: 'POST', body: JSON.stringify(payload) }),
  updateAgent: (
    teamId: string,
    agentId: string,
    payload: Partial<{
      name: string;
      project: string;
      role: string;
      permissions: string[];
      description: string;
      approval_mode: string;
      approver_scope: string;
      strict_fifo: boolean;
      runtime_type: RuntimeType;
      binary_path: string;
      terminal_command: string;
      working_dir: string;
      worktree_enabled: boolean;
      auto_dispatch: boolean;
      extra_args: string[];
      session_id: string;
      max_hops: number;
    }>,
  ) => request<Agent>(`/api/v1/teams/${teamId}/agents/${agentId}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  rotateAgentToken: (teamId: string, agentId: string) =>
    request<Agent>(`/api/v1/teams/${teamId}/agents/${agentId}/rotate-token`, { method: 'POST' }),
  dispatchAgent: (teamId: string, agentId: string) =>
    request<{ ok: boolean; agent_id: string }>(`/api/v1/teams/${teamId}/agents/${agentId}/dispatch`, {
      method: 'POST',
    }),
  deleteAgent: (teamId: string, agentId: string) =>
    request<void>(`/api/v1/teams/${teamId}/agents/${agentId}`, { method: 'DELETE' }),

  listAgentRuns: (
    teamId: string,
    params: { agent_id?: string; status?: string; limit?: number; offset?: number } = {},
  ) => {
    const sp = new URLSearchParams();
    if (params.agent_id) sp.set('agent_id', params.agent_id);
    if (params.status) sp.set('status', params.status);
    if (params.limit) sp.set('limit', String(params.limit));
    if (params.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ runs: AgentRun[] }>(`/api/v1/teams/${teamId}/runs${qs ? `?${qs}` : ''}`).then(
      (r) => r.runs || [],
    );
  },
  getAgentRunLogs: (teamId: string, runId: string) =>
    request<{ run_id: string; logs: string; entries?: RunLogChunk[] }>(
      `/api/v1/teams/${teamId}/runs/${runId}/logs`,
    ),
  cancelAgentRun: (teamId: string, runId: string) =>
    request<{ ok: boolean; run_id: string }>(`/api/v1/teams/${teamId}/runs/${runId}/cancel`, {
      method: 'POST',
    }),
  deleteAgentRun: (teamId: string, runId: string) =>
    request<{ ok: boolean; run_id: string }>(`/api/v1/teams/${teamId}/runs/${runId}`, {
      method: 'DELETE',
    }),
  clearAgentRuns: (teamId: string, params?: { agent_id?: string; status?: string }) => {
    const qs = new URLSearchParams();
    if (params?.agent_id) qs.set('agent_id', params.agent_id);
    if (params?.status) qs.set('status', params.status);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<{ ok: boolean; deleted: number }>(`/api/v1/teams/${teamId}/runs${suffix}`, {
      method: 'DELETE',
    });
  },

  listAgentTerminals: (teamId: string) =>
    request<{ terminals: AgentTerminalStatus[] }>(`/api/v1/teams/${teamId}/terminals`).then(
      (r) => r.terminals || [],
    ),

  listMessages: (
    teamId: string,
    params: {
      q?: string;
      kind?: string;
      sender?: string;
      project?: string;
      limit?: number;
      before_seq?: number;
      since_seq?: number;
      group_id?: string;
      group_session_id?: string;
      dm_session_id?: string;
    } = {},
  ) => {
    const sp = new URLSearchParams();
    sp.set('limit', String(params.limit || 30));
    if (params.q) sp.set('q', params.q);
    if (params.kind && params.kind !== 'all') sp.set('kind', params.kind);
    if (params.sender) sp.set('sender', params.sender);
    if (params.project) sp.set('project', params.project);
    if (params.before_seq && params.before_seq > 0) sp.set('before_seq', String(params.before_seq));
    if (params.since_seq && params.since_seq > 0) sp.set('since_seq', String(params.since_seq));
    if (params.group_id) sp.set('group_id', params.group_id);
    if (params.group_session_id) sp.set('group_session_id', params.group_session_id);
    if (params.dm_session_id) sp.set('dm_session_id', params.dm_session_id);
    return request<{ messages: Message[] }>(`/api/v1/teams/${teamId}/messages?${sp.toString()}`).then(
      (r) => r.messages || [],
    );
  },
  sendMessage: (
    teamId: string,
    payload: {
      target_type: 'agent' | 'role' | 'team' | 'group';
      target_agent_ids?: string[];
      target_role?: string;
      group_id?: string;
      group_session_id?: string;
      dm_session_id?: string;
      project?: string;
      kind: string;
      title: string;
      body: string;
      metadata?: Record<string, unknown>;
      file_ids?: string[];
      parent_id?: string;
      force_approval?: boolean;
      approver_scope?: string;
      bypass_approval?: boolean;
    },
  ) => request<Message>(`/api/v1/teams/${teamId}/messages`, { method: 'POST', body: JSON.stringify(payload) }),
  updateMessage: (
    teamId: string,
    messageId: string,
    payload: { title?: string; body?: string; kind?: string; file_ids?: string[]; requeue?: boolean },
  ) =>
    request<Message>(`/api/v1/teams/${teamId}/messages/${messageId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteMessage: (teamId: string, messageId: string) =>
    request<void>(`/api/v1/teams/${teamId}/messages/${messageId}`, { method: 'DELETE' }),

  listApprovals: (teamId: string, status = 'all') =>
    request<{ approvals: Approval[] }>(`/api/v1/teams/${teamId}/approvals?status=${status}`).then(
      (r) => r.approvals || [],
    ),
  reviewApproval: (
    teamId: string,
    approvalId: string,
    payload: { decision: 'approved' | 'rejected' | 'changes_requested'; note?: string },
  ) =>
    request<Approval>(`/api/v1/teams/${teamId}/approvals/${approvalId}/review`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteApproval: (teamId: string, approvalId: string) =>
    request<void>(`/api/v1/teams/${teamId}/approvals/${approvalId}`, { method: 'DELETE' }),

  listFiles: (
    teamId: string,
    params: { q?: string; name?: string; uploader?: string; limit?: number } = {},
  ) => {
    const sp = new URLSearchParams();
    if (params.q) sp.set('q', params.q);
    if (params.name) sp.set('name', params.name);
    if (params.uploader) sp.set('uploader', params.uploader);
    if (params.limit) sp.set('limit', String(params.limit));
    const qs = sp.toString();
    return request<{ files: ArtifactFile[] }>(`/api/v1/teams/${teamId}/files${qs ? `?${qs}` : ''}`).then(
      (r) => r.files || [],
    );
  },
  uploadFile: (teamId: string, file: File, description?: string) => {
    const fd = new FormData();
    fd.append('file', file);
    if (description) fd.append('description', description);
    return request<ArtifactFile>(`/api/v1/teams/${teamId}/files`, { method: 'POST', body: fd });
  },
  uploadTextFile: (teamId: string, payload: { name: string; content: string; description?: string; content_type?: string }) =>
    request<ArtifactFile>(`/api/v1/teams/${teamId}/files`, { method: 'POST', body: JSON.stringify(payload) }),
  getFileContentText: async (teamId: string, fileId: string): Promise<string> => {
    const token = getStoredToken();
    const res = await fetch(`${getApiBase()}/api/v1/teams/${teamId}/files/${fileId}/content`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.text();
  },
  getFileDownloadUrl: (teamId: string, fileId: string) =>
    `${getApiBase()}/api/v1/teams/${teamId}/files/${fileId}/content?download=1&token=${encodeURIComponent(getStoredToken())}`,
  deleteFile: (teamId: string, fileId: string) =>
    request<void>(`/api/v1/teams/${teamId}/files/${fileId}`, { method: 'DELETE' }),

  listFeedbacks: (teamId: string, params: { message_id?: string; file_id?: string } = {}) => {
    const q = new URLSearchParams();
    if (params.message_id) q.set('message_id', params.message_id);
    if (params.file_id) q.set('file_id', params.file_id);
    return request<{ feedbacks: Feedback[] }>(`/api/v1/teams/${teamId}/feedbacks?${q.toString()}`).then(
      (r) => r.feedbacks || [],
    );
  },
  createFeedback: (
    teamId: string,
    payload: { message_id?: string; file_id?: string; kind: string; content: string },
  ) => request<Feedback>(`/api/v1/teams/${teamId}/feedbacks`, { method: 'POST', body: JSON.stringify(payload) }),
};

function getWebSocketBase(): string {
  const base = getApiBase();
  if (base) {
    return base.replace(/^http:/i, 'ws:').replace(/^https:/i, 'wss:');
  }
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}`;
}

export function createTeamWebSocket(teamId: string, onEvent: (ev: { type: string; team_id: string; payload: unknown }) => void) {
  const token = encodeURIComponent(getStoredToken());
  const url = `${getWebSocketBase()}/api/v1/ws?team_id=${encodeURIComponent(teamId)}&token=${token}`;
  const ws = new WebSocket(url);
  ws.onmessage = (evt) => {
    try {
      const parsed = JSON.parse(evt.data);
      onEvent(parsed);
    } catch {
      // ignore non-json frames
    }
  };
  return ws;
}

function createTerminalSocket(url: string, onEvent: (ev: TerminalServerEvent) => void) {
  const ws = new WebSocket(url);
  ws.onmessage = (evt) => {
    try {
      onEvent(JSON.parse(evt.data) as TerminalServerEvent);
    } catch {
      // ignore malformed frames
    }
  };
  return ws;
}

export function createAgentTerminalWebSocket(
  teamId: string,
  agentId: string,
  onEvent: (ev: TerminalServerEvent) => void,
) {
  const token = encodeURIComponent(getStoredToken());
  const url = `${getWebSocketBase()}/api/v1/teams/${encodeURIComponent(teamId)}/agents/${encodeURIComponent(agentId)}/terminal?token=${token}`;
  return createTerminalSocket(url, onEvent);
}

export function createTeamTerminalWebSocket(
  teamId: string,
  shellId: string,
  onEvent: (ev: TerminalServerEvent) => void,
) {
  const token = encodeURIComponent(getStoredToken());
  const shell = shellId ? `&shell=${encodeURIComponent(shellId)}` : '';
  const url = `${getWebSocketBase()}/api/v1/teams/${encodeURIComponent(teamId)}/terminal?token=${token}${shell}`;
  return createTerminalSocket(url, onEvent);
}
