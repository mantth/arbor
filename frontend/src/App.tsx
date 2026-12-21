import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from 'react';
import type { LucideIcon } from 'lucide-react';
import {
  Bot,
  Check,
  ChevronDown,
  FolderGit2,
  FolderKanban,
  Hash,
  Plus,
  RefreshCw,
  ShieldCheck,
  Users,
  KeyRound,
  Sun,
  Moon,
  Languages,
  Menu,
  MessageSquare,
  MoreHorizontal,
  Pencil,
  Trash2,
  Terminal,
  PanelLeftClose,
  PanelLeftOpen,
  PanelRightOpen,
  Settings,
  Globe,
  HardDrive,
  X,
} from 'lucide-react';
import {
  api,
  createTeamWebSocket,
  getActiveServerProfile,
  getStoredToken,
  initDesktopBridge,
  setStoredToken,
} from './api/client';
import type { ACPPermissionRequest, ACPSessionState, Agent, AgentRun, Approval, ArtifactFile, ChatGroup, DMSession, GroupSession, HealthInfo, Message, Project, RunLogChunk, Team, TeamRole } from './types';
import { usePreferences } from './contexts/AppPreferencesContext';
import { useConfirm } from './contexts/ConfirmContext';
import { CollaborationFeed } from './components/CollaborationFeed';
import { EntityAvatar } from './components/EntityAvatar';
import { ApprovalQueue } from './components/ApprovalQueue';
import { AgentRoster } from './components/AgentRoster';
import { FileVault } from './components/FileVault';
import { AgentRunsPanel } from './components/AgentRunsPanel';
import { ChatTargetSheet } from './components/ChatTargetSheet';
import { SettingsPanel } from './components/SettingsPanel';
import { ChatGroupModal } from './components/ChatGroupModal';
import { CreateDMSessionModal, type CreateDMSessionPayload } from './components/CreateDMSessionModal';
import { ProjectModal } from './components/ProjectModal';
import { ProjectsPanel } from './components/ProjectsPanel';
import { TeamModal } from './components/TeamModal';
import { PopupSelect } from './components/PopupSelect';
import { RightSidebar } from './sidebar/RightSidebar';
import { defaultSidebarPanelId } from './sidebar/registry';
import type { SidebarPanelParams } from './sidebar/types';
import { useMediaQuery } from './hooks/useMediaQuery';

type Tab = 'feed' | 'projects' | 'approvals' | 'agents' | 'runs' | 'files' | 'settings';

const RUN_PAGE_SIZE = 20;
const LEFT_SIDEBAR_DEFAULT_WIDTH = 272;
const LEFT_SIDEBAR_MIN_WIDTH = 220;
const LEFT_SIDEBAR_MAX_WIDTH = 480;
const LEFT_SIDEBAR_WIDTH_STORAGE_KEY = 'arbor.leftSidebarWidth';

function clampLeftSidebarWidth(width: number): number {
  const viewportMax = Math.max(LEFT_SIDEBAR_MIN_WIDTH, window.innerWidth - 480);
  return Math.round(
    Math.min(
      LEFT_SIDEBAR_MAX_WIDTH,
      viewportMax,
      Math.max(LEFT_SIDEBAR_MIN_WIDTH, width),
    ),
  );
}

function loadLeftSidebarWidth(): number {
  try {
    const saved = Number(localStorage.getItem(LEFT_SIDEBAR_WIDTH_STORAGE_KEY));
    return Number.isFinite(saved) && saved > 0
      ? clampLeftSidebarWidth(saved)
      : LEFT_SIDEBAR_DEFAULT_WIDTH;
  } catch {
    return LEFT_SIDEBAR_DEFAULT_WIDTH;
  }
}

function Collapsible({
  open,
  className = '',
  children,
}: {
  open: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      className={`grid transition-all duration-200 ease-out ${
        open ? 'grid-rows-[1fr] opacity-100' : 'pointer-events-none grid-rows-[0fr] opacity-0'
      } ${className}`}
      aria-hidden={!open}
      inert={!open}
    >
      <div className="min-h-0 overflow-hidden">{children}</div>
    </div>
  );
}

export default function App() {
  const {
    lang,
    toggleLang,
    theme,
    toggleTheme,
    messagePageSize,
    disabledSidebarPanels,
    setSidebarPanelEnabled,
    t,
  } = usePreferences();
  const confirmDialog = useConfirm();

  const [teams, setTeams] = useState<Team[]>([]);
  const [selectedTeamId, setSelectedTeamId] = useState<string>('');
  const [activeTab, setActiveTab] = useState<Tab>('feed');
  const [dmAgentId, setDmAgentId] = useState<string | null>(null);
  const [activeDmSessionId, setActiveDmSessionId] = useState<string | null>(null);
  const [dmSessions, setDmSessions] = useState<DMSession[]>([]);
  const [expandedDmAgents, setExpandedDmAgents] = useState<Record<string, boolean>>({});
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  const [activeGroupSessionId, setActiveGroupSessionId] = useState<string | null>(null);
  const [groupSessions, setGroupSessions] = useState<GroupSession[]>([]);
  const [expandedGroupSessions, setExpandedGroupSessions] = useState<Record<string, boolean>>({});
  const [chatGroups, setChatGroups] = useState<ChatGroup[]>([]);
  const [chatRoomMessageCount, setChatRoomMessageCount] = useState(0);
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState<ChatGroup | null>(null);
  const [createDmSessionAgentId, setCreateDmSessionAgentId] = useState<string | null>(null);
  const [feedExpanded, setFeedExpanded] = useState(true);
  const [expandedTeamId, setExpandedTeamId] = useState<string | null>(null);
  const [sidebarOpen, setSidebarOpen] = useState(() => {
    if (window.matchMedia?.('(max-width: 767px)').matches) return false;
    try {
      return localStorage.getItem('arbor.rightSidebarOpen') !== '0';
    } catch {
      return true;
    }
  });
  const [sidebarPanelId, setSidebarPanelId] = useState<string | null>(() => {
    try {
      return localStorage.getItem('arbor.rightSidebarPanel') || defaultSidebarPanelId;
    } catch {
      return defaultSidebarPanelId;
    }
  });
  const [sidebarParams, setSidebarParams] = useState<SidebarPanelParams | null>(null);
  const [navCollapsed, setNavCollapsed] = useState(() => {
    try {
      const saved = localStorage.getItem('arbor.navCollapsed');
      if (saved !== null) return saved === '1';
      return window.innerWidth < 1024;
    } catch {
      return false;
    }
  });
  const isMobile = useMediaQuery('(max-width: 767px)');
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [chatTargetSheetOpen, setChatTargetSheetOpen] = useState(false);
  const showCollapsedRail = navCollapsed && !isMobile;
  const [leftSidebarWidth, setLeftSidebarWidth] = useState(loadLeftSidebarWidth);
  const [leftSidebarResizing, setLeftSidebarResizing] = useState(false);
  const leftSidebarRef = useRef<HTMLElement | null>(null);
  const leftSidebarDragRef = useRef<{ startX: number; startWidth: number } | null>(null);
  const [quickTeamSwitcherOpen, setQuickTeamSwitcherOpen] = useState(false);
  const quickTeamSwitcherRef = useRef<HTMLDivElement | null>(null);
  const [quickChannelSwitcherOpen, setQuickChannelSwitcherOpen] = useState(false);
  const quickChannelSwitcherRef = useRef<HTMLDivElement | null>(null);
  const [connectionVersion, setConnectionVersion] = useState(0);

  const [agents, setAgents] = useState<Agent[]>([]);
  const [roles, setRoles] = useState<TeamRole[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [activeProjectKey, setActiveProjectKey] = useState('');
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const [hasMoreMessages, setHasMoreMessages] = useState(false);
  const [loadingOlderMessages, setLoadingOlderMessages] = useState(false);
  const [approvals, setApprovals] = useState<Approval[]>([]);
  const [files, setFiles] = useState<ArtifactFile[]>([]);
  const [runs, setRuns] = useState<AgentRun[]>([]);
  const [runsHasMore, setRunsHasMore] = useState(false);
  const [loadingMoreRuns, setLoadingMoreRuns] = useState(false);
  const [liveLogs, setLiveLogs] = useState<Record<string, RunLogChunk[]>>({});
  const [acpPermissions, setAcpPermissions] = useState<ACPPermissionRequest[]>([]);
  const [liveAcpStates, setLiveAcpStates] = useState<Record<string, ACPSessionState>>({});
  const [unreadDmAgents, setUnreadDmAgents] = useState<Record<string, boolean>>({});
  const [unreadDmSessions, setUnreadDmSessions] = useState<Record<string, boolean>>({});
  const [health, setHealth] = useState<HealthInfo | null>(null);

  const [wsConnected, setWsConnected] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  // Team / project modal state
  const [teamModalOpen, setTeamModalOpen] = useState(false);
  const [editingTeam, setEditingTeam] = useState<Team | null>(null);
  const [navActionMenu, setNavActionMenu] = useState<{
    type: 'team' | 'project';
    id: string;
  } | null>(null);

  // Token config modal
  const [showTokenModal, setShowTokenModal] = useState(false);
  const [tokenDraft, setTokenDraft] = useState(getStoredToken());

  const selectedTeam = teams.find((tm) => tm.id === selectedTeamId) || null;
  const dmAgent = dmAgentId ? agents.find((a) => a.id === dmAgentId) || null : null;
  const activeAgentDmSessions = dmAgentId
    ? dmSessions.filter((s) => s.agent_id === dmAgentId)
    : [];
  const activeDmSessionIndex = activeDmSessionId
    ? activeAgentDmSessions.findIndex((s) => s.id === activeDmSessionId)
    : -1;
  const activeDmSession =
    activeDmSessionIndex >= 0 ? activeAgentDmSessions[activeDmSessionIndex] : null;
  const activeDmSessionLabel = activeDmSession
    ? activeDmSession.title.trim() || t('dmSessionDefaultName', { n: activeDmSessionIndex + 1 })
    : '';
  const selectedGroup = activeGroupId
    ? chatGroups.find((g) => g.id === activeGroupId) || null
    : null;
  const activeGroupSessions = activeGroupId
    ? groupSessions.filter((s) => s.group_id === activeGroupId)
    : [];
  const activeGroupSessionIndex = activeGroupSessionId
    ? activeGroupSessions.findIndex((s) => s.id === activeGroupSessionId)
    : -1;
  const activeGroupSession =
    activeGroupSessionIndex >= 0 ? activeGroupSessions[activeGroupSessionIndex] : null;
  const activeGroupSessionLabel = activeGroupSession
    ? activeGroupSession.title.trim() ||
      t('dmSessionDefaultName', { n: activeGroupSessionIndex + 1 })
    : '';
  const runningCount = runs.filter((r) => r.status === 'running').length;
  const activeGroup = chatGroups.find((g) => g.id === activeGroupId) ?? null;
  const activeDmAgent = agents.find((a) => a.id === dmAgentId) ?? null;
  const activeProject = projects.find((p) => p.key === activeProjectKey) ?? projects[0] ?? null;
  const activeProjectAgents = activeProjectKey
    ? agents.filter((a) => a.project === activeProjectKey)
    : agents;
  const activeProjectAgentIds = new Set(activeProjectAgents.map((a) => a.id));
  const projectGroups = activeProjectKey
    ? chatGroups.filter((g) => g.member_agent_ids.some((id) => activeProjectAgentIds.has(id)))
    : chatGroups;
  const projectApprovals = activeProjectKey
    ? approvals.filter((a) => !a.message?.project || a.message.project === activeProjectKey)
    : approvals;
  const pendingApprovalCount = projectApprovals.filter((a) => a.status === 'pending').length;
  const mobileNavItems: { tab: Tab; icon: LucideIcon; label: string; badge: number }[] = [
    { tab: 'feed', icon: Hash, label: t('navChatroom'), badge: 0 },
    { tab: 'projects', icon: FolderKanban, label: t('navProjects'), badge: 0 },
    { tab: 'approvals', icon: ShieldCheck, label: t('navApprovals'), badge: pendingApprovalCount },
    { tab: 'agents', icon: Bot, label: t('navAgents'), badge: 0 },
    { tab: 'runs', icon: Terminal, label: t('navRuns'), badge: runningCount },
    { tab: 'files', icon: FolderGit2, label: t('navFiles'), badge: 0 },
  ];
  const fullHeightTab = activeTab === 'feed';
  const activeProfile = getActiveServerProfile();
  const activeChannelRef = useRef<{
    activeTab: string;
    dmAgentId: string | null;
    groupId: string | null;
    groupSessionId: string | null;
    dmSessionId: string | null;
  }>({
    activeTab: 'feed',
    dmAgentId: null,
    groupId: null,
    groupSessionId: null,
    dmSessionId: null,
  });
  activeChannelRef.current = {
    activeTab,
    dmAgentId,
    groupId: activeGroupId,
    groupSessionId: activeGroupSessionId,
    dmSessionId: activeDmSessionId,
  };

  const { dmActionRequiredAgentIds, dmActionRequiredSessionIds } = useMemo(() => {
    const agentIds = new Set<string>();
    const sessionIds = new Set<string>();
    for (const perm of acpPermissions) {
      if (perm.status !== 'pending' || !perm.agent_id) continue;
      agentIds.add(perm.agent_id);
      if (perm.dm_session_id) sessionIds.add(perm.dm_session_id);
    }
    for (const ap of approvals) {
      if (ap.status !== 'pending') continue;
      const msg = ap.message;
      const isDmApproval = Boolean(
        msg &&
          !msg.group_id &&
          (msg.target_type === 'human' ||
            (msg.sender_type === 'human' && msg.target_type === 'agent')),
      );
      if (!isDmApproval || !msg) continue;
      const agId = msg.sender_type === 'agent' ? msg.sender_id : ap.target_agent_id;
      if (agId) agentIds.add(agId);
      if (msg.dm_session_id) sessionIds.add(msg.dm_session_id);
    }
    return { dmActionRequiredAgentIds: agentIds, dmActionRequiredSessionIds: sessionIds };
  }, [acpPermissions, approvals]);

  const getDmAvatarBadge = (agentId: string): 'action' | 'unread' | undefined => {
    if (dmActionRequiredAgentIds.has(agentId)) return 'action';
    if (unreadDmAgents[agentId]) return 'unread';
    return undefined;
  };

  const getDmSessionBadge = (sessionId: string): 'action' | 'unread' | undefined => {
    if (dmActionRequiredSessionIds.has(sessionId)) return 'action';
    if (unreadDmSessions[sessionId]) return 'unread';
    return undefined;
  };

  const formatDmStatusLabel = (agent: Agent) => {
    const badge = getDmAvatarBadge(agent.id);
    if (badge === 'action') return lang === 'zh' ? '待处理操作' : 'action required';
    if (badge === 'unread') return lang === 'zh' ? '有未读消息' : 'unread';
    return agent.online
      ? lang === 'zh'
        ? '在线'
        : 'online'
      : lang === 'zh'
        ? '离线'
        : 'offline';
  };

  useEffect(() => {
    setUnreadDmAgents({});
    setUnreadDmSessions({});
  }, [selectedTeamId]);

  useEffect(() => {
    if (activeTab !== 'feed' || !dmAgentId) return;
    if (activeDmSessionId) {
      setUnreadDmSessions((prev) => {
        if (!prev[activeDmSessionId]) return prev;
        const next = { ...prev };
        delete next[activeDmSessionId];
        return next;
      });
    }
    const agentSessIds = dmSessions
      .filter((s) => s.agent_id === dmAgentId)
      .map((s) => s.id);
    const otherUnreadSess = agentSessIds.some(
      (id) => id !== activeDmSessionId && unreadDmSessions[id],
    );
    if (!otherUnreadSess) {
      setUnreadDmAgents((prev) => {
        if (!prev[dmAgentId]) return prev;
        const next = { ...prev };
        delete next[dmAgentId];
        return next;
      });
    }
  }, [activeTab, dmAgentId, activeDmSessionId, dmSessions, unreadDmSessions]);

  useEffect(() => {
    if (isMobile) return;
    try {
      localStorage.setItem('arbor.rightSidebarOpen', sidebarOpen ? '1' : '0');
    } catch {
      // storage may be unavailable
    }
  }, [sidebarOpen, isMobile]);

  useEffect(() => {
    if (!sidebarPanelId) return;
    try {
      localStorage.setItem('arbor.rightSidebarPanel', sidebarPanelId);
    } catch {
      // storage may be unavailable
    }
  }, [sidebarPanelId]);

  useEffect(() => {
    if (isMobile) return;
    try {
      localStorage.setItem('arbor.navCollapsed', navCollapsed ? '1' : '0');
    } catch {
      // storage may be unavailable
    }
  }, [navCollapsed, isMobile]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      try {
        localStorage.setItem(LEFT_SIDEBAR_WIDTH_STORAGE_KEY, String(leftSidebarWidth));
      } catch {
        // storage may be unavailable
      }
    }, 200);
    return () => window.clearTimeout(timer);
  }, [leftSidebarWidth]);

  useEffect(() => {
    const handleWindowResize = () => {
      setLeftSidebarWidth((width) => clampLeftSidebarWidth(width));
    };
    window.addEventListener('resize', handleWindowResize);
    return () => window.removeEventListener('resize', handleWindowResize);
  }, []);

  useEffect(() => {
    if (!leftSidebarResizing) return;
    const previousCursor = document.body.style.cursor;
    const previousSelect = document.body.style.userSelect;
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
    return () => {
      document.body.style.cursor = previousCursor;
      document.body.style.userSelect = previousSelect;
    };
  }, [leftSidebarResizing]);

  useEffect(() => {
    if (!navCollapsed) {
      setQuickTeamSwitcherOpen(false);
      setQuickChannelSwitcherOpen(false);
    }
  }, [navCollapsed]);

  useEffect(() => {
    setMobileNavOpen(false);
  }, [isMobile, selectedTeamId, activeTab, dmAgentId, activeGroupId, activeProjectKey]);

  useEffect(() => {
    setChatTargetSheetOpen(false);
  }, [isMobile, selectedTeamId]);

  useEffect(() => {
    if (isMobile) setSidebarOpen(false);
  }, [isMobile]);

  useEffect(() => {
    setQuickChannelSwitcherOpen(false);
  }, [selectedTeamId]);

  useEffect(() => {
    if (!quickChannelSwitcherOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!quickChannelSwitcherRef.current?.contains(event.target as Node)) {
        setQuickChannelSwitcherOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setQuickChannelSwitcherOpen(false);
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [quickChannelSwitcherOpen]);

  useEffect(() => {
    if (!quickTeamSwitcherOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!quickTeamSwitcherRef.current?.contains(event.target as Node)) {
        setQuickTeamSwitcherOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setQuickTeamSwitcherOpen(false);
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [quickTeamSwitcherOpen]);

  useEffect(() => {
    if (!navActionMenu) return;
    const handlePointerDown = (event: MouseEvent) => {
      const target = event.target;
      if (target instanceof Element && target.closest('[data-nav-menu]')) return;
      setNavActionMenu(null);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setNavActionMenu(null);
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [navActionMenu]);

  useEffect(() => {
    if (selectedTeamId) {
      setExpandedTeamId(selectedTeamId);
    }
  }, [selectedTeamId]);

  const selectTeam = (teamId: string) => {
    setNavActionMenu(null);
    if (selectedTeamId === teamId) {
      setExpandedTeamId(teamId);
      setFeedExpanded(true);
      return;
    }
    setSelectedTeamId(teamId);
    setDmAgentId(null);
    setActiveDmSessionId(null);
    setDmSessions([]);
    setExpandedDmAgents({});
    setActiveGroupId(null);
    setActiveGroupSessionId(null);
    setGroupSessions([]);
    setExpandedGroupSessions({});
    setActiveProjectKey('');
    setSidebarParams(null);
    setExpandedTeamId(teamId);
    setFeedExpanded(true);
  };

  const toggleTeamMenu = (teamId: string) => {
    if (expandedTeamId === teamId) {
      setExpandedTeamId(null);
      return;
    }
    if (selectedTeamId === teamId) {
      setExpandedTeamId(teamId);
      setFeedExpanded(true);
      return;
    }
    selectTeam(teamId);
  };

  const teamNavItemClass = (active: boolean) =>
    `flex w-full min-w-0 items-center justify-between gap-2 whitespace-nowrap rounded-lg px-2.5 py-2 text-left text-xs font-medium transition ${
      active
        ? 'bg-indigo-600 text-white dark:bg-indigo-500 dark:text-white'
        : 'text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800/70 dark:hover:text-slate-200'
    }`;

  const projectNavItemClass = (active: boolean) =>
    `flex w-full min-w-0 items-center justify-between gap-2 whitespace-nowrap rounded-lg px-2.5 py-2 text-left text-xs font-medium transition ${
      active
        ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
        : 'text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800/70 dark:hover:text-slate-200'
    }`;

  const quickChannelItemClass = (active: boolean) =>
    `flex w-full min-w-0 items-center gap-2 whitespace-nowrap rounded-lg px-2 py-1.5 text-left text-[11px] transition ${
      active
        ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
        : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
    }`;

  const selectProject = (
    project: Project,
    opts: { openFeed?: boolean; preserveChannel?: boolean } = {},
  ) => {
    setNavActionMenu(null);
    setActiveProjectKey(project.key);
    try {
      localStorage.setItem(`arbor.activeProject.${project.team_id}`, project.key);
    } catch {
      // storage may be unavailable
    }
    if (!opts.preserveChannel) {
      setDmAgentId(null);
      setActiveDmSessionId(null);
      setActiveGroupId(null);
      setActiveGroupSessionId(null);
    }
    if (opts.openFeed) {
      setActiveTab('feed');
    }
    setFeedExpanded(true);
  };

  const openProjectChat = (project: Project) => {
    selectProject(project, { openFeed: true });
  };

  const pickPreferredDmSessionId = (agentId: string, list: DMSession[]): string | null => {
    const agentList = list.filter((s) => s.agent_id === agentId);
    if (agentList.length === 0) return null;
    const latest = agentList.reduce(
      (best, cur) => (cur.updated_at > best.updated_at ? cur : best),
      agentList[0],
    );
    return latest.id;
  };

  const pickPreferredGroupSessionId = (groupId: string, list: GroupSession[]): string | null => {
    const gList = list.filter((s) => s.group_id === groupId);
    if (gList.length === 0) return null;
    const latest = gList.reduce(
      (best, cur) => (cur.updated_at > best.updated_at ? cur : best),
      gList[0],
    );
    return latest.id;
  };

  const openChatChannel = (agentId: string | null, sessionId?: string | null) => {
    setActiveTab('feed');
    setDmAgentId(agentId);
    setActiveGroupId(null);
    setActiveGroupSessionId(null);
    setFeedExpanded(true);
    if (agentId) {
      const agentList = dmSessions.filter((s) => s.agent_id === agentId);
      if (sessionId !== undefined) {
        setActiveDmSessionId(sessionId);
      } else {
        setActiveDmSessionId((prev) =>
          prev && agentList.some((s) => s.id === prev)
            ? prev
            : pickPreferredDmSessionId(agentId, dmSessions),
        );
      }
      if (agentList.length > 1) {
        setExpandedDmAgents((prev) => ({ ...prev, [agentId]: true }));
      }
      const agent = agents.find((a) => a.id === agentId);
      const project = agent?.project ? projects.find((p) => p.key === agent.project) : null;
      if (project) selectProject(project, { preserveChannel: true });
    } else {
      setActiveDmSessionId(null);
    }
  };

  const handleCreateDmSession = (agentId: string) => {
    if (!selectedTeamId) return;
    setCreateDmSessionAgentId(agentId);
  };

  const submitCreateDmSession = async (agentId: string, payload: CreateDMSessionPayload) => {
    if (!selectedTeamId) return;
    const created = await api.createDMSession(selectedTeamId, agentId, payload);
    const updated = await api.listDMSessions(selectedTeamId).catch(() => []);
    setDmSessions(updated);
    setExpandedDmAgents((prev) => ({ ...prev, [agentId]: true }));
    setActiveTab('feed');
    setDmAgentId(agentId);
    setActiveGroupId(null);
    setActiveGroupSessionId(null);
    setActiveDmSessionId(created.id);
    setFeedExpanded(true);
    setCreateDmSessionAgentId(null);
    const agent = agents.find((a) => a.id === agentId);
    const project = agent?.project ? projects.find((p) => p.key === agent.project) : null;
    if (project) selectProject(project, { preserveChannel: true });
    setError('');
  };

  const handleDeleteDmSession = async (session: DMSession, label: string) => {
    if (!selectedTeamId) return;
    const confirmed = await confirmDialog({
      title: t('dmSessionRemove'),
      description: t('dmSessionRemoveConfirm', { name: label }),
      confirmLabel: t('dmSessionRemoveBtn'),
      tone: 'danger',
    });
    if (!confirmed) return;
    try {
      await api.deleteDMSession(selectedTeamId, session.id);
      const remaining = dmSessions.filter((s) => s.id !== session.id);
      setDmSessions(remaining);
      if (activeDmSessionId === session.id) {
        setActiveDmSessionId(pickPreferredDmSessionId(session.agent_id, remaining));
      }
      setError('');
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const openGroupChannel = (groupId: string, sessionId?: string | null) => {
    setActiveTab('feed');
    setDmAgentId(null);
    setActiveDmSessionId(null);
    setActiveGroupId(groupId);
    const gList = groupSessions.filter((s) => s.group_id === groupId);
    if (sessionId !== undefined) {
      setActiveGroupSessionId(sessionId);
    } else {
      setActiveGroupSessionId((prev) =>
        prev && gList.some((s) => s.id === prev)
          ? prev
          : pickPreferredGroupSessionId(groupId, groupSessions),
      );
    }
    if (gList.length > 1) {
      setExpandedGroupSessions((prev) => ({ ...prev, [groupId]: true }));
    }
    setFeedExpanded(true);
  };

  const handleCreateGroupSession = async (groupId: string) => {
    if (!selectedTeamId) return;
    try {
      const created = await api.createGroupSession(selectedTeamId, groupId);
      const updated = await api.listGroupSessions(selectedTeamId).catch(() => []);
      setGroupSessions(updated);
      setExpandedGroupSessions((prev) => ({ ...prev, [groupId]: true }));
      setActiveTab('feed');
      setDmAgentId(null);
      setActiveDmSessionId(null);
      setActiveGroupId(groupId);
      setActiveGroupSessionId(created.id);
      setFeedExpanded(true);
      setError('');
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleDeleteGroupSession = async (session: GroupSession, label: string) => {
    if (!selectedTeamId) return;
    const confirmed = await confirmDialog({
      title: t('dmSessionRemove'),
      description: t('dmSessionRemoveConfirm', { name: label }),
      confirmLabel: t('dmSessionRemoveBtn'),
      tone: 'danger',
    });
    if (!confirmed) return;
    try {
      await api.deleteGroupSession(selectedTeamId, session.id);
      const remaining = groupSessions.filter((s) => s.id !== session.id);
      setGroupSessions(remaining);
      if (activeGroupSessionId === session.id) {
        setActiveGroupSessionId(pickPreferredGroupSessionId(session.group_id, remaining));
      }
      setError('');
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const openSidebarPanel = (panelId: string, params?: SidebarPanelParams) => {
    if (disabledSidebarPanels.includes(panelId)) {
      setSidebarPanelEnabled(panelId, true);
    }
    setSidebarPanelId(panelId);
    setSidebarParams(params ?? null);
    setSidebarOpen(true);
  };

  useEffect(() => {
    if (dmAgentId && agents.length > 0 && !agents.some((a) => a.id === dmAgentId)) {
      setDmAgentId(null);
      setActiveDmSessionId(null);
    }
  }, [agents, dmAgentId]);

  useEffect(() => {
    if (!dmAgentId) {
      if (activeDmSessionId !== null) setActiveDmSessionId(null);
      return;
    }
    const agentList = dmSessions.filter((s) => s.agent_id === dmAgentId);
    if (agentList.length === 0) {
      if (activeDmSessionId !== null) setActiveDmSessionId(null);
      return;
    }
    if (!activeDmSessionId || !agentList.some((s) => s.id === activeDmSessionId)) {
      setActiveDmSessionId(pickPreferredDmSessionId(dmAgentId, dmSessions));
    }
  }, [dmAgentId, dmSessions, activeDmSessionId]);

  useEffect(() => {
    if (activeGroupId && !chatGroups.some((g) => g.id === activeGroupId)) {
      setActiveGroupId(null);
      setActiveGroupSessionId(null);
    }
  }, [chatGroups, activeGroupId]);

  useEffect(() => {
    if (!activeGroupId) {
      if (activeGroupSessionId !== null) setActiveGroupSessionId(null);
      return;
    }
    const gList = groupSessions.filter((s) => s.group_id === activeGroupId);
    if (gList.length === 0) {
      if (activeGroupSessionId !== null) setActiveGroupSessionId(null);
      return;
    }
    if (!activeGroupSessionId || !gList.some((s) => s.id === activeGroupSessionId)) {
      setActiveGroupSessionId(pickPreferredGroupSessionId(activeGroupId, groupSessions));
    }
  }, [activeGroupId, groupSessions, activeGroupSessionId]);

  useEffect(() => {
    if (activeGroupId || dmAgentId) return;
    setChatRoomMessageCount(
      messages.filter(
        (m) =>
          (!activeProjectKey || m.project === activeProjectKey) &&
          (m.sender_type === 'system' ||
            !(m.target_type === 'human' || (m.sender_type === 'human' && m.target_type === 'agent'))),
      ).length,
    );
  }, [messages, activeGroupId, dmAgentId, activeProjectKey]);

  const loadTeams = useCallback(async () => {
    try {
      const [ts, h] = await Promise.all([api.listTeams(), api.health().catch(() => null)]);
      setTeams(ts);
      setHealth(h);
      setSelectedTeamId((prev) => {
        if (prev && ts.some((tm) => tm.id === prev)) return prev;
        return ts[0]?.id || '';
      });
      setError('');
    } catch (err) {
      setError((err as Error).message);
    }
  }, []);

  const loadTeamData = useCallback(async (teamId: string) => {
    if (!teamId) return;
    setLoading(true);
    try {
      const [ag, rl, groups, gss, dms, ps, ap, fl, rn, perms] = await Promise.all([
        api.listAgents(teamId),
        api.listRoles(teamId).catch(() => []),
        api.listChatGroups(teamId).catch(() => []),
        api.listGroupSessions(teamId).catch(() => []),
        api.listDMSessions(teamId).catch(() => []),
        api.listProjects(teamId).catch(() => []),
        api.listApprovals(teamId, 'all'),
        api.listFiles(teamId),
        api.listAgentRuns(teamId, { limit: RUN_PAGE_SIZE }).catch(() => []),
        api.listACPPermissions(teamId).catch(() => []),
      ]);
      setAgents(ag);
      setRoles(rl);
      setChatGroups(groups);
      setGroupSessions(gss);
      setDmSessions(dms);
      setProjects(ps);
      setActiveProjectKey((prev) => {
        if (prev && ps.some((p) => p.key === prev)) return prev;
        try {
          const saved = localStorage.getItem(`arbor.activeProject.${teamId}`);
          if (saved && ps.some((p) => p.key === saved)) return saved;
        } catch {
          // storage may be unavailable
        }
        return ps[0]?.key || '';
      });
      setApprovals(ap);
      setFiles(fl);
      setRuns(rn);
      setAcpPermissions(perms);
      setRunsHasMore(rn.length >= RUN_PAGE_SIZE);
      setError('');
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  const loadChannelMessages = useCallback(
    async (
      teamId: string,
      groupId: string | null,
      groupSessionId: string | null = null,
      dmSessionId: string | null = null,
      reset = false,
    ) => {
      if (!teamId) return;
      try {
        const ms = await api.listMessages(teamId, {
          limit: messagePageSize,
          group_id: groupId || undefined,
          group_session_id: groupId && groupSessionId ? groupSessionId : undefined,
          dm_session_id: !groupId && dmSessionId ? dmSessionId : undefined,
          project: activeProjectKey || undefined,
        });
        setMessages((prev) => {
          if (reset || prev.length === 0 || ms.length === 0) {
            return ms;
          }
          const oldestLatestSeq = Math.min(...ms.map((m) => m.seq));
          const keptOlder = prev.filter((m) => m.team_id === teamId && m.seq < oldestLatestSeq);
          const byId = new Map<string, Message>();
          for (const m of keptOlder) byId.set(m.id, m);
          for (const m of ms) byId.set(m.id, m);
          return Array.from(byId.values()).sort((a, b) => b.seq - a.seq);
        });
        if (reset || ms.length === 0) setHasMoreMessages(ms.length >= messagePageSize);
      } catch (err) {
        setError((err as Error).message);
      }
    },
    [messagePageSize, activeProjectKey],
  );
  const loadChannelMessagesRef = useRef(loadChannelMessages);
  loadChannelMessagesRef.current = loadChannelMessages;

  const loadOlderMessages = useCallback(async () => {
    if (!selectedTeamId || loadingOlderMessages || !hasMoreMessages) return;
    const oldestSeq = messages.length > 0 ? Math.min(...messages.map((m) => m.seq)) : 0;
    if (oldestSeq <= 1) {
      setHasMoreMessages(false);
      return;
    }
    setLoadingOlderMessages(true);
    try {
      const older = await api.listMessages(selectedTeamId, {
        before_seq: oldestSeq,
        limit: messagePageSize,
        group_id: activeGroupId || undefined,
        group_session_id:
          activeGroupId && activeGroupSessionId ? activeGroupSessionId : undefined,
        dm_session_id: !activeGroupId && activeDmSessionId ? activeDmSessionId : undefined,
        project: activeProjectKey || undefined,
      });
      setHasMoreMessages(older.length >= messagePageSize);
      if (older.length > 0) {
        setMessages((prev) => {
          const byId = new Map<string, Message>();
          for (const m of prev) byId.set(m.id, m);
          for (const m of older) byId.set(m.id, m);
          return Array.from(byId.values()).sort((a, b) => b.seq - a.seq);
        });
      }
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setLoadingOlderMessages(false);
    }
  }, [
    selectedTeamId,
    loadingOlderMessages,
    hasMoreMessages,
    messages,
    messagePageSize,
    activeGroupId,
    activeGroupSessionId,
    activeDmSessionId,
    activeProjectKey,
  ]);

  const loadMoreRuns = useCallback(async () => {
    if (!selectedTeamId || loadingMoreRuns || !runsHasMore) return;
    setLoadingMoreRuns(true);
    try {
      const more = await api.listAgentRuns(selectedTeamId, {
        limit: RUN_PAGE_SIZE,
        offset: runs.length,
      });
      setRuns((prev) => {
        const seen = new Set(prev.map((r) => r.id));
        return [...prev, ...more.filter((r) => !seen.has(r.id))];
      });
      setRunsHasMore(more.length >= RUN_PAGE_SIZE);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setLoadingMoreRuns(false);
    }
  }, [selectedTeamId, loadingMoreRuns, runsHasMore, runs.length]);

  const handleConnectionChanged = useCallback(() => {
    setTeams([]);
    setSelectedTeamId('');
    setAgents([]);
    setRoles([]);
    setChatGroups([]);
    setGroupSessions([]);
    setActiveGroupSessionId(null);
    setExpandedGroupSessions({});
    setDmSessions([]);
    setActiveDmSessionId(null);
    setExpandedDmAgents({});
    setProjects([]);
    setActiveProjectKey('');
    setProjectModalOpen(false);
    setEditingProject(null);
    setActiveGroupId(null);
    setChatRoomMessageCount(0);
    setGroupModalOpen(false);
    setEditingGroup(null);
    setMessages([]);
    setApprovals([]);
    setFiles([]);
    setRuns([]);
    setRunsHasMore(false);
    setLoadingMoreRuns(false);
    setLiveLogs({});
    setHealth(null);
    setError('');
    setConnectionVersion((v) => v + 1);
  }, []);

  useEffect(() => {
    initDesktopBridge().finally(() => {
      loadTeams();
    });
  }, [loadTeams, connectionVersion]);

  useEffect(() => {
    if (!selectedTeamId) return;
    loadTeamData(selectedTeamId);

    let ws: WebSocket | null = null;
    let reconnectTimer: number | undefined;
    let closed = false;

    const connect = () => {
      if (closed) return;
      ws = createTeamWebSocket(selectedTeamId, (ev) => {
        if (ev.type === 'agent.run.log' && ev.payload) {
          const chunk = ev.payload as RunLogChunk;
          if (chunk.run_id) {
            setLiveLogs((prev) => {
              const list = prev[chunk.run_id] || [];
              if (typeof chunk.seq === 'number' && chunk.seq > 0) {
                for (let i = list.length - 1; i >= 0; i -= 1) {
                  if (list[i].seq === chunk.seq) {
                    const updated = [...list];
                    updated[i] = chunk;
                    return { ...prev, [chunk.run_id]: updated };
                  }
                }
              }
              const next = list.length >= 2000 ? [...list.slice(-1999), chunk] : [...list, chunk];
              return { ...prev, [chunk.run_id]: next };
            });
          }
          return;
        }
        if (ev.type === 'agent.permission.requested' && ev.payload) {
          const perm = ev.payload as ACPPermissionRequest;
          if (perm.id) {
            setAcpPermissions((prev) => {
              const filtered = prev.filter((p) => p.id !== perm.id);
              return [...filtered, perm];
            });
          }
          return;
        }
        if (ev.type === 'agent.permission.resolved' && ev.payload) {
          const perm = ev.payload as ACPPermissionRequest;
          if (perm.id) {
            setAcpPermissions((prev) => prev.filter((p) => p.id !== perm.id));
          }
          return;
        }
        if (ev.type === 'agent.acp.state' && ev.payload) {
          const data = ev.payload as {
            agent_id?: string;
            dm_session_id?: string;
            state?: ACPSessionState;
          };
          if (data.agent_id && data.state) {
            const key = `${data.agent_id}:${data.dm_session_id || ''}`;
            setLiveAcpStates((prev) => ({ ...prev, [key]: data.state! }));
          }
          return;
        }
        if (ev.type === 'message.created' && ev.payload) {
          const msg = ev.payload as Message;
          if (!msg.group_id && msg.sender_type === 'agent' && msg.target_type === 'human' && msg.sender_id) {
            const cur = activeChannelRef.current;
            const viewingSameDm =
              cur.activeTab === 'feed' &&
              cur.dmAgentId === msg.sender_id &&
              (!msg.dm_session_id || cur.dmSessionId === msg.dm_session_id);
            if (!viewingSameDm) {
              setUnreadDmAgents((prev) => ({ ...prev, [msg.sender_id]: true }));
              if (msg.dm_session_id) {
                setUnreadDmSessions((prev) => ({ ...prev, [msg.dm_session_id!]: true }));
              }
            }
          }
        }
        if (ev.type === 'agent.run.finished' && ev.payload) {
          const run = ev.payload as AgentRun;
          if (run.channel_type === 'dm' && run.agent_id) {
            const cur = activeChannelRef.current;
            const viewingSameDm =
              cur.activeTab === 'feed' &&
              cur.dmAgentId === run.agent_id &&
              (!run.dm_session_id || cur.dmSessionId === run.dm_session_id);
            if (!viewingSameDm) {
              setUnreadDmAgents((prev) => ({ ...prev, [run.agent_id]: true }));
              if (run.dm_session_id) {
                setUnreadDmSessions((prev) => ({ ...prev, [run.dm_session_id!]: true }));
              }
            }
          }
        }
        loadTeamData(selectedTeamId);
        void loadChannelMessagesRef.current(
          selectedTeamId,
          activeChannelRef.current.groupId,
          activeChannelRef.current.groupSessionId,
          activeChannelRef.current.dmSessionId,
        );
        loadTeams();
      });
      ws.onopen = () => setWsConnected(true);
      ws.onclose = () => {
        setWsConnected(false);
        if (!closed) {
          reconnectTimer = window.setTimeout(connect, 3000);
        }
      };
      ws.onerror = () => {
        setWsConnected(false);
      };
    };

    connect();
    return () => {
      closed = true;
      if (reconnectTimer) window.clearTimeout(reconnectTimer);
      if (ws) ws.close();
    };
  }, [selectedTeamId, loadTeamData, loadTeams, connectionVersion]);

  useEffect(() => {
    if (!selectedTeamId) return;
    setMessages([]);
    setHasMoreMessages(false);
    setLoadingOlderMessages(false);
    void loadChannelMessages(
      selectedTeamId,
      activeGroupId,
      activeGroupSessionId,
      activeDmSessionId,
      true,
    );
  }, [selectedTeamId, activeGroupId, activeGroupSessionId, activeDmSessionId, loadChannelMessages]);

  const handleTeamSaved = (team: Team) => {
    const wasEditing = Boolean(editingTeam);
    setTeams((prev) => {
      const exists = prev.some((tm) => tm.id === team.id);
      if (!exists) return [...prev, team];
      return prev.map((tm) =>
        tm.id === team.id
          ? { ...team, agent_count: tm.agent_count, pending_approvals: tm.pending_approvals }
          : tm,
      );
    });
    setTeamModalOpen(false);
    setEditingTeam(null);
    if (!wasEditing) {
      selectTeam(team.id);
    }
    void loadTeams();
  };

  const handleTeamDeleted = async (team: Team) => {
    const confirmed = await confirmDialog({
      title: t('teamDelete'),
      description: t('teamDeleteConfirm', { name: team.name }),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    try {
      await api.deleteTeam(team.id);
      setTeams((prev) => prev.filter((tm) => tm.id !== team.id));
      setTeamModalOpen(false);
      setEditingTeam(null);
      if (expandedTeamId === team.id) {
        setExpandedTeamId(null);
      }
      if (selectedTeamId === team.id) {
        setSelectedTeamId('');
        setDmAgentId(null);
        setActiveDmSessionId(null);
        setDmSessions([]);
        setActiveGroupId(null);
        setActiveGroupSessionId(null);
        setGroupSessions([]);
        setActiveProjectKey('');
        setSidebarParams(null);
      }
      await loadTeams();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleSaveToken = (e: React.FormEvent) => {
    e.preventDefault();
    setStoredToken(tokenDraft.trim());
    setShowTokenModal(false);
    loadTeams();
  };

  const refreshAll = useCallback(() => {
    loadTeams();
    if (selectedTeamId) {
      loadTeamData(selectedTeamId);
      void loadChannelMessages(
        selectedTeamId,
        activeGroupId,
        activeGroupSessionId,
        activeDmSessionId,
      );
    }
  }, [
    loadTeams,
    loadTeamData,
    loadChannelMessages,
    selectedTeamId,
    activeGroupId,
    activeGroupSessionId,
    activeDmSessionId,
  ]);

  const handleGroupSaved = (group: ChatGroup) => {
    const existed = chatGroups.some((g) => g.id === group.id);
    setChatGroups((prev) => {
      const exists = prev.some((g) => g.id === group.id);
      return exists ? prev.map((g) => (g.id === group.id ? group : g)) : [...prev, group];
    });
    setGroupModalOpen(false);
    setEditingGroup(null);
    if (!existed) {
      openGroupChannel(group.id);
    }
  };

  const handleGroupDeleted = (group: ChatGroup) => {
    setChatGroups((prev) => prev.filter((g) => g.id !== group.id));
    if (activeGroupId === group.id) {
      setActiveGroupId(null);
    }
    setGroupModalOpen(false);
    setEditingGroup(null);
  };

  const handleProjectSaved = (project: Project) => {
    const wasEditing = Boolean(editingProject);
    setProjects((prev) => {
      const exists = prev.some((p) => p.id === project.id);
      if (!exists) return [...prev, project];
      return prev.map((p) =>
        p.id === project.id
          ? { ...project, agent_count: p.agent_count, message_count: p.message_count }
          : p,
      );
    });
    setProjectModalOpen(false);
    setEditingProject(null);
    selectProject(project, { openFeed: !wasEditing });
  };

  const handleProjectDeleted = async (project: Project) => {
    try {
      await api.deleteProject(project.team_id, project.id);
      setProjects((prev) => prev.filter((p) => p.id !== project.id));
      if (activeProjectKey === project.key) {
        const remaining = projects.filter((p) => p.id !== project.id);
        if (remaining[0]) selectProject(remaining[0]);
      }
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const beginLeftSidebarResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || isMobile || showCollapsedRail) return;
    const element = leftSidebarRef.current;
    if (!element) return;
    event.preventDefault();
    leftSidebarDragRef.current = {
      startX: event.clientX,
      startWidth: element.getBoundingClientRect().width,
    };
    setLeftSidebarResizing(true);
    event.currentTarget.setPointerCapture(event.pointerId);
  };

  const moveLeftSidebarResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = leftSidebarDragRef.current;
    if (!drag) return;
    setLeftSidebarWidth(
      clampLeftSidebarWidth(drag.startWidth + event.clientX - drag.startX),
    );
  };

  const endLeftSidebarResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!leftSidebarDragRef.current) return;
    leftSidebarDragRef.current = null;
    setLeftSidebarResizing(false);
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
  };

  const confirmDeleteProject = async (project: Project) => {
    const confirmed = await confirmDialog({
      title: t('projectDelete'),
      description: t('projectDeleteConfirm', { name: project.name }),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    await handleProjectDeleted(project);
  };

  const openTeamEditor = (team: Team) => {
    setNavActionMenu(null);
    setEditingTeam(team);
    setTeamModalOpen(true);
  };

  const openTeamCreator = () => {
    setNavActionMenu(null);
    setEditingTeam(null);
    setTeamModalOpen(true);
  };

  const openProjectEditor = (project: Project) => {
    setNavActionMenu(null);
    setEditingProject(project);
    setProjectModalOpen(true);
  };

  return (
    <div className="flex h-screen overflow-hidden bg-slate-100 text-slate-900 transition-colors supports-[height:100dvh]:h-[100dvh] dark:bg-slate-950 dark:text-slate-100">
      {isMobile && mobileNavOpen && (
        <button
          type="button"
          aria-label={t('mobileCloseMenu')}
          onClick={() => setMobileNavOpen(false)}
          className="fixed inset-0 z-40 bg-slate-950/50 backdrop-blur-xs"
        />
      )}
      {/* Left Sidebar */}
      <aside
        ref={leftSidebarRef}
        aria-hidden={isMobile ? !mobileNavOpen : undefined}
        inert={isMobile && !mobileNavOpen}
        style={
          !isMobile && !showCollapsedRail
            ? { width: `${leftSidebarWidth}px` }
            : undefined
        }
        className={`flex h-full shrink-0 flex-col bg-slate-50 dark:bg-slate-900 ${
          isMobile
            ? `fixed inset-y-0 left-0 z-50 w-[82vw] max-w-[300px] transform pb-[env(safe-area-inset-bottom)] shadow-2xl transition-transform duration-200 ${
                mobileNavOpen ? 'translate-x-0' : '-translate-x-full'
              }`
            : showCollapsedRail
              ? 'relative z-30 w-14 overflow-visible'
              : 'relative overflow-hidden'
        }`}
      >
        {showCollapsedRail ? (
          <div className="flex h-full w-full flex-col items-center gap-1 py-3">
            <button
              type="button"
              onClick={() => setNavCollapsed(false)}
              title={t('sidebarExpand')}
              className="relative mb-2 flex h-10 w-10 items-center justify-center rounded-xl transition hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <img src="/icon.svg" alt="Arbor" className="h-8 w-8 rounded-xl" />
              <span className="absolute -bottom-0.5 -right-0.5 flex h-4 w-4 items-center justify-center rounded-full bg-white text-slate-500 shadow-sm dark:bg-slate-800 dark:text-slate-300">
                <PanelLeftOpen className="h-2.5 w-2.5" />
              </span>
            </button>
            <div className="mb-1 h-px w-6 bg-slate-200 dark:bg-slate-800" />
            <div ref={quickChannelSwitcherRef} className="relative">
              <button
                type="button"
                onClick={() => setQuickChannelSwitcherOpen((open) => !open)}
                title={`${activeProject?.name || t('navProjects')} · ${t('quickSwitchChannelTip')}`}
                aria-expanded={quickChannelSwitcherOpen}
                aria-haspopup="menu"
                className={`relative flex h-10 w-10 items-center justify-center rounded-xl transition ${
                  activeTab === 'feed' || activeTab === 'projects' || quickChannelSwitcherOpen
                    ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                    : 'text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
                }`}
              >
                <FolderKanban className="h-4 w-4" />
                <ChevronDown
                  className={`absolute bottom-0.5 right-0.5 h-2.5 w-2.5 transition-transform ${
                    quickChannelSwitcherOpen ? 'rotate-180' : ''
                  }`}
                />
              </button>

              {quickChannelSwitcherOpen && (
                <div
                  role="menu"
                  className="absolute left-full top-0 z-50 ml-2 w-64 overflow-hidden rounded-2xl bg-white p-1.5 shadow-[0_18px_50px_-20px_rgba(0,0,0,0.3)] dark:bg-slate-900"
                >
                  <div className="flex items-center justify-between gap-2 px-2 py-1">
                    <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                      {t('navProjects')}
                    </span>
                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setActiveTab('projects');
                        setQuickChannelSwitcherOpen(false);
                      }}
                      className="rounded-md px-1.5 py-0.5 text-[10px] font-medium text-indigo-600 hover:bg-indigo-50 dark:text-indigo-400 dark:hover:bg-indigo-950/60"
                    >
                      {t('manageProjects')}
                    </button>
                  </div>
                  <div className="max-h-[min(70vh,28rem)] overflow-y-auto pr-0.5">
                    {projects.map((project) => {
                      const projectActive = project.key === activeProject?.key;
                      return (
                        <button
                          key={project.id}
                          type="button"
                          role="menuitem"
                          onClick={() => {
                            openProjectChat(project);
                            setQuickChannelSwitcherOpen(false);
                          }}
                          className={quickChannelItemClass(projectActive)}
                        >
                          <FolderKanban className="h-3.5 w-3.5 shrink-0" />
                          <span className="min-w-0 flex-1 truncate">{project.name}</span>
                          <span className="font-mono text-[10px] opacity-60">
                            {project.agent_count ?? 0}
                          </span>
                          {projectActive && <Check className="h-3 w-3 shrink-0" />}
                        </button>
                      );
                    })}
                    {projects.length === 0 && (
                      <div className="px-2 py-2 text-[11px] text-slate-400 dark:text-slate-500">
                        {t('noProjectsYet')}
                      </div>
                    )}

                    {activeProject && (
                      <div className="mt-1 border-t border-slate-100 pt-1 dark:border-slate-800">
                        <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                          {activeProject.name}
                        </div>
                        <button
                          type="button"
                          role="menuitem"
                          onClick={() => {
                            openChatChannel(null);
                            setQuickChannelSwitcherOpen(false);
                          }}
                          className={quickChannelItemClass(
                            activeTab === 'feed' && !activeGroupId && !dmAgentId,
                          )}
                        >
                          <Hash className="h-3.5 w-3.5 shrink-0" />
                          <span className="min-w-0 flex-1 truncate">{t('navChatroom')}</span>
                          <span className="font-mono text-[10px] opacity-60">
                            {chatRoomMessageCount}
                          </span>
                          {activeTab === 'feed' && !activeGroupId && !dmAgentId && (
                            <Check className="h-3 w-3 shrink-0" />
                          )}
                        </button>

                        {projectGroups.length > 0 && (
                          <>
                            <div className="px-2 pb-0.5 pt-1.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                              {t('navGroups')}
                            </div>
                            {projectGroups.map((group) => {
                              const gSessions = groupSessions.filter(
                                (s) => s.group_id === group.id,
                              );
                              const hasMultiple = gSessions.length > 1;
                              const groupActive = activeTab === 'feed' && activeGroupId === group.id;
                              return (
                                <div key={group.id}>
                                  <button
                                    type="button"
                                    role="menuitem"
                                    onClick={() => {
                                      openGroupChannel(group.id);
                                      setQuickChannelSwitcherOpen(false);
                                    }}
                                    className={quickChannelItemClass(groupActive && !hasMultiple)}
                                  >
                                    <Users className="h-3.5 w-3.5 shrink-0" />
                                    <span className="min-w-0 flex-1 truncate">{group.name}</span>
                                    <span className="font-mono text-[10px] opacity-60">
                                      {group.member_agent_ids.length}
                                    </span>
                                    {groupActive && !hasMultiple && (
                                      <Check className="h-3 w-3 shrink-0" />
                                    )}
                                  </button>
                                  {hasMultiple && (
                                    <div className="ml-3 mt-0.5 space-y-0.5 border-l border-slate-200 pl-1.5 dark:border-slate-800">
                                      {gSessions.map((sess, idx) => {
                                        const label =
                                          sess.title.trim() ||
                                          t('dmSessionDefaultName', { n: idx + 1 });
                                        const sessActive =
                                          groupActive && activeGroupSessionId === sess.id;
                                        return (
                                          <button
                                            key={sess.id}
                                            type="button"
                                            role="menuitem"
                                            onClick={() => {
                                              openGroupChannel(group.id, sess.id);
                                              setQuickChannelSwitcherOpen(false);
                                            }}
                                            className={quickChannelItemClass(sessActive)}
                                          >
                                            <MessageSquare className="h-3 w-3 shrink-0 opacity-70" />
                                            <span className="min-w-0 flex-1 truncate">{label}</span>
                                            {sessActive && <Check className="h-3 w-3 shrink-0" />}
                                          </button>
                                        );
                                      })}
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                          </>
                        )}

                        {activeProjectAgents.length > 0 && (
                          <>
                            <div className="px-2 pb-0.5 pt-1.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                              {t('navDirectMessages')}
                            </div>
                            {activeProjectAgents.map((agent) => {
                              const agentSessions = dmSessions.filter(
                                (s) => s.agent_id === agent.id,
                              );
                              const hasMultiple = agentSessions.length > 1;
                              const dmActive = activeTab === 'feed' && dmAgentId === agent.id;
                              return (
                                <div key={agent.id}>
                                  <button
                                    type="button"
                                    role="menuitem"
                                    onClick={() => {
                                      openChatChannel(agent.id);
                                      setQuickChannelSwitcherOpen(false);
                                    }}
                                    className={quickChannelItemClass(dmActive && !hasMultiple)}
                                  >
                                    <EntityAvatar
                                      id={agent.id}
                                      name={agent.name}
                                      role={agent.role}
                                      online={agent.online}
                                      badge={getDmAvatarBadge(agent.id)}
                                      size="xs"
                                    />
                                    <span className="min-w-0 flex-1 truncate">{agent.name}</span>
                                    {dmActive && !hasMultiple && (
                                      <Check className="h-3 w-3 shrink-0" />
                                    )}
                                  </button>
                                  {hasMultiple && (
                                    <div className="ml-3 mt-0.5 space-y-0.5 border-l border-slate-200 pl-1.5 dark:border-slate-800">
                                      {agentSessions.map((sess, idx) => {
                                        const label =
                                          sess.title.trim() ||
                                          t('dmSessionDefaultName', { n: idx + 1 });
                                        const sessActive =
                                          dmActive && activeDmSessionId === sess.id;
                                        const sessBadge = getDmSessionBadge(sess.id);
                                        return (
                                          <button
                                            key={sess.id}
                                            type="button"
                                            role="menuitem"
                                            onClick={() => {
                                              openChatChannel(agent.id, sess.id);
                                              setQuickChannelSwitcherOpen(false);
                                            }}
                                            className={quickChannelItemClass(sessActive)}
                                          >
                                            <MessageSquare className="h-3 w-3 shrink-0 opacity-70" />
                                            <span className="min-w-0 flex-1 truncate">{label}</span>
                                            {sessBadge && (
                                              <span
                                                className={`h-2 w-2 shrink-0 rounded-full ${
                                                  sessBadge === 'action'
                                                    ? 'bg-amber-500'
                                                    : 'bg-rose-500'
                                                }`}
                                              />
                                            )}
                                            {sessActive && <Check className="h-3 w-3 shrink-0" />}
                                          </button>
                                        );
                                      })}
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                          </>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>

            {[
              {
                tab: 'approvals' as Tab,
                icon: ShieldCheck,
                label: t('navApprovals'),
                badge: pendingApprovalCount,
              },
              { tab: 'agents' as Tab, icon: Bot, label: t('navAgents'), badge: 0 },
              {
                tab: 'runs' as Tab,
                icon: Terminal,
                label: lang === 'zh' ? '运行记录' : 'Run History',
                badge: runningCount,
              },
              { tab: 'files' as Tab, icon: FolderGit2, label: t('navFiles'), badge: 0 },
            ].map((item) => (
              <button
                key={item.tab}
                type="button"
                onClick={() => setActiveTab(item.tab)}
                title={item.label}
                className={`relative flex h-10 w-10 items-center justify-center rounded-xl transition ${
                  activeTab === item.tab
                    ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                    : 'text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
                }`}
              >
                <item.icon className="h-4 w-4" />
                {item.badge > 0 && (
                  <span
                    className={`absolute right-1 top-1 min-w-[14px] rounded-full px-1 text-center text-[9px] font-bold leading-[14px] text-white ${
                      item.tab === 'approvals' ? 'bg-amber-500' : 'bg-indigo-500'
                    }`}
                  >
                    {item.badge > 99 ? '99+' : item.badge}
                  </span>
                )}
              </button>
            ))}
            <div className="flex-1" />
            <button
              type="button"
              onClick={() => setActiveTab('settings')}
              title={lang === 'zh' ? '系统设置' : 'Settings'}
              className={`relative flex h-10 w-10 items-center justify-center rounded-xl transition ${
                activeTab === 'settings'
                  ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                  : 'text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
              }`}
            >
              <Settings className="h-4 w-4" />
              {!activeProfile.isLocal && (
                <span className="absolute right-1.5 top-1.5 h-1.5 w-1.5 rounded-full bg-indigo-400" />
              )}
            </button>
            <span
              title={wsConnected ? t('wsConnectedTip') : t('wsReconnectingTip')}
              className={`mt-2 h-2 w-2 rounded-full ${
                wsConnected ? 'bg-emerald-500' : 'bg-slate-400'
              }`}
            />
          </div>
        ) : (
          <>
            {/* Brand */}
            <div className="flex items-center justify-between px-5 py-5">
              <div className="flex items-center gap-2.5">
                <img src="/icon.svg" alt="Arbor" className="h-9 w-9 rounded-xl" />
                <div className="text-sm font-bold tracking-tight text-slate-900 dark:text-slate-50">
                  Arbor Hub
                </div>
              </div>
              <div className="flex items-center gap-1.5">
                <span
                  title={wsConnected ? t('wsConnectedTip') : t('wsReconnectingTip')}
                  className="inline-flex items-center gap-1.5 text-[10px] font-medium text-slate-500 dark:text-slate-400"
                >
                  <span className={`h-2 w-2 rounded-full ${wsConnected ? 'bg-emerald-500' : 'bg-slate-400'}`} />
                  {wsConnected ? t('live') : t('offline')}
                </span>
                <button
                  type="button"
                  onClick={() => {
                    if (isMobile) {
                      setMobileNavOpen(false);
                    } else {
                      setNavCollapsed(true);
                    }
                  }}
                  title={isMobile ? t('mobileCloseMenu') : t('sidebarCollapse')}
                  className="inline-flex h-7 w-7 items-center justify-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-800 dark:hover:text-slate-300"
                >
                  {isMobile ? <X className="h-4 w-4" /> : <PanelLeftClose className="h-4 w-4" />}
                </button>
              </div>
            </div>

            {/* Teams & per-team navigation */}
            <nav className="min-w-0 flex-1 overflow-y-auto overscroll-contain whitespace-nowrap px-3 pb-3">
              <div className="mb-2 mt-1 flex items-center justify-between px-1">
                <span className="text-[11px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                  {t('isolatedTeams')} ({teams.length})
                </span>
                <button
                  onClick={openTeamCreator}
                  className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-indigo-600 hover:bg-indigo-50 dark:text-indigo-400 dark:hover:bg-indigo-950/60"
                >
                  <Plus className="h-3 w-3" />
                  {t('newBtn')}
                </button>
              </div>

              <div className="space-y-1">
                {teams.map((tm) => {
                  const active = tm.id === selectedTeamId;
                  const expanded = expandedTeamId === tm.id;
                  const actionMenuOpen =
                    navActionMenu?.type === 'team' && navActionMenu.id === tm.id;
                  return (
                    <div key={tm.id}>
                      <div
                        className={`flex w-full items-center gap-1 rounded-xl px-2 py-1.5 text-xs transition ${
                          active
                            ? 'bg-slate-100 text-slate-900 dark:bg-slate-800/70 dark:text-slate-100'
                            : 'text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800/70 dark:hover:text-slate-200'
                        }`}
                      >
                        <button
                          type="button"
                          onClick={() => selectTeam(tm.id)}
                          className="flex min-w-0 flex-1 items-center gap-2 py-0.5 text-left"
                        >
                          <Users
                            className={`h-3.5 w-3.5 shrink-0 ${
                              active ? 'text-indigo-500 dark:text-indigo-400' : ''
                            }`}
                          />
                          <span className={`truncate ${active ? 'font-semibold' : ''}`}>
                            {tm.name}
                          </span>
                        </button>
                        <div className="flex shrink-0 items-center gap-1">
                          {(tm.pending_approvals || 0) > 0 && (
                            <span className="rounded-full bg-amber-500 px-1.5 py-0.2 text-[10px] font-bold text-white">
                              {tm.pending_approvals}
                            </span>
                          )}
                          <span className="font-mono text-[10px] opacity-60">
                            {tm.agent_count ?? 0}
                          </span>
                          <div className="relative" data-nav-menu>
                            <button
                              type="button"
                              onClick={() =>
                                setNavActionMenu((prev) =>
                                  prev?.type === 'team' && prev.id === tm.id
                                    ? null
                                    : { type: 'team', id: tm.id },
                                )
                              }
                              title={t('moreActions')}
                              aria-label={t('moreActions')}
                              aria-haspopup="menu"
                              aria-expanded={actionMenuOpen}
                              className={`inline-flex h-5 w-5 items-center justify-center rounded-md transition ${
                                actionMenuOpen
                                  ? 'bg-white text-slate-700 dark:bg-slate-700 dark:text-slate-200'
                                  : 'text-slate-400 hover:bg-white hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-700 dark:hover:text-slate-300'
                              }`}
                            >
                              <MoreHorizontal className="h-3.5 w-3.5" />
                            </button>
                            {actionMenuOpen && (
                              <div
                                role="menu"
                                className="absolute right-0 top-full z-50 mt-1 w-36 overflow-hidden rounded-xl border border-transparent bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.3)] dark:bg-slate-900"
                              >
                                <button
                                  type="button"
                                  role="menuitem"
                                  onClick={() => openTeamEditor(tm)}
                                  className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[11px] text-slate-600 transition hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                  <Pencil className="h-3 w-3" />
                                  {t('editTeam')}
                                </button>
                                <button
                                  type="button"
                                  role="menuitem"
                                  onClick={() => {
                                    setNavActionMenu(null);
                                    void handleTeamDeleted(tm);
                                  }}
                                  className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[11px] text-rose-600 transition hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/40"
                                >
                                  <Trash2 className="h-3 w-3" />
                                  {t('teamDelete')}
                                </button>
                              </div>
                            )}
                          </div>
                          <button
                            type="button"
                            onClick={() => toggleTeamMenu(tm.id)}
                            title={expanded ? t('teamMenuCollapse') : t('teamMenuExpand')}
                            className="inline-flex h-5 w-5 items-center justify-center rounded-md text-slate-400 transition hover:bg-white hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-700 dark:hover:text-slate-300"
                          >
                            <ChevronDown
                              className={`h-3.5 w-3.5 transition-transform ${
                                expanded ? 'rotate-180' : ''
                              }`}
                            />
                          </button>
                        </div>
                      </div>

                      <Collapsible open={expanded} className="ml-3 mt-1">
                        <div className="space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                          <div className="flex items-center justify-between px-2.5 pb-0.5 pt-1.5">
                            <button
                              type="button"
                              onClick={() => setActiveTab('projects')}
                              className={`text-[10px] font-semibold uppercase tracking-wider transition ${
                                activeTab === 'projects'
                                  ? 'text-indigo-600 dark:text-indigo-400'
                                  : 'text-slate-400 hover:text-indigo-600 dark:text-slate-500 dark:hover:text-indigo-400'
                              }`}
                            >
                              {t('navProjects')}
                            </button>
                            <button
                              type="button"
                              onClick={() => {
                                setEditingProject(null);
                                setProjectModalOpen(true);
                              }}
                              title={t('newProjectBtn')}
                              className="inline-flex h-4 w-4 items-center justify-center rounded text-slate-400 transition hover:bg-white hover:text-indigo-600 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                            >
                              <Plus className="h-3 w-3" />
                            </button>
                          </div>

                          {projects.map((project) => {
                            const projectActive = project.key === activeProject?.key;
                            const rowAgents = agents.filter((a) => a.project === project.key);
                            const rowAgentIds = new Set(rowAgents.map((a) => a.id));
                            const rowGroups = chatGroups.filter((g) =>
                              g.member_agent_ids.some((id) => rowAgentIds.has(id)),
                            );
                            const projectMenuOpen =
                              navActionMenu?.type === 'project' &&
                              navActionMenu.id === project.id;
                            const projectDeletable =
                              projects.length > 1 &&
                              (project.agent_count ?? 0) === 0 &&
                              (project.message_count ?? 0) === 0;
                            return (
                              <div key={project.id}>
                                <div className={`${projectNavItemClass(projectActive)} gap-0.5`}>
                                  <button
                                    type="button"
                                    onClick={() => {
                                      if (projectActive) {
                                        setFeedExpanded((v) => !v);
                                      } else {
                                        openProjectChat(project);
                                      }
                                    }}
                                    title={project.key}
                                    className="flex min-w-0 flex-1 items-center justify-between gap-2 py-0 text-left"
                                  >
                                    <span className="flex min-w-0 items-center gap-2">
                                      <FolderKanban className="h-3.5 w-3.5 shrink-0" />
                                      <span className="truncate">{project.name}</span>
                                    </span>
                                    <span className="flex items-center gap-1.5">
                                      <span className="font-mono text-[10px] opacity-70">
                                        {project.agent_count ?? 0}
                                      </span>
                                    </span>
                                  </button>
                                  <div className="relative shrink-0" data-nav-menu>
                                    <button
                                      type="button"
                                      onClick={() =>
                                        setNavActionMenu((prev) =>
                                          prev?.type === 'project' &&
                                          prev.id === project.id
                                            ? null
                                            : { type: 'project', id: project.id },
                                        )
                                      }
                                      title={t('moreActions')}
                                      aria-label={t('moreActions')}
                                      aria-haspopup="menu"
                                      aria-expanded={projectMenuOpen}
                                      className={`inline-flex h-6 w-6 items-center justify-center rounded-md transition ${
                                        projectMenuOpen
                                          ? 'bg-white text-slate-700 dark:bg-slate-700 dark:text-slate-200'
                                          : 'text-slate-400 hover:bg-white hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-700 dark:hover:text-slate-300'
                                      }`}
                                    >
                                      <MoreHorizontal className="h-3.5 w-3.5" />
                                    </button>
                                    {projectMenuOpen && (
                                      <div
                                        role="menu"
                                        className="absolute right-0 top-full z-50 mt-1 w-40 overflow-hidden rounded-xl border border-transparent bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.3)] dark:bg-slate-900"
                                      >
                                        <button
                                          type="button"
                                          role="menuitem"
                                          onClick={() => openProjectEditor(project)}
                                          className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[11px] text-slate-600 transition hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800"
                                        >
                                          <Pencil className="h-3 w-3" />
                                          {t('editProject')}
                                        </button>
                                        <button
                                          type="button"
                                          role="menuitem"
                                          disabled={!projectDeletable}
                                          title={
                                            projectDeletable
                                              ? undefined
                                              : t('projectDeleteBlocked')
                                          }
                                          onClick={() => {
                                            setNavActionMenu(null);
                                            void confirmDeleteProject(project);
                                          }}
                                          className={`flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[11px] transition ${
                                            projectDeletable
                                              ? 'text-rose-600 hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/40'
                                              : 'cursor-not-allowed text-slate-300 dark:text-slate-600'
                                          }`}
                                        >
                                          <Trash2 className="h-3 w-3" />
                                          {t('projectDelete')}
                                        </button>
                                      </div>
                                    )}
                                  </div>
                                  {projectActive && (
                                    <button
                                      type="button"
                                      onClick={() => setFeedExpanded((v) => !v)}
                                      title={
                                        feedExpanded ? t('projectCollapse') : t('projectExpand')
                                      }
                                      aria-label={
                                        feedExpanded ? t('projectCollapse') : t('projectExpand')
                                      }
                                      aria-expanded={feedExpanded}
                                      className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-slate-400 transition hover:bg-white hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-700 dark:hover:text-slate-300"
                                    >
                                      <ChevronDown
                                        className={`h-3 w-3 transition-transform ${
                                          feedExpanded ? 'rotate-180' : ''
                                        }`}
                                      />
                                    </button>
                                  )}
                                </div>

                                <Collapsible
                                  open={projectActive && feedExpanded}
                                  className="ml-2 mt-1"
                                >
                                  <div className="space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                                    <button
                                      type="button"
                                      onClick={() => openProjectChat(project)}
                                      className={teamNavItemClass(
                                        activeTab === 'feed' &&
                                          projectActive &&
                                          !dmAgentId &&
                                          !activeGroupId,
                                      )}
                                    >
                                      <span className="flex min-w-0 items-center gap-2">
                                        <Hash className="h-3 w-3 shrink-0" />
                                        <span className="truncate">{t('navChatroom')}</span>
                                      </span>
                                      <span className="font-mono text-[10px] opacity-70">
                                        {projectActive
                                          ? chatRoomMessageCount
                                          : project.message_count ?? 0}
                                      </span>
                                    </button>

                                    <div className="flex items-center justify-between px-2.5 pb-0.5 pt-1.5">
                                      <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                                        {t('navGroups')}
                                      </span>
                                      <button
                                        type="button"
                                        onClick={() => {
                                          setEditingGroup(null);
                                          setGroupModalOpen(true);
                                        }}
                                        title={t('navNewGroup')}
                                        className="inline-flex h-4 w-4 items-center justify-center rounded text-slate-400 transition hover:bg-white hover:text-indigo-600 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                                      >
                                        <Plus className="h-3 w-3" />
                                      </button>
                                    </div>

                                    {rowGroups.map((group) => {
                                      const gSessions = groupSessions.filter(
                                        (s) => s.group_id === group.id,
                                      );
                                      const hasMultipleSessions = gSessions.length > 1;
                                      const isGroupActive =
                                        activeTab === 'feed' &&
                                        projectActive &&
                                        activeGroupId === group.id;
                                      const isExpanded =
                                        hasMultipleSessions &&
                                        (expandedGroupSessions[group.id] ?? isGroupActive);

                                      return (
                                        <div key={group.id} className="group/grp">
                                          <div className="relative flex items-center">
                                            <button
                                              type="button"
                                              onClick={() => {
                                                if (!projectActive) {
                                                  selectProject(project, { preserveChannel: true });
                                                }
                                                if (hasMultipleSessions && isGroupActive) {
                                                  setExpandedGroupSessions((prev) => ({
                                                    ...prev,
                                                    [group.id]: !isExpanded,
                                                  }));
                                                  return;
                                                }
                                                openGroupChannel(group.id);
                                              }}
                                              title={
                                                lang === 'zh'
                                                  ? `打开群聊 ${group.name}`
                                                  : `Open group chat ${group.name}`
                                              }
                                              className={`${
                                                hasMultipleSessions
                                                  ? projectNavItemClass(isGroupActive)
                                                  : teamNavItemClass(isGroupActive)
                                              } ${hasMultipleSessions ? 'pr-12' : 'pr-7'}`}
                                            >
                                              <span className="flex min-w-0 items-center gap-2">
                                                <Users className="h-3 w-3 shrink-0" />
                                                <span className="truncate">{group.name}</span>
                                              </span>
                                              <span className="font-mono text-[10px] opacity-70 transition group-hover/grp:opacity-0">
                                                {group.member_agent_ids.length}
                                              </span>
                                            </button>
                                            <div className="absolute right-1.5 flex items-center gap-0.5">
                                              <button
                                                type="button"
                                                onClick={(e) => {
                                                  e.stopPropagation();
                                                  if (!projectActive) {
                                                    selectProject(project, {
                                                      preserveChannel: true,
                                                    });
                                                  }
                                                  void handleCreateGroupSession(group.id);
                                                }}
                                                title={t('groupNewSession')}
                                                aria-label={t('groupNewSession')}
                                                className={`inline-flex h-5 w-5 items-center justify-center rounded transition ${
                                                  isGroupActive && !hasMultipleSessions
                                                    ? 'text-white/80 opacity-0 hover:bg-white/15 hover:text-white group-hover/grp:opacity-100 focus:opacity-100'
                                                    : 'text-slate-400 opacity-0 hover:bg-white hover:text-indigo-600 group-hover/grp:opacity-100 focus:opacity-100 dark:hover:bg-slate-800 dark:hover:text-indigo-400'
                                                }`}
                                              >
                                                <Plus className="h-3 w-3" />
                                              </button>
                                              {hasMultipleSessions && (
                                                <button
                                                  type="button"
                                                  onClick={(e) => {
                                                    e.stopPropagation();
                                                    setExpandedGroupSessions((prev) => ({
                                                      ...prev,
                                                      [group.id]: !isExpanded,
                                                    }));
                                                  }}
                                                  title={
                                                    isExpanded
                                                      ? t('groupSessionCollapse')
                                                      : t('groupSessionExpand')
                                                  }
                                                  aria-label={
                                                    isExpanded
                                                      ? t('groupSessionCollapse')
                                                      : t('groupSessionExpand')
                                                  }
                                                  className="inline-flex h-5 w-5 items-center justify-center rounded text-slate-400 transition hover:bg-white hover:text-slate-600 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                                >
                                                  <ChevronDown
                                                    className={`h-3 w-3 transition-transform duration-200 ${
                                                      isExpanded ? 'rotate-0' : '-rotate-90'
                                                    }`}
                                                  />
                                                </button>
                                              )}
                                            </div>
                                          </div>

                                          {hasMultipleSessions && (
                                            <Collapsible
                                              open={isExpanded}
                                              className="ml-2 mt-0.5"
                                            >
                                              <div className="space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                                                {gSessions.map((sess, idx) => {
                                                  const label =
                                                    sess.title.trim() ||
                                                    t('dmSessionDefaultName', { n: idx + 1 });
                                                  const sessActive =
                                                    isGroupActive &&
                                                    activeGroupSessionId === sess.id;
                                                  return (
                                                    <div
                                                      key={sess.id}
                                                      className="group/grpsess relative flex items-center"
                                                    >
                                                      <button
                                                        type="button"
                                                        onClick={() => {
                                                          if (!projectActive) {
                                                            selectProject(project, {
                                                              preserveChannel: true,
                                                            });
                                                          }
                                                          openGroupChannel(group.id, sess.id);
                                                        }}
                                                        title={label}
                                                        className={`${teamNavItemClass(sessActive)} py-1.5 pr-7 text-[11px]`}
                                                      >
                                                        <span className="flex min-w-0 items-center gap-1.5">
                                                          <MessageSquare className="h-3 w-3 shrink-0 opacity-75" />
                                                          <span className="truncate">{label}</span>
                                                        </span>
                                                      </button>
                                                      <button
                                                        type="button"
                                                        onClick={(e) => {
                                                          e.stopPropagation();
                                                          void handleDeleteGroupSession(
                                                            sess,
                                                            label,
                                                          );
                                                        }}
                                                        title={t('dmSessionRemove')}
                                                        aria-label={t('dmSessionRemove')}
                                                        className={`absolute right-1.5 inline-flex h-5 w-5 items-center justify-center rounded opacity-0 transition group-hover/grpsess:opacity-100 focus:opacity-100 ${
                                                          sessActive
                                                            ? 'text-white/80 hover:bg-white/15 hover:text-white'
                                                            : 'text-slate-400 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400'
                                                        }`}
                                                      >
                                                        <Trash2 className="h-3 w-3" />
                                                      </button>
                                                    </div>
                                                  );
                                                })}
                                              </div>
                                            </Collapsible>
                                          )}
                                        </div>
                                      );
                                    })}

                                    {rowGroups.length === 0 && (
                                      <>
                                        <div className="px-2.5 py-1 text-[10px] text-slate-400 dark:text-slate-500">
                                          {t('navNoGroupsHint')}
                                        </div>
                                        <div className="mx-2 mt-1 border-t border-slate-200/70 dark:border-slate-800" />
                                      </>
                                    )}

                                    {rowAgents.length > 0 && (
                                      <>
                                        <div className="px-2.5 pb-0.5 pt-1.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                                          {t('navDirectMessages')}
                                        </div>
                                        {rowAgents.map((agent) => {
                                          const agentSessions = dmSessions.filter(
                                            (s) => s.agent_id === agent.id,
                                          );
                                          const hasMultipleSessions = agentSessions.length > 1;
                                          const isAgentDmActive =
                                            activeTab === 'feed' &&
                                            projectActive &&
                                            dmAgentId === agent.id;
                                          const isExpanded =
                                            hasMultipleSessions &&
                                            (expandedDmAgents[agent.id] ?? isAgentDmActive);

                                          return (
                                            <div key={agent.id} className="group/dm">
                                              <div className="relative flex items-center">
                                                <button
                                                  type="button"
                                                  onClick={() => {
                                                    if (hasMultipleSessions && isAgentDmActive) {
                                                      setExpandedDmAgents((prev) => ({
                                                        ...prev,
                                                        [agent.id]: !isExpanded,
                                                      }));
                                                      return;
                                                    }
                                                    openChatChannel(agent.id);
                                                  }}
                                                  title={
                                                    lang === 'zh'
                                                      ? `与 ${agent.name} 私聊（${formatDmStatusLabel(agent)}）`
                                                      : `Chat privately with ${agent.name} (${formatDmStatusLabel(agent)})`
                                                  }
                                                  className={`${
                                                    hasMultipleSessions
                                                      ? projectNavItemClass(isAgentDmActive)
                                                      : teamNavItemClass(isAgentDmActive)
                                                  } ${hasMultipleSessions ? 'pr-12' : 'pr-7'}`}
                                                >
                                                  <span className="flex min-w-0 items-center gap-2">
                                                    <EntityAvatar
                                                      id={agent.id}
                                                      name={agent.name}
                                                      role={agent.role}
                                                      online={agent.online}
                                                      badge={getDmAvatarBadge(agent.id)}
                                                      size="xs"
                                                    />
                                                    <span className="truncate">{agent.name}</span>
                                                  </span>
                                                </button>
                                                <div className="absolute right-1.5 flex items-center gap-0.5">
                                                  <button
                                                    type="button"
                                                    onClick={(e) => {
                                                      e.stopPropagation();
                                                      void handleCreateDmSession(agent.id);
                                                    }}
                                                    title={t('dmNewSession')}
                                                    aria-label={t('dmNewSession')}
                                                    className={`inline-flex h-5 w-5 items-center justify-center rounded transition ${
                                                      isAgentDmActive && !hasMultipleSessions
                                                        ? 'text-white/80 opacity-0 hover:bg-white/15 hover:text-white group-hover/dm:opacity-100 focus:opacity-100'
                                                        : 'text-slate-400 opacity-0 hover:bg-white hover:text-indigo-600 group-hover/dm:opacity-100 focus:opacity-100 dark:hover:bg-slate-800 dark:hover:text-indigo-400'
                                                    }`}
                                                  >
                                                    <Plus className="h-3 w-3" />
                                                  </button>
                                                  {hasMultipleSessions && (
                                                    <button
                                                      type="button"
                                                      onClick={(e) => {
                                                        e.stopPropagation();
                                                        setExpandedDmAgents((prev) => ({
                                                          ...prev,
                                                          [agent.id]: !isExpanded,
                                                        }));
                                                      }}
                                                      title={
                                                        isExpanded
                                                          ? t('dmSessionCollapse')
                                                          : t('dmSessionExpand')
                                                      }
                                                      aria-label={
                                                        isExpanded
                                                          ? t('dmSessionCollapse')
                                                          : t('dmSessionExpand')
                                                      }
                                                      className="inline-flex h-5 w-5 items-center justify-center rounded text-slate-400 transition hover:bg-white hover:text-slate-600 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                                    >
                                                      <ChevronDown
                                                        className={`h-3 w-3 transition-transform duration-200 ${
                                                          isExpanded ? 'rotate-0' : '-rotate-90'
                                                        }`}
                                                      />
                                                    </button>
                                                  )}
                                                </div>
                                              </div>

                                              {hasMultipleSessions && (
                                                <Collapsible
                                                  open={isExpanded}
                                                  className="ml-2 mt-0.5"
                                                >
                                                  <div className="space-y-0.5 border-l border-slate-200 pl-2 dark:border-slate-800">
                                                    {agentSessions.map((sess, idx) => {
                                                      const label =
                                                        sess.title.trim() ||
                                                        t('dmSessionDefaultName', { n: idx + 1 });
                                                      const sessActive =
                                                        isAgentDmActive &&
                                                        activeDmSessionId === sess.id;
                                                      const sessBadge = getDmSessionBadge(sess.id);
                                                      return (
                                                        <div
                                                          key={sess.id}
                                                          className="group/dmsess relative flex items-center"
                                                        >
                                                          <button
                                                            type="button"
                                                            onClick={() =>
                                                              openChatChannel(agent.id, sess.id)
                                                            }
                                                            title={label}
                                                            className={`${teamNavItemClass(sessActive)} py-1.5 pr-7 text-[11px]`}
                                                          >
                                                            <span className="flex min-w-0 items-center gap-1.5">
                                                              <MessageSquare className="h-3 w-3 shrink-0 opacity-75" />
                                                              <span className="truncate">
                                                                {label}
                                                              </span>
                                                              {sessBadge && (
                                                                <span
                                                                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                                                    sessBadge === 'action'
                                                                      ? 'bg-amber-500'
                                                                      : 'bg-rose-500'
                                                                  }`}
                                                                />
                                                              )}
                                                            </span>
                                                          </button>
                                                          <button
                                                            type="button"
                                                            onClick={(e) => {
                                                              e.stopPropagation();
                                                              void handleDeleteDmSession(
                                                                sess,
                                                                label,
                                                              );
                                                            }}
                                                            title={t('dmSessionRemove')}
                                                            aria-label={t('dmSessionRemove')}
                                                            className={`absolute right-1.5 inline-flex h-5 w-5 items-center justify-center rounded opacity-0 transition group-hover/dmsess:opacity-100 focus:opacity-100 ${
                                                              sessActive
                                                                ? 'text-white/80 hover:bg-white/15 hover:text-white'
                                                                : 'text-slate-400 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400'
                                                            }`}
                                                          >
                                                            <Trash2 className="h-3 w-3" />
                                                          </button>
                                                        </div>
                                                      );
                                                    })}
                                                  </div>
                                                </Collapsible>
                                              )}
                                            </div>
                                          );
                                        })}
                                      </>
                                    )}
                                  </div>
                                </Collapsible>
                              </div>
                            );
                          })}

                          {projects.length === 0 && (
                            <div className="px-2.5 py-1 text-[10px] text-slate-400 dark:text-slate-500">
                              {t('noProjectsYet')}
                            </div>
                          )}

                          <button
                            type="button"
                            onClick={() => setActiveTab('approvals')}
                            className={teamNavItemClass(activeTab === 'approvals')}
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              <ShieldCheck className="h-3.5 w-3.5 shrink-0" />
                              <span className="truncate">{t('navApprovals')}</span>
                            </span>
                            {pendingApprovalCount > 0 && (
                              <span className="rounded-full bg-amber-500 px-2 py-0.5 text-[10px] font-bold text-white">
                                {pendingApprovalCount}
                              </span>
                            )}
                          </button>

                          <button
                            type="button"
                            onClick={() => setActiveTab('agents')}
                            className={teamNavItemClass(activeTab === 'agents')}
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              <Bot className="h-3.5 w-3.5 shrink-0" />
                              <span className="truncate">{t('navAgents')}</span>
                            </span>
                            <span className="font-mono text-[10px] opacity-70">
                              {agents.filter((a) => a.online).length}/{agents.length}
                            </span>
                          </button>

                          <button
                            type="button"
                            onClick={() => setActiveTab('runs')}
                            className={teamNavItemClass(activeTab === 'runs')}
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              <Terminal className="h-3.5 w-3.5 shrink-0" />
                              <span className="truncate">{lang === 'zh' ? '运行记录' : 'Run History'}</span>
                            </span>
                            {runningCount > 0 ? (
                              <span className="rounded-full bg-indigo-500 px-2 py-0.5 text-[10px] font-bold text-white">
                                {runningCount}
                              </span>
                            ) : (
                              <span className="font-mono text-[10px] opacity-70">
                                {runs.length}
                              </span>
                            )}
                          </button>

                          <button
                            type="button"
                            onClick={() => setActiveTab('files')}
                            className={teamNavItemClass(activeTab === 'files')}
                          >
                            <span className="flex min-w-0 items-center gap-2">
                              <FolderGit2 className="h-3.5 w-3.5 shrink-0" />
                              <span className="truncate">{t('navFiles')}</span>
                            </span>
                            <span className="font-mono text-[10px] opacity-70">
                              {files.length}
                            </span>
                          </button>
                        </div>
                      </Collapsible>
                    </div>
                  );
                })}
              </div>
            </nav>

            {/* Mobile quick preferences */}
            <div className="flex items-center gap-1.5 px-4 pt-2 md:hidden">
              <button
                type="button"
                onClick={toggleLang}
                title={t('switchLangTip')}
                className="inline-flex h-8 flex-1 items-center justify-center gap-1 rounded-lg bg-slate-50 text-[11px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300"
              >
                <Languages className="h-3.5 w-3.5 text-slate-400" />
                {lang === 'zh' ? '中 / EN' : 'EN / 中'}
              </button>
              <button
                type="button"
                onClick={toggleTheme}
                title={theme === 'dark' ? t('switchToLight') : t('switchToDark')}
                className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-slate-50 text-slate-500 dark:bg-slate-800 dark:text-slate-300"
              >
                {theme === 'dark' ? (
                  <Sun className="h-3.5 w-3.5 text-amber-400" />
                ) : (
                  <Moon className="h-3.5 w-3.5 text-slate-400" />
                )}
              </button>
              <button
                type="button"
                onClick={refreshAll}
                title={t('refresh')}
                className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-slate-50 text-slate-500 dark:bg-slate-800 dark:text-slate-300"
              >
                <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              </button>
            </div>

            {/* Runtime Info & Backend Switcher */}
            <div className="space-y-2 p-4 text-[11px] text-slate-500 dark:text-slate-400">
              <button
                type="button"
                onClick={() => setActiveTab('settings')}
                title={activeProfile.baseUrl || window.location.origin}
                className="flex w-full items-center justify-between gap-2 rounded-lg border border-transparent bg-slate-50/70 px-2.5 py-1.5 text-left transition hover:bg-slate-100 dark:border-transparent dark:bg-slate-800/50 dark:hover:bg-slate-800"
              >
                <span className="flex items-center gap-1.5 min-w-0">
                  {activeProfile.isLocal ? (
                    <HardDrive className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                  ) : (
                    <Globe className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                  )}
                  <span className="truncate font-medium text-slate-700 dark:text-slate-200">
                    {activeProfile.isLocal
                      ? lang === 'zh'
                        ? '本地引擎'
                        : 'Local Engine'
                      : activeProfile.name}
                  </span>
                </span>
                <span className="shrink-0 font-mono text-[10px] text-indigo-600 dark:text-indigo-400">
                  {lang === 'zh' ? '切换' : 'Switch'}
                </span>
              </button>
              <div className="flex items-center gap-1.5">
                <button
                  onClick={() => {
                    setTokenDraft(getStoredToken());
                    setShowTokenModal(true);
                  }}
                  className="flex h-8 flex-1 items-center justify-center gap-1.5 rounded-lg border border-transparent bg-slate-50 text-xs font-medium text-slate-600 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                >
                  <KeyRound className="h-3.5 w-3.5" />
                  {t('commanderAuth')}
                </button>
                <button
                  type="button"
                  onClick={() => setActiveTab('settings')}
                  title={lang === 'zh' ? '系统设置' : 'Settings'}
                  className={`relative inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg transition ${
                    activeTab === 'settings'
                      ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                      : 'bg-slate-50 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:bg-slate-800 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-200'
                  }`}
                >
                  <Settings className="h-4 w-4" />
                  {!activeProfile.isLocal && (
                    <span className="absolute right-1.5 top-1.5 h-1.5 w-1.5 rounded-full bg-indigo-400" />
                  )}
                </button>
              </div>
            </div>
          </>
        )}
        {!isMobile && !showCollapsedRail && (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label={t('sidebarResize')}
            title={t('sidebarResize')}
            onPointerDown={beginLeftSidebarResize}
            onPointerMove={moveLeftSidebarResize}
            onPointerUp={endLeftSidebarResize}
            onPointerCancel={endLeftSidebarResize}
            onLostPointerCapture={endLeftSidebarResize}
            onDoubleClick={() => setLeftSidebarWidth(LEFT_SIDEBAR_DEFAULT_WIDTH)}
            className={`group absolute inset-y-0 right-0 z-40 hidden w-1.5 cursor-col-resize touch-none items-center justify-center md:flex ${
              leftSidebarResizing
                ? 'bg-indigo-100/60 dark:bg-indigo-950/60'
                : 'hover:bg-slate-100/70 dark:hover:bg-slate-800/60'
            }`}
          >
            <span
              className={`h-10 w-0.5 rounded-full transition-colors ${
                leftSidebarResizing
                  ? 'bg-indigo-500 dark:bg-indigo-400'
                  : 'bg-slate-200 group-hover:bg-indigo-400 dark:bg-slate-700 dark:group-hover:bg-indigo-500'
              }`}
            />
          </div>
        )}
      </aside>

      {/* Main Content */}
      <main
        className={`flex flex-1 min-w-0 flex-col overflow-hidden md:pb-0 ${
          isMobile && selectedTeam ? 'pb-[calc(3.5rem+env(safe-area-inset-bottom))]' : ''
        }`}
      >
        <header className="z-10 flex shrink-0 flex-wrap items-center gap-2 bg-white px-3 py-2.5 transition-colors md:justify-between md:gap-4 md:px-8 md:py-3.5 lg:flex-nowrap lg:px-8 lg:py-3.5 dark:bg-slate-900">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <button
              type="button"
              onClick={() => setMobileNavOpen(true)}
              title={t('mobileOpenMenu')}
              className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-slate-50 text-slate-600 transition hover:bg-slate-100 md:hidden dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
            >
              <Menu className="h-4 w-4" />
            </button>
            <div className="min-w-0 flex-1">
              <div className="flex min-w-0 items-center gap-2">
                <h1 className="min-w-0 truncate text-sm font-bold text-slate-900 sm:text-base dark:text-slate-50">
                  {selectedTeam ? selectedTeam.name : t('selectOrCreateTeam')}
                </h1>
                {selectedTeam && projects.length > 0 && (
                  <div className="hidden shrink-0 items-center gap-1.5 rounded-lg bg-slate-50 px-2 py-1 lg:inline-flex dark:bg-slate-800">
                    <FolderKanban className="h-3 w-3 text-slate-400" />
                    <PopupSelect
                      value={activeProject?.key || ''}
                      options={projects.map((project) => ({
                        value: project.key,
                        label: project.name,
                      }))}
                      onChange={(key) => {
                        const project = projects.find((p) => p.key === key);
                        if (project) selectProject(project);
                      }}
                      ariaLabel={t('projectSelectTip')}
                      title={t('projectSelectTip')}
                      className="max-w-[10rem] bg-transparent p-0 text-[11px] font-medium text-slate-700 dark:text-slate-200"
                    />
                  </div>
                )}
                {navCollapsed && teams.length > 0 && (
                  <div ref={quickTeamSwitcherRef} className="relative hidden shrink-0 md:block">
                    <button
                      type="button"
                      onClick={() => setQuickTeamSwitcherOpen((v) => !v)}
                      aria-expanded={quickTeamSwitcherOpen}
                      title={t('quickSwitchTeamTip')}
                      className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-50 px-2 py-1 text-[11px] font-medium text-indigo-700 transition hover:bg-indigo-100 dark:bg-indigo-950/60 dark:text-indigo-300 dark:hover:bg-indigo-900/60"
                    >
                      <Users className="h-3 w-3" />
                      <span className="hidden lg:inline">{t('quickSwitchTeam')}</span>
                      <ChevronDown
                        className={`h-3 w-3 transition-transform ${
                          quickTeamSwitcherOpen ? 'rotate-180' : ''
                        }`}
                      />
                    </button>

                    {quickTeamSwitcherOpen && (
                      <div className="absolute left-0 top-full z-50 mt-1 w-64 overflow-hidden rounded-xl bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.28)] dark:bg-slate-900">
                        <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                          {t('isolatedTeams')}
                        </div>
                        <div className="max-h-72 overflow-y-auto">
                          {teams.map((tm) => {
                            const active = tm.id === selectedTeamId;
                            return (
                              <button
                                key={tm.id}
                                type="button"
                                onClick={() => {
                                  selectTeam(tm.id);
                                  setQuickTeamSwitcherOpen(false);
                                }}
                                className={`flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[11px] transition ${
                                  active
                                    ? 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                                    : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
                                }`}
                              >
                                <Users className="h-3.5 w-3.5 shrink-0" />
                                <span className="min-w-0 flex-1 truncate">{tm.name}</span>
                                {(tm.pending_approvals || 0) > 0 && (
                                  <span className="rounded-full bg-amber-500 px-1.5 text-[9px] font-bold text-white">
                                    {tm.pending_approvals}
                                  </span>
                                )}
                                <span className="font-mono text-[9px] opacity-60">
                                  {tm.agent_count ?? 0}
                                </span>
                                {active && <Check className="h-3 w-3 shrink-0" />}
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
              {selectedTeam?.description && (
                <p className="mt-0.5 hidden min-w-0 truncate text-xs text-slate-500 sm:block dark:text-slate-400">
                  {selectedTeam.description}
                </p>
              )}
            </div>
          </div>

          <div className="flex items-center gap-1.5 md:gap-2">
            {/* Language Switcher (ZH / EN) */}
            <button
              type="button"
              onClick={toggleLang}
              title={t('switchLangTip')}
              className="hidden items-center gap-1.5 rounded-lg bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-600 transition hover:bg-slate-100 md:inline-flex lg:px-3 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
            >
              <Languages className="h-3.5 w-3.5 text-slate-400" />
              <span className="hidden font-mono lg:inline">{lang === 'zh' ? '中 / EN' : 'EN / 中'}</span>
            </button>

            {/* Dark / Light Mode Toggle */}
            <button
              type="button"
              onClick={toggleTheme}
              title={theme === 'dark' ? t('switchToLight') : t('switchToDark')}
              className="hidden items-center gap-1.5 rounded-lg bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-600 transition hover:bg-slate-100 md:inline-flex lg:px-3 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
            >
              {theme === 'dark' ? (
                <>
                  <Sun className="h-3.5 w-3.5 text-amber-400" />
                  <span className="hidden lg:inline">{t('themeLight')}</span>
                </>
              ) : (
                <>
                  <Moon className="h-3.5 w-3.5 text-slate-400" />
                  <span className="hidden lg:inline">{t('themeDark')}</span>
                </>
              )}
            </button>

            <button
              onClick={refreshAll}
              title={t('refresh')}
              className="hidden items-center gap-1.5 rounded-lg bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-600 transition hover:bg-slate-100 md:inline-flex lg:px-3 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span className="hidden lg:inline">{t('refresh')}</span>
            </button>

            {selectedTeam && (
              <button
                type="button"
                onClick={() => setSidebarOpen(true)}
                title={t('openSidebarPanel')}
                className="inline-flex h-9 w-9 items-center justify-center rounded-lg bg-slate-50 text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 xl:hidden dark:bg-slate-800 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-200"
              >
                <PanelRightOpen className="h-4 w-4" />
              </button>
            )}

          </div>

          {selectedTeam && projects.length > 0 && (
            <div className="flex w-full items-center gap-2 lg:hidden">
              <div className="inline-flex min-w-0 flex-1 items-center gap-1.5 rounded-lg bg-slate-50 px-2 py-1.5 dark:bg-slate-800">
                <FolderKanban className="h-3 w-3 shrink-0 text-slate-400" />
                <PopupSelect
                  value={activeProject?.key || ''}
                  options={projects.map((project) => ({
                    value: project.key,
                    label: project.name,
                  }))}
                  onChange={(key) => {
                    const project = projects.find((p) => p.key === key);
                    if (project) selectProject(project);
                  }}
                  ariaLabel={t('projectSelectTip')}
                  title={t('projectSelectTip')}
                  className="w-full min-w-0 bg-transparent p-0 text-[11px] font-medium text-slate-700 dark:text-slate-200"
                />
              </div>
            </div>
          )}
        </header>

        <div
          className={
            fullHeightTab
              ? 'flex flex-1 min-h-0 flex-col overflow-hidden px-2 py-2 md:px-6 md:py-3'
              : 'flex-1 overflow-y-auto overscroll-contain'
          }
        >
          <div
            className={
              activeTab === 'feed'
                ? 'mx-auto flex h-full w-full max-w-[1680px] flex-col'
                : 'mx-auto max-w-5xl px-3 py-4 md:px-8 md:py-6'
            }
          >
            {error && (
              <div className="mb-4 shrink-0 rounded-xl border border-transparent bg-rose-50 px-4 py-3 text-xs text-rose-700 dark:border-transparent dark:bg-rose-950/50 dark:text-rose-300">
                {t('apiErrorPrefix')}
                {error}
              </div>
            )}

            {activeTab === 'settings' ? (
              <SettingsPanel
                health={health}
                wsConnected={wsConnected}
                onConnectionChanged={handleConnectionChanged}
              />
            ) : selectedTeam ? (
              <>
                {activeTab === 'feed' && (
                  <div className="flex min-h-0 w-full flex-1 gap-3">
                    <div className="flex min-w-0 flex-1 flex-col">
                      <CollaborationFeed
                        team={selectedTeam}
                        agents={agents}
                        roles={roles}
                        messages={messages}
                        files={files}
                        runs={runs}
                        liveLogs={liveLogs}
                        acpPermissions={acpPermissions}
                        liveAcpStates={liveAcpStates}
                        dmAgent={dmAgent}
                        dmSession={activeDmSession}
                        dmSessionLabel={activeDmSessionLabel}
                        dmSessionCount={activeAgentDmSessions.length}
                        group={selectedGroup}
                        groupSession={activeGroupSession}
                        groupSessionLabel={activeGroupSessionLabel}
                        groupSessionCount={activeGroupSessions.length}
                        projects={projects}
                        activeProject={activeProject}
                        onSelectProject={openProjectChat}
                        hasMoreMessages={hasMoreMessages}
                        loadingOlderMessages={loadingOlderMessages}
                        onLoadOlder={loadOlderMessages}
                        onOpenDm={openChatChannel}
                        onCreateDmSession={(agentId) => {
                          void handleCreateDmSession(agentId);
                        }}
                        onCreateGroupSession={(groupId) => {
                          void handleCreateGroupSession(groupId);
                        }}
                        onGroupSaved={handleGroupSaved}
                        onGroupDeleted={handleGroupDeleted}
                        onRefresh={refreshAll}
                      />
                    </div>

                    <RightSidebar
                      open={sidebarOpen}
                      activePanelId={sidebarPanelId}
                      params={sidebarParams}
                      team={selectedTeam}
                      agents={agents}
                      onOpenPanel={openSidebarPanel}
                      onClose={() => setSidebarOpen(false)}
                      onExpand={() => setSidebarOpen(true)}
                    />
                  </div>
                )}
                {activeTab === 'projects' && (
                  <ProjectsPanel
                    team={selectedTeam}
                    projects={projects}
                    activeProjectKey={activeProject?.key || ''}
                    onOpenProject={openProjectChat}
                    onCreate={() => {
                      setEditingProject(null);
                      setProjectModalOpen(true);
                    }}
                    onEdit={(project) => {
                      setEditingProject(project);
                      setProjectModalOpen(true);
                    }}
                    onDelete={handleProjectDeleted}
                  />
                )}
                {activeTab === 'approvals' && (
                  <ApprovalQueue
                    team={selectedTeam}
                    approvals={projectApprovals}
                    groups={chatGroups}
                    onRefresh={refreshAll}
                  />
                )}
                {activeTab === 'agents' && (
                  <AgentRoster
                    team={selectedTeam}
                    agents={agents}
                    roles={roles}
                    projects={projects}
                    onRefresh={refreshAll}
                    onOpenDiff={(agentId) => {
                      setActiveTab('feed');
                      openSidebarPanel('file-diff', { agentId });
                    }}
                  />
                )}
                {activeTab === 'runs' && (
                  <AgentRunsPanel
                    team={selectedTeam}
                    agents={agents}
                    runs={runs}
                    liveLogs={liveLogs}
                    runsHasMore={runsHasMore}
                    loadingMoreRuns={loadingMoreRuns}
                    onLoadMoreRuns={loadMoreRuns}
                    onRefresh={refreshAll}
                    onOpenTerminal={(agentId) => {
                      setActiveTab('feed');
                      openSidebarPanel('terminal', { agentId });
                    }}
                  />
                )}
                {activeTab === 'files' && (
                  <FileVault team={selectedTeam} files={files} onRefresh={refreshAll} />
                )}
              </>
            ) : (
              <div className="rounded-2xl border border-dashed border-transparent bg-white p-8 text-center md:p-14 dark:border-transparent dark:bg-slate-900">
                <p className="text-sm text-slate-600 dark:text-slate-400">{t('noTeamsYet')}</p>
                <button
                  onClick={openTeamCreator}
                  className="mt-4 inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white hover:bg-indigo-700"
                >
                  <Plus className="h-4 w-4" />
                  {t('createFirstTeam')}
                </button>
              </div>
            )}
          </div>
        </div>
      </main>

      {isMobile && selectedTeam && (
        <nav className="fixed inset-x-0 bottom-0 z-30 border-t border-slate-200 bg-white/95 pb-[env(safe-area-inset-bottom)] backdrop-blur dark:border-slate-800 dark:bg-slate-900/95">
          <div className="grid grid-cols-6">
            {mobileNavItems.map((item) => {
              const active = activeTab === item.tab;
              return (
                <button
                  key={item.tab}
                  type="button"
                  onClick={() => {
                    if (item.tab === 'feed' && activeTab === 'feed') {
                      setChatTargetSheetOpen((open) => !open);
                    } else {
                      setActiveTab(item.tab);
                    }
                  }}
                  aria-expanded={item.tab === 'feed' ? chatTargetSheetOpen : undefined}
                  className={`relative flex min-w-0 flex-col items-center gap-0.5 py-2 transition ${
                    active
                      ? 'text-indigo-600 dark:text-indigo-400'
                      : 'text-slate-500 dark:text-slate-400'
                  }`}
                >
                  <item.icon className="h-4 w-4" />
                  <span className="relative flex w-full min-w-0 items-center justify-center px-0.5 text-[10px] font-medium">
                    <span className="truncate">{item.label}</span>
                    {item.tab === 'feed' && (
                      <ChevronDown
                        className={`absolute right-0.5 top-1/2 h-2.5 w-2.5 shrink-0 -translate-y-1/2 transition-transform ${
                          chatTargetSheetOpen ? '' : 'rotate-180'
                        }`}
                      />
                    )}
                  </span>
                  {item.badge > 0 && (
                    <span
                      className={`absolute right-[22%] top-0.5 min-w-[14px] rounded-full px-1 text-center text-[9px] font-bold leading-[14px] text-white ${
                        item.tab === 'approvals' ? 'bg-amber-500' : 'bg-indigo-500'
                      }`}
                    >
                      {item.badge > 99 ? '99+' : item.badge}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </nav>
      )}

      {isMobile && selectedTeam && (
        <ChatTargetSheet
          open={chatTargetSheetOpen}
          onClose={() => setChatTargetSheetOpen(false)}
          project={activeProject}
          groups={projectGroups}
          groupSessions={groupSessions}
          agents={activeProjectAgents}
          dmSessions={dmSessions}
          activeGroupId={activeGroupId}
          activeGroupSessionId={activeGroupSessionId}
          dmAgentId={dmAgentId}
          activeDmSessionId={activeDmSessionId}
          onOpenChatroom={() => {
            if (activeProject) {
              openProjectChat(activeProject);
            } else {
              openChatChannel(null);
            }
            setChatTargetSheetOpen(false);
          }}
          onOpenGroup={(groupId, sessionId) => {
            openGroupChannel(groupId, sessionId);
            setChatTargetSheetOpen(false);
          }}
          onCreateGroupSession={(groupId) => {
            void handleCreateGroupSession(groupId);
            setChatTargetSheetOpen(false);
          }}
          onDeleteGroupSession={(session, label) => {
            void handleDeleteGroupSession(session, label);
          }}
          onOpenAgent={(agentId, sessionId) => {
            openChatChannel(agentId, sessionId);
            setChatTargetSheetOpen(false);
          }}
          onCreateDmSession={(agentId) => {
            void handleCreateDmSession(agentId);
            setChatTargetSheetOpen(false);
          }}
          onDeleteDmSession={(session, label) => {
            void handleDeleteDmSession(session, label);
          }}
        />
      )}

      {teamModalOpen && (
        <TeamModal
          key={editingTeam?.id || 'new-team'}
          team={editingTeam}
          onClose={() => {
            setTeamModalOpen(false);
            setEditingTeam(null);
          }}
          onSaved={handleTeamSaved}
        />
      )}

      {/* Token Config Modal */}
      {showTokenModal && (
        <div className="mobile-sheet-overlay fixed inset-0 z-50 m-0 flex items-end justify-center bg-slate-900/60 p-0 backdrop-blur-xs sm:items-center sm:p-4">
          <form
            onSubmit={handleSaveToken}
            className="max-h-[92vh] w-full max-w-md overflow-y-auto rounded-t-2xl border border-transparent bg-white p-5 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] space-y-4 sm:rounded-2xl sm:p-6 dark:border-transparent dark:bg-slate-900"
          >
            <h3 className="text-base font-semibold text-slate-900 dark:text-slate-50">
              {t('tokenModalTitle')}
            </h3>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {t('tokenModalDesc1')}{' '}
              <span className="font-mono text-indigo-600 dark:text-indigo-400">
                arbor-commander-dev
              </span>{' '}
              {t('tokenModalDesc2')}{' '}
              <span className="font-mono">ARBOR_ADMIN_TOKEN</span> {t('tokenModalDesc3')}
            </p>
            <input
              value={tokenDraft}
              onChange={(e) => setTokenDraft(e.target.value)}
              className="w-full rounded-xl border border-transparent bg-white px-3.5 py-2 font-mono text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
            />
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setShowTokenModal(false)}
                className="rounded-xl px-3.5 py-2 text-xs text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800"
              >
                {t('cancel')}
              </button>
              <button
                type="submit"
                className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white hover:bg-indigo-700"
              >
                {t('saveAndReconnect')}
              </button>
            </div>
          </form>
        </div>
      )}

      {groupModalOpen && selectedTeam && (
        <ChatGroupModal
          key={editingGroup?.id || 'new-group'}
          team={selectedTeam}
          agents={agents}
          group={editingGroup}
          onClose={() => {
            setGroupModalOpen(false);
            setEditingGroup(null);
          }}
          onSaved={handleGroupSaved}
          onDeleted={handleGroupDeleted}
        />
      )}

      {createDmSessionAgentId && (() => {
        const targetAgent = agents.find((a) => a.id === createDmSessionAgentId);
        if (!targetAgent) return null;
        return (
          <CreateDMSessionModal
            key={targetAgent.id}
            agent={targetAgent}
            onClose={() => setCreateDmSessionAgentId(null)}
            onCreate={(payload) => submitCreateDmSession(targetAgent.id, payload)}
          />
        );
      })()}

      {projectModalOpen && selectedTeam && (
        <ProjectModal
          key={editingProject?.id || 'new-project'}
          team={selectedTeam}
          project={editingProject}
          onClose={() => {
            setProjectModalOpen(false);
            setEditingProject(null);
          }}
          onSaved={handleProjectSaved}
        />
      )}
    </div>
  );
}
