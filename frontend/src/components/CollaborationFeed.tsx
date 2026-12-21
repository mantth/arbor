import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Send,
  Paperclip,
  MessageSquarePlus,
  Bot,
  Cpu,
  CheckCheck,
  Clock,
  AlertCircle,
  Loader2,
  X,
  Plus,
  Search,
  Pencil,
  Trash2,
  Check,
  Eye,
  Download,
  CornerUpLeft,
  Square,
  ChevronDown,
  ChevronUp,
  ChevronLeft,
  ChevronRight,
  Type,
  Users,
  ShieldAlert,
  FolderKanban,
  MessageSquare,
  SquareTerminal,
  SlidersHorizontal,
  ListFilter,
  RotateCcw,
  Settings,
  Tag,
  Briefcase,
  UserRound,
  FolderOpen,
  GitBranch,
  Sparkles,
} from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import { api } from '../api/client';
import {
  ROLE_PRESETS,
  type ACPPermissionRequest,
  type ACPSessionState,
  type Agent,
  type AgentRun,
  type ArtifactFile,
  type ChatGroup,
  type DMSession,
  type Delivery,
  type GroupSession,
  type Message,
  type Project,
  type RunLogChunk,
  type Team,
  type TeamRole,
} from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { useConfirm } from '../contexts/ConfirmContext';
import type { TranslationKey } from '../i18n/translations';
import { MarkdownBody } from './CodeDocRenderer';
import { FilePreviewModal } from './FilePreviewModal';
import { EntityAvatar } from './EntityAvatar';
import { RoleIcon } from './RoleIcon';
import { RunLogTimeline } from './RunLogTimeline';
import { TerminalPanel, isTerminalAgent } from './TerminalPanel';
import { ACPChatPanel, isACPChatAgent } from './ACPChatPanel';
import { PopupSelect } from './PopupSelect';

interface Props {
  team: Team;
  agents: Agent[];
  roles: TeamRole[];
  messages: Message[];
  files: ArtifactFile[];
  runs?: AgentRun[];
  liveLogs?: Record<string, RunLogChunk[]>;
  acpPermissions?: ACPPermissionRequest[];
  liveAcpStates?: Record<string, ACPSessionState>;
  dmAgent?: Agent | null;
  dmSession?: DMSession | null;
  dmSessionLabel?: string;
  dmSessionCount?: number;
  group?: ChatGroup | null;
  groupSession?: GroupSession | null;
  groupSessionLabel?: string;
  groupSessionCount?: number;
  projects?: Project[];
  activeProject?: Project | null;
  onSelectProject?: (project: Project) => void;
  hasMoreMessages?: boolean;
  loadingOlderMessages?: boolean;
  onLoadOlder?: () => Promise<void> | void;
  onOpenDm?: (agentId: string) => void;
  onCreateDmSession?: (agentId: string) => void;
  onCreateGroupSession?: (groupId: string) => void;
  onGroupSaved?: (group: ChatGroup) => void;
  onGroupDeleted?: (group: ChatGroup) => void;
  onRefresh: () => void;
}

const DELIVERY_CLS: Record<string, { key: TranslationKey; cls: string }> = {
  awaiting_approval: {
    key: 'del_awaiting_approval',
    cls: 'bg-amber-50 text-amber-700 border-transparent dark:bg-amber-950/50 dark:text-amber-300 dark:border-transparent',
  },
  pending: {
    key: 'del_pending',
    cls: 'bg-sky-50 text-sky-700 border-transparent dark:bg-sky-950/50 dark:text-sky-300 dark:border-transparent',
  },
  delivered: {
    key: 'del_delivered',
    cls: 'bg-indigo-50 text-indigo-700 border-transparent dark:bg-indigo-950/50 dark:text-indigo-300 dark:border-transparent',
  },
  acked: {
    key: 'del_acked',
    cls: 'bg-emerald-50 text-emerald-700 border-transparent dark:bg-emerald-950/50 dark:text-emerald-300 dark:border-transparent',
  },
  rejected: {
    key: 'del_rejected',
    cls: 'bg-rose-50 text-rose-700 border-transparent dark:bg-rose-950/50 dark:text-rose-300 dark:border-transparent',
  },
  changes_requested: {
    key: 'del_changes_requested',
    cls: 'bg-purple-50 text-purple-700 border-transparent dark:bg-purple-950/50 dark:text-purple-300 dark:border-transparent',
  },
};

function isDirectHumanAgentMessage(msg: Message, agentId: string): boolean {
  return (
    (msg.sender_type === 'human' &&
      msg.target_type === 'agent' &&
      (msg.target_agent_ids || []).includes(agentId)) ||
    (msg.sender_type === 'agent' && msg.sender_id === agentId && msg.target_type === 'human')
  );
}

function liveLogSummary(chunk: RunLogChunk, isZh: boolean): string {
  let prefix = '';
  if (chunk.kind === 'thought') {
    prefix = isZh ? '思考：' : 'Thinking: ';
  } else if (chunk.kind === 'tool') {
    prefix = isZh ? '工具：' : 'Tool: ';
  } else if (chunk.kind === 'plan') {
    prefix = isZh ? '计划：' : 'Plan: ';
  }
  return `${prefix}${chunk.text}`;
}

function hasMention(text: string, name: string): boolean {
  const escapedName = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return new RegExp(`(^|[^\\w@])@${escapedName}(?![\\p{L}\\p{N}_@])`, 'u').test(text);
}

function hasBroadcastMention(text: string): boolean {
  return hasMention(text, 'all') || hasMention(text, 'team');
}

function appendMention(text: string, name: string): string {
  if (hasMention(text, name)) return text;
  const separator = text && !/\s$/.test(text) ? ' ' : '';
  return `${text}${separator}@${name} `;
}

/** Returns a match rank (lower is better) or -1 when the query is not a fuzzy match. */
function fuzzyScore(text: string, query: string): number {
  if (!query) return 0;
  const target = text.toLowerCase();
  const index = target.indexOf(query);
  if (index === 0) return 1;
  if (index > 0) return 2;
  let cursor = 0;
  for (const char of query) {
    cursor = target.indexOf(char, cursor);
    if (cursor === -1) return -1;
    cursor += 1;
  }
  return 3;
}

interface MobileSelectOption {
  value: string;
  label: string;
}

/** Icon-triggered select used to keep toolbars compact and aligned. */
function IconSelect({
  value,
  options,
  onChange,
  label,
  icon: Icon,
  placement = 'up',
  align = 'left',
  active = false,
  size = 'sm',
  variant = 'muted',
  tone = 'indigo',
  radiusClassName = 'rounded-lg',
  menuClassName = 'w-48',
  className = '',
  buttonClassName = '',
}: {
  value: string;
  options: MobileSelectOption[];
  onChange: (value: string) => void;
  label: string;
  icon: LucideIcon;
  placement?: 'up' | 'down';
  align?: 'left' | 'right';
  active?: boolean;
  size?: 'sm' | 'md';
  variant?: 'muted' | 'surface' | 'ghost';
  tone?: 'indigo' | 'amber';
  radiusClassName?: string;
  menuClassName?: string;
  className?: string;
  buttonClassName?: string;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (event: PointerEvent) => {
      if (ref.current && !ref.current.contains(event.target as Node)) setOpen(false);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false);
    };
    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const selected = options.find((option) => option.value === value);

  return (
    <div ref={ref} className={`relative shrink-0 ${className}`}>
      <button
        type="button"
        onClick={() => setOpen((current) => !current)}
        aria-label={label}
        aria-haspopup="listbox"
        aria-expanded={open}
        title={selected ? `${label}: ${selected.label}` : label}
        className={`relative inline-flex items-center justify-center ${radiusClassName} border border-transparent outline-none transition ${
          size === 'md' ? 'h-8 w-8' : 'h-7 w-7'
        } ${
          active
            ? tone === 'amber'
              ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/50 dark:text-amber-300'
              : 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
            : variant === 'surface'
              ? 'bg-white text-slate-600 hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700'
              : variant === 'ghost'
                ? 'bg-transparent text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700 dark:hover:text-slate-200'
                : 'bg-slate-50 text-slate-600 hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700'
        } ${buttonClassName}`}
      >
        <Icon className="h-3.5 w-3.5" />
        {active && (
          <span
            className={`absolute right-1 top-1 h-1 w-1 rounded-full ${
              tone === 'amber' ? 'bg-amber-500' : 'bg-indigo-500'
            }`}
          />
        )}
      </button>
      {open && (
        <div
          role="listbox"
          aria-label={label}
          className={`absolute z-30 ${menuClassName} overflow-hidden rounded-xl border border-transparent bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] dark:bg-slate-900 ${
            placement === 'up' ? 'bottom-full mb-1' : 'top-full mt-1'
          } ${align === 'right' ? 'right-0' : 'left-0'}`}
        >
          <div className="max-h-60 overflow-y-auto">
            {options.map((option) => {
              const isSelected = option.value === value;
              return (
                <button
                  key={option.value}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  title={option.label}
                  onClick={() => {
                    onChange(option.value);
                    setOpen(false);
                  }}
                  className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition ${
                    isSelected
                      ? tone === 'amber'
                        ? 'bg-amber-50 font-medium text-amber-800 dark:bg-amber-950/50 dark:text-amber-300'
                        : 'bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                      : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800'
                  }`}
                >
                  <span className="min-w-0 flex-1 truncate">{option.label}</span>
                  {isSelected && <Check className="h-3 w-3 shrink-0" />}
                </button>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

function ComposerMenuItem({
  icon: Icon,
  label,
  value,
  selected = false,
  chevron = false,
  onClick,
}: {
  icon?: LucideIcon;
  label: string;
  value?: string;
  selected?: boolean;
  chevron?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      onClick={onClick}
      className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs text-slate-600 transition hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800"
    >
      {Icon ? (
        <Icon className="h-3.5 w-3.5 shrink-0 text-slate-400" />
      ) : (
        <span className="h-3.5 w-3.5 shrink-0" />
      )}
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {value && (
        <span className="max-w-[7.5rem] truncate text-[10px] text-slate-400 dark:text-slate-500">
          {value}
        </span>
      )}
      {selected ? (
        <Check className="h-3 w-3 shrink-0 text-indigo-600 dark:text-indigo-400" />
      ) : chevron ? (
        <ChevronRight className="h-3 w-3 shrink-0 text-slate-400" />
      ) : null}
    </button>
  );
}

const FEEDBACK_CLS: Record<string, { key: TranslationKey; cls: string }> = {
  suggestion: {
    key: 'fb_suggestion',
    cls: 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300',
  },
  question: {
    key: 'fb_question',
    cls: 'bg-sky-50 text-sky-700 dark:bg-sky-950/60 dark:text-sky-300',
  },
  change_request: {
    key: 'fb_change_request',
    cls: 'bg-amber-50 text-amber-700 dark:bg-amber-950/60 dark:text-amber-300',
  },
  issue: {
    key: 'fb_issue',
    cls: 'bg-rose-50 text-rose-700 dark:bg-rose-950/60 dark:text-rose-300',
  },
  comment: {
    key: 'fb_comment',
    cls: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300',
  },
  praise: {
    key: 'fb_praise',
    cls: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300',
  },
};

export function CollaborationFeed({
  team,
  agents,
  roles,
  messages,
  files,
  runs = [],
  liveLogs = {},
  acpPermissions = [],
  liveAcpStates = {},
  dmAgent = null,
  dmSession = null,
  dmSessionLabel = '',
  dmSessionCount = 0,
  group = null,
  groupSession = null,
  groupSessionLabel = '',
  groupSessionCount = 0,
  projects = [],
  activeProject = null,
  onSelectProject,
  hasMoreMessages = false,
  loadingOlderMessages = false,
  onLoadOlder,
  onOpenDm,
  onCreateDmSession,
  onCreateGroupSession,
  onGroupSaved,
  onGroupDeleted,
  onRefresh,
}: Props) {
  const { lang, sendShortcut, t } = usePreferences();
  const confirmDialog = useConfirm();
  const isZh = lang === 'zh';

  const availableRoles = useMemo(
    () =>
      Array.from(
        new Set([
          ...Object.keys(ROLE_PRESETS),
          ...roles.map((r) => r.name),
          ...agents.map((a) => a.role).filter(Boolean),
        ]),
      ),
    [roles, agents],
  );

  const agentById = useMemo(() => {
    const map = new Map<string, Agent>();
    for (const a of agents) map.set(a.id, a);
    return map;
  }, [agents]);
  const activeProjectKey = activeProject?.key || '';
  const projectNameByKey = useMemo(() => {
    const map = new Map<string, string>();
    for (const project of projects) map.set(project.key, project.name);
    return map;
  }, [projects]);
  const projectAgents = useMemo(
    () => (activeProjectKey ? agents.filter((a) => a.project === activeProjectKey) : agents),
    [agents, activeProjectKey],
  );

  const messageById = useMemo(() => {
    const map = new Map<string, Message>();
    for (const m of messages) map.set(m.id, m);
    return map;
  }, [messages]);

  const isDm = Boolean(dmAgent);
  const isGroup = Boolean(group);
  const [dmMode, setDmMode] = useState<'chat' | 'acp' | 'terminal'>('chat');
  const [acpState, setAcpState] = useState<ACPSessionState | null>(null);
  const [acpStateRefreshSeq, setAcpStateRefreshSeq] = useState(0);

  useEffect(() => {
    if (!isDm || !dmAgent || dmAgent.runtime_type !== 'acp') {
      setAcpState(null);
      return;
    }
    let canceled = false;
    api
      .getAgentACPState(team.id, dmAgent.id, dmSession?.id)
      .then((state) => {
        if (!canceled) setAcpState(state);
      })
      .catch(() => {
        if (!canceled) setAcpState(null);
      });
    return () => {
      canceled = true;
    };
  }, [
    isDm,
    team.id,
    dmAgent?.id,
    dmAgent?.runtime_type,
    dmAgent?.binary_path,
    dmSession?.id,
    runs.length,
    acpStateRefreshSeq,
  ]);

  const liveAcpState = dmAgent
    ? liveAcpStates[`${dmAgent.id}:${dmSession?.id || ''}`] ||
      liveAcpStates[`${dmAgent.id}:`] ||
      null
    : null;
  const effectiveAcpState = liveAcpState || acpState;

  const dmAcpChatAvailable = Boolean(isDm && dmAgent && isACPChatAgent(dmAgent, effectiveAcpState));
  const dmTerminalAvailable = Boolean(isDm && dmAgent && isTerminalAgent(dmAgent));
  const acpChatMode = isDm && dmMode === 'acp' && dmAcpChatAvailable;
  const terminalMode = isDm && dmMode === 'terminal' && dmTerminalAvailable;

  // Private chats default to chat mode when switching agents.
  useEffect(() => {
    setDmMode('chat');
  }, [dmAgent?.id]);

  useEffect(() => {
    if (!dmTerminalAvailable && dmMode === 'terminal') {
      setDmMode('chat');
    } else if (!dmAcpChatAvailable && dmMode === 'acp') {
      setDmMode('chat');
    }
  }, [dmTerminalAvailable, dmAcpChatAvailable, dmMode]);

  const channelKey = group
    ? `${team.id}:group:${group.id}:${groupSession?.id || 'default'}`
    : dmAgent
      ? `${team.id}:dm:${dmAgent.id}:${dmSession?.id || 'default'}`
      : `${team.id}:room`;
  const groupMemberAgents = useMemo(() => {
    if (!group) return [];
    return group.member_agent_ids
      .map((id) => agentById.get(id))
      .filter((agent): agent is Agent => Boolean(agent));
  }, [group, agentById]);

  // Messages belonging to the selected private conversation:
  // - human -> agent direct messages
  // - agent -> human private replies (target_type=human)
  // - threaded descendants of either side
  const dmMessageIds = useMemo(() => {
    const ids = new Set<string>();
    if (!dmAgent) return ids;
    const matchesSession = (m: Message) =>
      dmSession ? m.dm_session_id === dmSession.id : !m.dm_session_id;
    for (const m of messages) {
      if (matchesSession(m) && isDirectHumanAgentMessage(m, dmAgent.id)) ids.add(m.id);
    }
    if (ids.size > 0) {
      const sorted = [...messages].sort((a, b) => a.seq - b.seq);
      for (const m of sorted) {
        if (!m.parent_id || !ids.has(m.parent_id)) continue;
        if (!matchesSession(m)) continue;
        if (
          (m.sender_type === 'agent' && m.sender_id === dmAgent.id) ||
          m.sender_type === 'human'
        ) {
          ids.add(m.id);
        }
      }
    }
    return ids;
  }, [messages, dmAgent, dmSession]);

  // The chatroom holds team/role collaboration, system notices, and agent-to-agent
  // direct messages (commander oversight). Human <-> agent DMs live in DM channels.
  const channelMessages = useMemo(() => {
    const inProject = (m: Message) => !activeProjectKey || m.project === activeProjectKey;
    if (group) {
      const matchesGroupSession = (m: Message) =>
        groupSession ? m.group_session_id === groupSession.id : !m.group_session_id;
      return messages.filter(
        (m) =>
          inProject(m) &&
          ((m.group_id === group.id && matchesGroupSession(m)) ||
            (m.sender_type === 'system' && !m.group_id)),
      );
    }
    if (dmAgent) {
      return messages.filter(
        (m) =>
          inProject(m) &&
          dmMessageIds.has(m.id) &&
          m.metadata?.interaction_mode !== 'acp_direct',
      );
    }
    return messages.filter(
      (m) =>
        inProject(m) &&
        !m.group_id &&
        (m.sender_type === 'system' ||
          !(m.target_type === 'human' || (m.sender_type === 'human' && m.target_type === 'agent'))),
    );
  }, [messages, dmAgent, dmMessageIds, group, groupSession, activeProjectKey]);

  // Composer state
  const [targetType, setTargetType] = useState<'team' | 'agent' | 'role'>('team');
  const [selectedAgents, setSelectedAgents] = useState<string[]>([]);
  const [mentionedAgentIds, setMentionedAgentIds] = useState<string[]>([]);
  const [memberPickerOpen, setMemberPickerOpen] = useState(false);
  const [memberQuery, setMemberQuery] = useState('');
  const [targetRole, setTargetRole] = useState('developer');
  const [kind, setKind] = useState('task');
  const [title, setTitle] = useState('');
  const [showTitleInput, setShowTitleInput] = useState(false);
  const [body, setBody] = useState('');
  const [replyTo, setReplyTo] = useState<Message | null>(null);
  const [attachedFileIds, setAttachedFileIds] = useState<string[]>([]);
  const [showVaultPicker, setShowVaultPicker] = useState(false);
  const [forceApproval, setForceApproval] = useState(false);
  const [approverScope, setApproverScope] = useState('');
  const [composerMenuOpen, setComposerMenuOpen] = useState(false);
  const [composerMenuView, setComposerMenuView] = useState<
    'root' | 'target' | 'kind' | 'role' | 'project'
  >('root');
  const composerOptionsActive =
    kind !== 'task' ||
    title.trim() !== '' ||
    showTitleInput ||
    (!isGroup && targetType !== 'team');
  const approvalMenuOptions: MobileSelectOption[] = [
    { value: '__none__', label: isZh ? '不要求审批' : 'No approval' },
    { value: '', label: isZh ? '默认审批范围' : 'Default scope' },
    { value: 'human_only', label: t('scope_human_only_label') },
    { value: 'human_or_agent', label: t('scope_human_or_agent_label') },
    { value: 'any_member', label: t('scope_any_member_label') },
    ...(isDm
      ? []
      : [{ value: 'target_self', label: t('scope_target_self_label') }]),
  ];
  const [sending, setSending] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!memberPickerOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!memberPickerRef.current?.contains(event.target as Node)) {
        setMemberPickerOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    return () => document.removeEventListener('mousedown', handlePointerDown);
  }, [memberPickerOpen]);

  useEffect(() => {
    if (!composerMenuOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!memberPickerRef.current?.contains(event.target as Node)) {
        setComposerMenuOpen(false);
        setComposerMenuView('root');
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setComposerMenuOpen(false);
        setComposerMenuView('root');
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [composerMenuOpen]);

  // @mention autocomplete
  const [mentionQuery, setMentionQuery] = useState<string | null>(null);
  const [activeMentionIndex, setActiveMentionIndex] = useState(0);

  // Search & filter
  const [searchQuery, setSearchQuery] = useState('');
  const [searchKind, setSearchKind] = useState('all');
  const [filteredMessages, setFilteredMessages] = useState<Message[] | null>(null);
  const [searching, setSearching] = useState(false);

  // Edit / Delete / Feedback / Preview
  const [editingMsgId, setEditingMsgId] = useState<string | null>(null);
  const [editTitle, setEditTitle] = useState('');
  const [editBody, setEditBody] = useState('');
  const [editRequeue, setEditRequeue] = useState(false);
  const [savingEdit, setSavingEdit] = useState(false);
  const [deletingMsgId, setDeletingMsgId] = useState<string | null>(null);
  const [openFeedbackMsgId, setOpenFeedbackMsgId] = useState<string | null>(null);
  const [fbKind, setFbKind] = useState('suggestion');
  const [fbContent, setFbContent] = useState('');
  const [previewFile, setPreviewFile] = useState<ArtifactFile | null>(null);
  const [expandedRunIds, setExpandedRunIds] = useState<Record<string, boolean>>({});

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const bottomRef = useRef<HTMLDivElement | null>(null);
  const lastChannelKeyRef = useRef<string>('');
  const lastMaxSeqRef = useRef<number>(0);
  const pendingScrollRestoreRef = useRef<number | null>(null);
  const memberPickerRef = useRef<HTMLDivElement | null>(null);

  // Server-side search
  useEffect(() => {
    const q = searchQuery.trim();
    if (!q && searchKind === 'all') {
      setFilteredMessages(null);
      setSearching(false);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      setSearching(true);
      try {
        const res = await api.listMessages(team.id, {
          q,
          kind: searchKind,
          limit: 100,
          group_id: group?.id,
          group_session_id: group && groupSession ? groupSession.id : undefined,
          dm_session_id: !group && dmSession ? dmSession.id : undefined,
          project: activeProjectKey || undefined,
        });
        if (!cancelled) setFilteredMessages(res);
      } catch (err) {
        if (!cancelled) setError((err as Error).message);
      } finally {
        if (!cancelled) setSearching(false);
      }
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [
    team.id,
    searchQuery,
    searchKind,
    messages.length,
    group?.id,
    groupSession?.id,
    dmSession?.id,
    activeProjectKey,
  ]);

  // Apply the active channel filter to server-side search results as well.
  const channelFilteredMessages = useMemo(() => {
    if (filteredMessages === null) return null;
    const inProject = (m: Message) => !activeProjectKey || m.project === activeProjectKey;
    if (group) {
      const matchesGroupSession = (m: Message) =>
        groupSession ? m.group_session_id === groupSession.id : !m.group_session_id;
      return filteredMessages.filter(
        (m) => inProject(m) && m.group_id === group.id && matchesGroupSession(m),
      );
    }
    if (dmAgent) {
      const matchesSession = (m: Message) =>
        dmSession ? m.dm_session_id === dmSession.id : !m.dm_session_id;
      return filteredMessages.filter(
        (m) =>
          inProject(m) &&
          matchesSession(m) &&
          m.metadata?.interaction_mode !== 'acp_direct' &&
          (dmMessageIds.has(m.id) || isDirectHumanAgentMessage(m, dmAgent.id)),
      );
    }
    return filteredMessages.filter(
      (m) =>
        inProject(m) &&
        !m.group_id &&
        (m.sender_type === 'system' ||
          !(m.target_type === 'human' || (m.sender_type === 'human' && m.target_type === 'agent'))),
    );
  }, [filteredMessages, dmAgent, dmSession, dmMessageIds, group, groupSession, activeProjectKey]);

  const [sessionSettingsOpen, setSessionSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<'group' | 'sessions'>('group');
  const [groupName, setGroupName] = useState('');
  const [groupDesc, setGroupDesc] = useState('');
  const [groupMemberIds, setGroupMemberIds] = useState<string[]>([]);
  const [groupMemberQuery, setGroupMemberQuery] = useState('');
  const [groupBusy, setGroupBusy] = useState(false);
  const [groupError, setGroupError] = useState('');
  const [resettingAgentId, setResettingAgentId] = useState<string | null>(null);
  const [sessionResetError, setSessionResetError] = useState('');

  const openChatSettings = () => {
    setSessionResetError('');
    setGroupError('');
    if (group) {
      setGroupName(group.name || '');
      setGroupDesc(group.description || '');
      setGroupMemberIds(group.member_agent_ids || []);
      setGroupMemberQuery('');
      setSettingsTab('group');
    } else {
      setSettingsTab('sessions');
    }
    setSessionSettingsOpen(true);
  };

  const matchingGroupMemberCandidates = useMemo(() => {
    const q = groupMemberQuery.trim().toLowerCase();
    if (!q) return agents;
    return agents.filter((agent) => {
      const roleLabel =
        agent.role in ROLE_PRESETS ? t(`role_${agent.role}` as TranslationKey) : agent.role;
      return (
        agent.name.toLowerCase().includes(q) ||
        agent.role.toLowerCase().includes(q) ||
        roleLabel.toLowerCase().includes(q)
      );
    });
  }, [agents, groupMemberQuery, t]);

  const toggleGroupMember = (id: string) => {
    setGroupMemberIds((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const handleSaveGroupSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!group || groupBusy) return;
    const trimmedName = groupName.trim();
    if (!trimmedName) {
      setGroupError(t('groupNameRequired'));
      return;
    }
    if (groupMemberIds.length === 0) {
      setGroupError(t('groupMemberRequired'));
      return;
    }
    setGroupBusy(true);
    setGroupError('');
    try {
      const saved = await api.updateChatGroup(team.id, group.id, {
        name: trimmedName,
        description: groupDesc.trim(),
        member_agent_ids: groupMemberIds,
      });
      onGroupSaved?.(saved);
      setSessionSettingsOpen(false);
    } catch (err) {
      setGroupError((err as Error).message);
    } finally {
      setGroupBusy(false);
    }
  };

  const handleDeleteGroupFromSettings = async () => {
    if (!group || groupBusy) return;
    const confirmed = await confirmDialog({
      title: t('groupDelete'),
      description: t('groupDeleteConfirm', { name: group.name }),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setGroupBusy(true);
    setGroupError('');
    try {
      await api.deleteChatGroup(team.id, group.id);
      onGroupDeleted?.(group);
      setSessionSettingsOpen(false);
    } catch (err) {
      setGroupError((err as Error).message);
    } finally {
      setGroupBusy(false);
    }
  };

  const sessionSettingsAgents = useMemo(() => {
    if (dmAgent) return [dmAgent];
    if (group) return groupMemberAgents;
    return projectAgents;
  }, [dmAgent, group, groupMemberAgents, projectAgents]);

  const getAgentActiveRuntimeSessionId = (agent: Agent): string => {
    if (dmAgent) {
      return dmSession ? dmSession.runtime_session_id || '' : agent.session_id || '';
    }
    if (group) {
      return groupSession ? groupSession.agent_sessions?.[agent.id] || '' : agent.session_id || '';
    }
    return agent.session_id || '';
  };

  const handleResetChannelAgentSession = async (agent: Agent) => {
    if (resettingAgentId) return;
    setResettingAgentId(agent.id);
    setSessionResetError('');
    try {
      if (dmAgent) {
        if (dmSession) {
          await api.resetDMSession(team.id, dmSession.id);
        } else {
          await api.updateAgent(team.id, agent.id, { session_id: '' });
        }
      } else if (group) {
        if (groupSession) {
          await api.resetGroupSessionAgent(team.id, groupSession.id, agent.id);
        } else {
          await api.updateAgent(team.id, agent.id, { session_id: '' });
        }
      } else {
        await api.updateAgent(team.id, agent.id, { session_id: '' });
      }
      onRefresh();
    } catch (err) {
      setSessionResetError((err as Error).message);
    } finally {
      setResettingAgentId(null);
    }
  };

  // Reset transient conversation state when switching between chatroom and DMs.
  useEffect(() => {
    setSearchQuery('');
    setSearchKind('all');
    setFilteredMessages(null);
    setReplyTo(null);
    setError('');
    setBody('');
    setTitle('');
    setShowTitleInput(false);
    setAttachedFileIds([]);
    setShowVaultPicker(false);
    setTargetType('team');
    setSelectedAgents([]);
    setMentionedAgentIds([]);
    setForceApproval(false);
    setApproverScope('');
    setComposerMenuOpen(false);
    setComposerMenuView('root');
    setMemberPickerOpen(false);
    setMentionQuery(null);
    setSessionSettingsOpen(false);
    setSessionResetError('');
  }, [team.id, dmAgent?.id, dmSession?.id, group?.id, groupSession?.id]);

  useEffect(() => {
    if (!activeProjectKey || isGroup || isDm) return;
    setSelectedAgents((prev) => prev.filter((id) => agentById.get(id)?.project === activeProjectKey));
    setMentionedAgentIds((prev) =>
      prev.filter((id) => agentById.get(id)?.project === activeProjectKey),
    );
  }, [activeProjectKey, agentById, isGroup, isDm]);

  // Chronological order (oldest -> newest) for chatroom feel
  const chronologicalMessages = useMemo(() => {
    const src = channelFilteredMessages !== null ? channelFilteredMessages : channelMessages;
    return [...src].sort((a, b) => a.seq - b.seq);
  }, [channelFilteredMessages, channelMessages]);

  const activeRuns = useMemo(
    () =>
      runs.filter((r) => {
        if (r.status !== 'running') return false;
        if (r.channel_type) {
          if (activeProjectKey && r.project !== activeProjectKey) return false;
          if (dmAgent) {
            if (r.channel_type !== 'dm' || r.agent_id !== dmAgent.id) return false;
            if (dmSession) return !r.dm_session_id || r.dm_session_id === dmSession.id;
            return !r.dm_session_id;
          }
          if (group) {
            if (r.channel_type !== 'group' || r.group_id !== group.id) return false;
            if (groupSession) return !r.group_session_id || r.group_session_id === groupSession.id;
            return !r.group_session_id;
          }
          return r.channel_type === 'room';
        }
        if (r.message_id) {
          const triggerMsg = messageById.get(r.message_id);
          if (!triggerMsg) return false;
          if (activeProjectKey && triggerMsg.project !== activeProjectKey) return false;
          if (group) {
            const matchesGroupSession = groupSession
              ? triggerMsg.group_session_id === groupSession.id
              : !triggerMsg.group_session_id;
            return triggerMsg.group_id === group.id && matchesGroupSession;
          }
          if (dmAgent) {
            const matchesSession = dmSession
              ? triggerMsg.dm_session_id === dmSession.id
              : !triggerMsg.dm_session_id;
            return (
              !triggerMsg.group_id &&
              r.agent_id === dmAgent.id &&
              matchesSession &&
              (dmMessageIds.has(triggerMsg.id) || isDirectHumanAgentMessage(triggerMsg, dmAgent.id))
            );
          }
          return (
            !triggerMsg.group_id &&
            (triggerMsg.sender_type === 'system' ||
              !(
                triggerMsg.target_type === 'human' ||
                (triggerMsg.sender_type === 'human' && triggerMsg.target_type === 'agent')
              ))
          );
        }
        if (dmAgent) return r.agent_id === dmAgent.id;
        if (group) return group.member_agent_ids.includes(r.agent_id);
        return true;
      }),
    [runs, dmAgent, dmSession, group, groupSession, activeProjectKey, messageById, dmMessageIds],
  );

  const triggerLoadOlder = () => {
    if (!onLoadOlder || !hasMoreMessages || loadingOlderMessages || channelFilteredMessages !== null) return;
    const el = scrollContainerRef.current;
    if (el) {
      pendingScrollRestoreRef.current = el.scrollHeight;
    }
    void onLoadOlder();
  };

  // Preserve scroll position when older messages are prepended; auto-scroll only on team switch or newer seq
  useEffect(() => {
    const el = scrollContainerRef.current;
    if (pendingScrollRestoreRef.current !== null && el) {
      const prevHeight = pendingScrollRestoreRef.current;
      pendingScrollRestoreRef.current = null;
      const diff = el.scrollHeight - prevHeight;
      if (diff > 0) {
        el.scrollTop += diff;
      }
      return;
    }

    const latestSeq =
      chronologicalMessages.length > 0
        ? chronologicalMessages[chronologicalMessages.length - 1].seq
        : 0;
    const switchedChannel = lastChannelKeyRef.current !== channelKey;
    const hasNewerMessage = latestSeq > lastMaxSeqRef.current;

    if (switchedChannel) {
      lastChannelKeyRef.current = channelKey;
      lastMaxSeqRef.current = latestSeq;
      bottomRef.current?.scrollIntoView({ behavior: 'auto' });
    } else if (hasNewerMessage || activeRuns.length > 0) {
      lastMaxSeqRef.current = Math.max(lastMaxSeqRef.current, latestSeq);
      bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
    }
  }, [chronologicalMessages, activeRuns.length, channelKey]);

  const isComposingRef = useRef(false);

  const resizeComposerTextarea = () => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  };

  // Auto-resize composer textarea (skip during active IME composition to avoid
  // triggering synchronous reflows that can detach Windows WebView2 IME popups).
  useEffect(() => {
    if (isComposingRef.current) return;
    resizeComposerTextarea();
  }, [body]);

  const toggleAgentSelection = (id: string) => {
    if (isDm) return;
    setTargetType('agent');
    setSelectedAgents((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const addAgentMention = (agent: Agent) => {
    setBody((prev) => appendMention(prev, agent.name));
    setMentionedAgentIds((prev) => (prev.includes(agent.id) ? prev : [...prev, agent.id]));
    setMentionQuery(null);
    if (!isDm && !isGroup) {
      setTargetType('team');
      setSelectedAgents([]);
    }
    textareaRef.current?.focus();
  };

  const quickTargetAgent = (agent: Agent) => {
    if (!isDm) addAgentMention(agent);
    textareaRef.current?.focus();
  };

  const handleBodyChange = (val: string) => {
    setBody(val);
    setMentionedAgentIds((prev) =>
      prev.filter((id) => {
        const agent = agentById.get(id);
        return Boolean(agent && hasMention(val, agent.name));
      }),
    );
    // Start at the beginning or after a non-word character, so email-like text
    // does not open the picker while Chinese/punctuation before @ still does.
    const match = val.match(/(^|[^\w@])@([^\s@]*)$/);
    if (match) {
      setMentionQuery(match[2].toLowerCase());
    } else {
      setMentionQuery(null);
    }
  };

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    const query = mentionQuery.trim();
    const list: { id: string; label: string; sub: string; isTeam?: boolean; agent?: Agent }[] = [];
    if (!isDm && ('team'.includes(query) || 'all'.includes(query) || query === '')) {
      list.push({
        id: '__team__',
        label: '@team',
        sub: isGroup
          ? isZh
            ? '群内广播'
            : 'Broadcast to group'
          : isZh
            ? '项目广播'
            : 'Broadcast to project',
        isTeam: true,
      });
    }
    const pool = isDm && dmAgent ? [dmAgent] : isGroup ? groupMemberAgents : projectAgents;
    const ranked = pool
      .map((agent) => {
        const roleLabel =
          agent.role in ROLE_PRESETS ? t(`role_${agent.role}` as TranslationKey) : agent.role;
        const nameScore = fuzzyScore(agent.name, query);
        const roleLabelScore = fuzzyScore(roleLabel, query);
        const roleScore = fuzzyScore(agent.role, query);
        const score =
          nameScore >= 0
            ? nameScore
            : roleLabelScore >= 0
              ? 10 + roleLabelScore
              : roleScore >= 0
                ? 20 + roleScore
                : -1;
        return { agent, roleLabel, score };
      })
      .filter((entry) => entry.score >= 0)
      .sort((a, b) => a.score - b.score || a.agent.name.localeCompare(b.agent.name))
      .slice(0, 6);
    for (const { agent, roleLabel } of ranked) {
      list.push({
        id: agent.id,
        label: `@${agent.name}`,
        sub: `${roleLabel || agent.role} · ${
          agent.runtime_type && agent.runtime_type !== 'external' ? agent.runtime_type : 'MCP'
        }`,
        agent,
      });
    }
    return list.slice(0, 6);
  }, [
    mentionQuery,
    t,
    isZh,
    isDm,
    dmAgent,
    isGroup,
    groupMemberAgents,
    projectAgents,
  ]);

  useEffect(() => {
    setActiveMentionIndex(0);
  }, [mentionQuery, mentionCandidates.length]);

  const applyMention = (cand: (typeof mentionCandidates)[number]) => {
    const nextBody = body.replace(/(^|[^\w@])@([^\s@]*)$/, (_match, prefix: string) => {
      return `${prefix}${cand.label} `;
    });
    setBody(nextBody);
    setMentionQuery(null);
    setActiveMentionIndex(0);
    if (!isDm) {
      if (cand.agent) {
        const agentId = cand.agent.id;
        setMentionedAgentIds((prev) => (prev.includes(agentId) ? prev : [...prev, agentId]));
      }
      if (!isGroup) {
        setTargetType('team');
        setSelectedAgents([]);
      }
    }
    textareaRef.current?.focus();
  };

  const handleSend = async () => {
    if (!body.trim() || sending) return;
    if (!isDm && !isGroup && targetType === 'agent' && selectedAgents.length === 0) {
      setError(isZh ? '请至少选择一个目标 Agent' : 'Please select at least one target agent');
      return;
    }
    const effectiveTargetType = isDm
      ? 'agent'
      : isGroup
        ? 'group'
        : targetType;
    const effectiveAgentIds = isDm && dmAgent ? [dmAgent.id] : selectedAgents;
    const mentionableAgentIds = new Set(
      (isGroup ? groupMemberAgents : projectAgents).map((agent) => agent.id),
    );
    const currentMentionAgentIds = mentionedAgentIds.filter((id) => {
      const agent = agentById.get(id);
      return mentionableAgentIds.has(id) && Boolean(agent && hasMention(body, agent.name));
    });
    const currentBroadcastMention = hasBroadcastMention(body);
    const metadata =
      effectiveTargetType === 'team' || effectiveTargetType === 'group'
        ? {
            delivery_policy: currentBroadcastMention
              ? 'all'
              : currentMentionAgentIds.length > 0
                ? 'mentioned'
                : 'none',
            mention_agent_ids:
              currentBroadcastMention || currentMentionAgentIds.length === 0
                ? []
                : currentMentionAgentIds,
          }
        : undefined;
    setSending(true);
    setError('');
    try {
      await api.sendMessage(team.id, {
        target_type: effectiveTargetType,
        target_agent_ids: effectiveTargetType === 'agent' ? effectiveAgentIds : undefined,
        target_role: effectiveTargetType === 'role' ? targetRole : undefined,
        group_id: isGroup && group ? group.id : undefined,
        group_session_id: isGroup && groupSession ? groupSession.id : undefined,
        dm_session_id: isDm && dmSession ? dmSession.id : undefined,
        project: activeProject?.key,
        kind,
        title: isDm ? '' : title.trim(),
        body: body.trim(),
        metadata,
        file_ids: attachedFileIds.length > 0 ? attachedFileIds : undefined,
        parent_id: replyTo?.id || undefined,
        force_approval: forceApproval || undefined,
        approver_scope: forceApproval && approverScope ? approverScope : undefined,
      });
      setTitle('');
      setBody('');
      setReplyTo(null);
      setAttachedFileIds([]);
      setForceApproval(false);
      setApproverScope('');
      setMentionQuery(null);
      setMentionedAgentIds([]);
      onRefresh();
      // Sending a targeted message from the chatroom moves the conversation to
      // that member's private channel instead of leaving it invisible here.
      if (!isDm && !isGroup && effectiveTargetType === 'agent' && effectiveAgentIds.length === 1) {
        onOpenDm?.(effectiveAgentIds[0]);
      }
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSending(false);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Escape' && mentionQuery !== null) {
      setMentionQuery(null);
      return;
    }
    if (
      !e.nativeEvent.isComposing &&
      mentionQuery !== null &&
      mentionCandidates.length > 0 &&
      (e.key === 'ArrowDown' || e.key === 'ArrowUp')
    ) {
      e.preventDefault();
      const direction = e.key === 'ArrowDown' ? 1 : -1;
      setActiveMentionIndex((prev) =>
        (prev + direction + mentionCandidates.length) % mentionCandidates.length,
      );
      return;
    }
    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      if (mentionQuery !== null && mentionCandidates.length > 0 && !e.shiftKey) {
        e.preventDefault();
        applyMention(mentionCandidates[activeMentionIndex] || mentionCandidates[0]);
        return;
      }
      const shouldSend =
        sendShortcut === 'ctrl_enter' ? e.ctrlKey || e.metaKey : !e.shiftKey;
      if (shouldSend) {
        e.preventDefault();
        handleSend();
      }
    }
  };

  const handleUploadFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setUploading(true);
    setError('');
    try {
      const uploaded = await api.uploadFile(team.id, file, '');
      setAttachedFileIds((prev) => (prev.includes(uploaded.id) ? prev : [...prev, uploaded.id]));
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = '';
    }
  };

  const handleSaveEdit = async (msgId: string) => {
    if (!editBody.trim()) return;
    setSavingEdit(true);
    setError('');
    try {
      await api.updateMessage(team.id, msgId, {
        title: editTitle.trim(),
        body: editBody.trim(),
        requeue: editRequeue || undefined,
      });
      setEditingMsgId(null);
      setEditRequeue(false);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSavingEdit(false);
    }
  };

  const handleDeleteMsg = async (msg: Message) => {
    const label = msg.title || msg.body.slice(0, 24) || t('untitledMessage');
    const confirmed = await confirmDialog({
      title: t('deleteMessage'),
      description: t('confirmDeleteMsg', { seq: msg.seq, title: label }),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setDeletingMsgId(msg.id);
    setError('');
    try {
      await api.deleteMessage(team.id, msg.id);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setDeletingMsgId(null);
    }
  };

  const handleCreateFeedback = async (msgId: string) => {
    if (!fbContent.trim()) return;
    setError('');
    try {
      await api.createFeedback(team.id, {
        message_id: msgId,
        kind: fbKind,
        content: fbContent.trim(),
      });
      setFbContent('');
      setOpenFeedbackMsgId(null);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleCancelRun = async (runId: string) => {
    try {
      await api.cancelAgentRun(team.id, runId);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const formatRoleLabel = (role?: string) => {
    if (!role) return '';
    if (role in ROLE_PRESETS) {
      return t(`role_${role}` as TranslationKey);
    }
    return role;
  };

  const memberQueryNormalized = memberQuery.trim().toLowerCase();
  const memberMatches = memberQueryNormalized
    ? projectAgents.filter(
        (a) =>
          a.name.toLowerCase().includes(memberQueryNormalized) ||
          a.role.toLowerCase().includes(memberQueryNormalized) ||
          formatRoleLabel(a.role).toLowerCase().includes(memberQueryNormalized),
      )
    : projectAgents;

  const formatKindLabel = (k?: string) => {
    if (!k) return '';
    const key = `kind_${k}` as TranslationKey;
    const translated = t(key);
    return translated === key ? k : translated;
  };

  const closeComposerMenu = () => {
    setComposerMenuOpen(false);
    setComposerMenuView('root');
  };

  const targetTypeLabel =
    targetType === 'team'
      ? isZh
        ? '全项目'
        : 'Project'
      : targetType === 'agent'
        ? isZh
          ? '指定成员'
          : 'Members'
        : isZh
          ? '按角色'
          : 'Role';
  const selectedTargetNames = selectedAgents
    .map((id) => agentById.get(id)?.name)
    .filter((name): name is string => Boolean(name));
  const customTargetSummary =
    targetType === 'agent'
      ? `${isZh ? '成员' : 'Members'}: ${
          selectedTargetNames.length > 0
            ? selectedTargetNames.join(', ')
            : isZh
              ? '未选择'
              : 'None'
        }`
      : `${isZh ? '角色' : 'Role'}: ${formatRoleLabel(targetRole)}`;
  const showCustomTargetSummary = !isGroup && targetType !== 'team';
  const showHiddenTitleSummary = Boolean(title.trim()) && !showTitleInput;
  const kindMenuOptions: MobileSelectOption[] = [
    { value: 'task', label: t('kind_task') },
    { value: 'handoff', label: t('kind_handoff') },
    { value: 'doc_sync', label: t('kind_doc_sync') },
    { value: 'question', label: t('kind_question') },
    { value: 'update', label: t('kind_update') },
  ];

  const renderDeliveryChip = (d: Delivery) => {
    const info = DELIVERY_CLS[d.status] || {
      key: 'del_pending' as TranslationKey,
      cls: 'bg-slate-100 text-slate-600 border-transparent dark:bg-slate-800 dark:text-slate-300 dark:border-transparent',
    };
    const statusText = t(info.key);
    return (
      <span
        key={d.id}
        title={d.ack_note ? `${d.recipient_name || d.recipient_agent_id}: ${d.ack_note}` : `${d.recipient_name || d.recipient_agent_id} · ${statusText}`}
        className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-medium ${info.cls}`}
      >
        {d.status === 'acked' ? (
          <CheckCheck className="h-2.5 w-2.5" />
        ) : d.status === 'awaiting_approval' ? (
          <Clock className="h-2.5 w-2.5" />
        ) : (
          <AlertCircle className="h-2.5 w-2.5" />
        )}
        <span>{d.recipient_name || d.recipient_agent_id}</span>
        <span className="opacity-75">· {statusText}</span>
      </span>
    );
  };

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden rounded-2xl bg-white dark:bg-slate-900">
      {/* Top Chatroom Channel Bar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2.5 bg-white px-3 py-2.5 sm:px-5 sm:py-3 dark:bg-slate-900">
        {group ? (
          /* Group chat identity */
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-indigo-600 text-white dark:bg-indigo-500">
              <Users className="h-4 w-4" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5">
                <span className="truncate text-sm font-semibold text-slate-800 dark:text-slate-100">
                  {group.name}
                </span>
                {groupSessionCount > 1 && groupSessionLabel && (
                  <span className="max-w-[140px] truncate rounded bg-slate-100 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                    {groupSessionLabel}
                  </span>
                )}
                {onCreateGroupSession && (
                  <button
                    type="button"
                    onClick={() => onCreateGroupSession(group.id)}
                    title={t('groupNewSession')}
                    aria-label={t('groupNewSession')}
                    className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-slate-400 transition hover:bg-slate-100 hover:text-indigo-600 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                  >
                    <MessageSquarePlus className="h-3.5 w-3.5" />
                  </button>
                )}
                <span className="rounded bg-indigo-50 px-1.5 py-0.2 text-[10px] font-medium text-indigo-600 dark:bg-indigo-950/60 dark:text-indigo-300">
                  {t('groupTag')}
                </span>
              </div>
              <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-slate-400 dark:text-slate-500">
                <span>{t('groupMemberCount', { n: group.member_agent_ids.length })}</span>
                {group.description && (
                  <>
                    <span>·</span>
                    <span className="truncate">{group.description}</span>
                  </>
                )}
                {groupMemberAgents.length > 0 && (
                  <span className="ml-1 hidden items-center -space-x-1.5 sm:flex">
                    {groupMemberAgents.slice(0, 6).map((agent) => (
                      <span
                        key={agent.id}
                        title={agent.name}
                        className="inline-flex rounded-full ring-2 ring-white dark:ring-slate-900"
                      >
                        <EntityAvatar
                          id={agent.id}
                          name={agent.name}
                          role={agent.role}
                          online={agent.online}
                          size="xs"
                        />
                      </span>
                    ))}
                  </span>
                )}
              </div>
            </div>
          </div>
        ) : dmAgent ? (
          /* Direct message channel identity */
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <EntityAvatar
              id={dmAgent.id}
              name={dmAgent.name}
              role={dmAgent.role}
              online={dmAgent.online}
              size="sm"
            />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5">
                <span className="truncate text-sm font-semibold text-slate-800 dark:text-slate-100">
                  {dmAgent.name}
                </span>
                {dmSessionCount > 1 && dmSessionLabel && (
                  <span className="max-w-[140px] truncate rounded bg-slate-100 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                    {dmSessionLabel}
                  </span>
                )}
                {onCreateDmSession && (
                  <button
                    type="button"
                    onClick={() => onCreateDmSession(dmAgent.id)}
                    title={t('dmNewSession')}
                    aria-label={t('dmNewSession')}
                    className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-slate-400 transition hover:bg-slate-100 hover:text-indigo-600 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                  >
                    <MessageSquarePlus className="h-3.5 w-3.5" />
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => {
                    const availableModes: Array<'chat' | 'acp' | 'terminal'> = ['chat'];
                    if (dmAcpChatAvailable) availableModes.push('acp');
                    if (dmTerminalAvailable) availableModes.push('terminal');
                    if (availableModes.length <= 1) return;
                    const idx = availableModes.indexOf(dmMode);
                    setDmMode(availableModes[(idx + 1) % availableModes.length]);
                  }}
                  disabled={!dmAcpChatAvailable && !dmTerminalAvailable}
                  title={
                    dmMode === 'acp'
                      ? isZh
                        ? 'ACP 交互模式'
                        : 'ACP Chat'
                      : dmMode === 'terminal'
                        ? t('dmModeTerminal')
                        : t('dmModeChat')
                  }
                  className="inline-flex shrink-0 items-center gap-1 rounded-md bg-slate-100 px-1.5 py-1 text-[10px] font-medium text-slate-600 transition hover:bg-slate-200 disabled:opacity-50 sm:hidden dark:bg-slate-800 dark:text-slate-300"
                >
                  {dmMode === 'terminal' ? (
                    <SquareTerminal className="h-3 w-3" />
                  ) : dmMode === 'acp' ? (
                    <Sparkles className="h-3 w-3 text-indigo-500" />
                  ) : (
                    <MessageSquare className="h-3 w-3" />
                  )}
                  {dmMode === 'terminal'
                    ? t('dmModeTerminal')
                    : dmMode === 'acp'
                      ? isZh
                        ? 'ACP 交互'
                        : 'ACP Chat'
                      : t('dmModeChat')}
                </button>
                <div className="hidden sm:block">
                  <PopupSelect
                    value={dmMode}
                    options={[
                      { value: 'chat', label: t('dmModeChat') },
                      ...(dmAcpChatAvailable
                        ? [
                            {
                              value: 'acp',
                              label: isZh ? 'ACP 交互' : 'ACP Chat',
                            },
                          ]
                        : []),
                      {
                        value: 'terminal',
                        label: `${t('dmModeTerminal')}${
                          !dmTerminalAvailable ? (isZh ? '（不可用）' : ' (unavailable)') : ''
                        }`,
                        disabled: !dmTerminalAvailable,
                      },
                    ]}
                    onChange={(next) => setDmMode(next as 'chat' | 'acp' | 'terminal')}
                    ariaLabel={isZh ? '私聊模式' : 'Private chat mode'}
                    title={
                      !dmTerminalAvailable && !dmAcpChatAvailable
                        ? t('dmModeTerminalUnavailable')
                        : t('dmModeChat')
                    }
                    className="rounded-md border border-transparent bg-slate-100 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 hover:bg-slate-200 dark:border-transparent dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                  />
                </div>
                <span className="hidden shrink-0 rounded bg-indigo-50 px-1.5 py-0.2 text-[10px] font-medium text-indigo-600 sm:inline dark:bg-indigo-950/60 dark:text-indigo-300">
                  {t('dmPrivateTag')}
                </span>
              </div>
              <div className="flex items-center gap-1.5 text-[11px] text-slate-400 dark:text-slate-500">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    dmAgent.online ? 'bg-emerald-500' : 'bg-slate-300 dark:bg-slate-600'
                  }`}
                />
                <span>{dmAgent.online ? (isZh ? '在线' : 'Online') : isZh ? '离线' : 'Offline'}</span>
                <span>·</span>
                <span>{formatRoleLabel(dmAgent.role) || dmAgent.role}</span>
                <span className="hidden sm:inline">·</span>
                <span className="hidden truncate sm:inline">{t('dmVisibilityHint')}</span>
              </div>
            </div>
          </div>
        ) : (
          /* Online / Click-to-mention Agent Strip */
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="inline-flex items-center gap-1 text-[11px] font-semibold text-slate-500 dark:text-slate-400">
              <Users className="h-3.5 w-3.5" />
              {isZh ? '成员' : 'Members'}
              <span
                title={
                  isZh
                    ? `在线 ${agents.filter((a) => a.online).length} / 共 ${agents.length} 人`
                    : `${agents.filter((a) => a.online).length} online / ${agents.length} total`
                }
                className="font-mono text-[10px] font-medium text-emerald-600 md:hidden dark:text-emerald-400"
              >
                {agents.filter((a) => a.online).length}/{agents.length}
              </span>
            </span>
            <div className="hidden flex-wrap items-center gap-1.5 md:flex">
              {agents.map((a) => {
                const isSelected = targetType === 'agent' && selectedAgents.includes(a.id);
                return (
                  <button
                    key={a.id}
                    type="button"
                    onClick={() => quickTargetAgent(a)}
                    title={
                      isZh
                        ? `点击 @${a.name}（${a.online ? '在线' : '离线'}）`
                        : `Click to mention @${a.name} (${a.online ? 'Online' : 'Offline'})`
                    }
                    className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] transition ${
                      isSelected
                        ? 'bg-indigo-600 font-semibold text-white dark:bg-indigo-500'
                        : 'bg-slate-100 text-slate-600 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700'
                    }`}
                  >
                    <span
                      className={`h-1.5 w-1.5 rounded-full ${
                        a.online ? 'bg-emerald-500' : 'bg-slate-300 dark:bg-slate-600'
                      }`}
                    />
                    <span>{a.name}</span>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* Compact Search & Filter */}
        {!terminalMode && (
        <div className="flex w-full items-center justify-end gap-1.5 lg:w-auto">
          {!acpChatMode && (
            <>
              <div className="relative min-w-0 flex-1 lg:flex-none">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
                <input
                  type="text"
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  placeholder={
                    group
                      ? isZh
                        ? '搜索群消息...'
                        : 'Search this group...'
                      : dmAgent
                        ? isZh
                          ? '搜索私聊...'
                          : 'Search this chat...'
                        : isZh
                          ? '搜索消息...'
                          : 'Search chat...'
                  }
                  className="h-7 w-full rounded-lg border border-transparent bg-white pl-7 pr-7 text-xs text-slate-700 outline-none focus:border-transparent lg:h-8 lg:w-48 dark:border-transparent dark:bg-slate-800 dark:text-slate-200"
                />
                {searchQuery && (
                  <button
                    type="button"
                    onClick={() => setSearchQuery('')}
                    className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-slate-600"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
              <IconSelect
                size="md"
                variant="surface"
                placement="down"
                align="right"
                value={searchKind}
                onChange={setSearchKind}
                label={isZh ? '消息类型筛选' : 'Filter by kind'}
                icon={ListFilter}
                active={searchKind !== 'all'}
                options={[
                  { value: 'all', label: isZh ? '全部类型' : 'All kinds' },
                  { value: 'task', label: t('kind_task') },
                  { value: 'handoff', label: t('kind_handoff') },
                  { value: 'doc_sync', label: t('kind_doc_sync') },
                  { value: 'question', label: t('kind_question') },
                  { value: 'update', label: t('kind_update') },
                ]}
              />
            </>
          )}
          <button
            type="button"
            onClick={openChatSettings}
            title={group ? t('groupEditTitle') : t('sessionSettingsTitle')}
            aria-label={group ? t('groupEditTitle') : t('sessionSettingsTitle')}
            className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-white text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 lg:h-8 lg:w-8 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-slate-100"
          >
            <Settings className="h-3.5 w-3.5" />
          </button>

        </div>
        )}
      </div>

      {terminalMode && dmAgent ? (
        <div className="flex min-h-0 flex-1 flex-col bg-slate-50 p-3 dark:bg-slate-950">
          <TerminalPanel
            team={team}
            agents={[dmAgent]}
            selectedAgentId={dmAgent.id}
            onSelectAgent={() => undefined}
            hideAgentSelector
          />
        </div>
      ) : acpChatMode && dmAgent ? (
        <ACPChatPanel
          team={team}
          agent={dmAgent}
          dmSession={dmSession}
          messages={messages}
          runs={runs}
          liveLogs={liveLogs}
          pendingPermissions={acpPermissions}
          acpState={effectiveAcpState}
          onAcpStateChange={(next) => setAcpState(next)}
          onRefreshAcpState={() => setAcpStateRefreshSeq((n) => n + 1)}
          onRefresh={onRefresh}
        />
      ) : (
        <>
      {/* Scrollable Chatroom Message Stream */}
      <div
        ref={scrollContainerRef}
        onScroll={(e) => {
          if (e.currentTarget.scrollTop < 64) {
            triggerLoadOlder();
          }
        }}
        className="flex-1 space-y-5 overflow-x-hidden overflow-y-auto overscroll-contain bg-slate-50 px-3 py-4 sm:px-5 sm:py-5 dark:bg-slate-950"
      >
        {channelFilteredMessages === null && chronologicalMessages.length > 0 && (
          <div className="flex justify-center pb-1">
            {loadingOlderMessages ? (
              <span className="inline-flex items-center gap-1.5 rounded-full border border-transparent bg-white px-3 py-1 text-[11px] text-slate-500 dark:border-transparent dark:bg-slate-900 dark:text-slate-400">
                <Loader2 className="h-3 w-3 animate-spin" />
                {isZh ? '正在加载更早消息...' : 'Loading older messages...'}
              </span>
            ) : hasMoreMessages ? (
              <button
                type="button"
                onClick={triggerLoadOlder}
                className="inline-flex items-center gap-1 rounded-full border border-transparent bg-white px-3 py-1 text-[11px] font-medium text-indigo-600 transition hover:bg-indigo-50 dark:border-transparent dark:bg-slate-900 dark:text-indigo-400 dark:hover:bg-indigo-950/50"
              >
                <ChevronUp className="h-3 w-3" />
                {isZh ? '加载更早消息' : 'Load older messages'}
              </button>
            ) : (
              <span className="text-[10px] text-slate-400 dark:text-slate-500">
                {isZh ? '已加载全部历史消息' : 'Beginning of conversation'}
              </span>
            )}
          </div>
        )}

        {searching && (
          <div className="flex items-center justify-center gap-1.5 py-2 text-xs text-slate-400">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {isZh ? '搜索中...' : 'Searching...'}
          </div>
        )}

        {chronologicalMessages.length === 0 && activeRuns.length === 0 && (
          <div className="flex h-full flex-col items-center justify-center text-center text-xs text-slate-400 dark:text-slate-500">
            {group ? (
              <>
                <Users className="mb-2 h-8 w-8 opacity-40" />
                <p className="font-medium text-slate-600 dark:text-slate-300">
                  {t('groupEmptyTitle')}
                </p>
                <p className="mt-1 max-w-xs">{t('groupEmptyHint')}</p>
              </>
            ) : dmAgent ? (
              <>
                <EntityAvatar
                  id={dmAgent.id}
                  name={dmAgent.name}
                  role={dmAgent.role}
                  online={dmAgent.online}
                  size="md"
                />
                <p className="mt-3 font-medium text-slate-600 dark:text-slate-300">
                  {t('dmEmptyTitle')}
                </p>
                <p className="mt-1 max-w-xs">
                  {t('dmEmptyHint', { name: dmAgent.name })}
                </p>
                {hasMoreMessages && (
                  <button
                    type="button"
                    onClick={triggerLoadOlder}
                    disabled={loadingOlderMessages}
                    className="mt-3 inline-flex items-center gap-1 rounded-full bg-white px-3 py-1 text-[11px] font-medium text-indigo-600 transition hover:bg-indigo-50 disabled:opacity-50 dark:bg-slate-900 dark:text-indigo-400 dark:hover:bg-indigo-950/50"
                  >
                    {loadingOlderMessages ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <ChevronUp className="h-3 w-3" />
                    )}
                    {isZh ? '加载更早的私聊消息' : 'Load older messages'}
                  </button>
                )}
              </>
            ) : (
              <>
                <Bot className="mb-2 h-8 w-8 opacity-40" />
                <p>
                  {isZh
                    ? '还没有协作消息，在下方输入框发一条消息唤醒团队吧。'
                    : 'No messages yet. Send a message below to start collaborating.'}
                </p>
              </>
            )}
          </div>
        )}

        {chronologicalMessages.map((msg) => {
          const isHuman = msg.sender_type === 'human';
          const isSystem = msg.sender_type === 'system';
          const senderAgent = !isHuman && !isSystem ? agentById.get(msg.sender_id) : undefined;
          const parentMsg = msg.parent_id ? messageById.get(msg.parent_id) : undefined;
          const isEditing = editingMsgId === msg.id;

          // System Notice: centered compact pill
          if (isSystem) {
            const isDeletedApproval =
              msg.kind === 'approval_notice' && msg.metadata?.decision === 'deleted';
            if (isDeletedApproval) {
              const targetMatch = /^Approval request for (.+) was deleted$/.exec(msg.title || '');
              const targetName = targetMatch?.[1]?.trim();
              const shortLabel = isZh
                ? targetName
                  ? `已删除发给 ${targetName} 的审批`
                  : '已删除审批'
                : targetName
                  ? `Deleted approval for ${targetName}`
                  : 'Approval deleted';
              const detailTip = (msg.body || msg.title || shortLabel).replace(/\*\*/g, '');
              return (
                <div key={msg.id} className="flex justify-center py-0.5">
                  <span
                    title={detailTip}
                    className="inline-flex max-w-full items-center gap-1.5 rounded-full bg-slate-100/90 px-3 py-1 text-[11px] text-slate-500 dark:bg-slate-800/80 dark:text-slate-400"
                  >
                    <Trash2 className="h-3 w-3 shrink-0 text-slate-400" />
                    <span className="truncate">{shortLabel}</span>
                  </span>
                </div>
              );
            }
            return (
              <div key={msg.id} className="flex justify-center">
                <div className="max-w-xl rounded-xl border border-transparent bg-white/80 px-3.5 py-2 text-center text-[11px] text-slate-600 dark:border-transparent dark:bg-slate-900/80 dark:text-slate-400">
                  <div className="flex items-center justify-center gap-1.5 font-medium text-slate-700 dark:text-slate-300">
                    <Cpu className="h-3 w-3 text-slate-400" />
                    <span>{msg.title || formatKindLabel(msg.kind)}</span>
                  </div>
                  {msg.body && (
                    <div className="mt-1 text-left">
                      <MarkdownBody content={msg.body} />
                    </div>
                  )}
                </div>
              </div>
            );
          }

          return (
            <div
              key={msg.id}
              className={`group flex items-start gap-2.5 ${isHuman ? 'flex-row-reverse' : 'flex-row'}`}
            >
              {/* Avatar */}
              <EntityAvatar
                id={msg.sender_id}
                name={msg.sender_name}
                human={isHuman}
                role={senderAgent?.role ?? msg.sender_role}
                online={senderAgent?.online}
                size="sm"
                className="mt-0.5"
              />

              {/* Bubble Column */}
              <div
                className={`flex min-w-0 max-w-[min(88%,calc(100%_-_2.625rem))] flex-col sm:max-w-[min(80%,calc(100%_-_2.625rem))] ${
                  isHuman ? 'items-end' : 'items-start'
                }`}
              >
                {/* Sender Meta Header */}
                <div
                  className={`mb-1 flex flex-wrap items-center gap-1.5 text-[11px] text-slate-500 dark:text-slate-400 ${
                    isHuman ? 'flex-row-reverse' : 'flex-row'
                  }`}
                >
                  <span className="font-semibold text-slate-800 dark:text-slate-200">
                    {msg.sender_name}
                  </span>
                  {msg.sender_role && !isHuman && (
                    <span className="inline-flex items-center gap-1 rounded bg-slate-200/70 px-1.5 py-0.2 text-[10px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                      <RoleIcon role={msg.sender_role} className="h-2.5 w-2.5" strokeWidth={2.1} />
                      {formatRoleLabel(msg.sender_role)}
                    </span>
                  )}
                  {msg.project && (
                    <span className="rounded bg-emerald-50 px-1.5 py-0.2 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300">
                      {projectNameByKey.get(msg.project) || msg.project}
                    </span>
                  )}
                  <span className="text-[10px] opacity-65">
                    {new Date(msg.created_at).toLocaleTimeString([], {
                      hour: '2-digit',
                      minute: '2-digit',
                    })}
                  </span>
                  {msg.edited_at && (
                    <span className="text-[10px] italic opacity-60">
                      ({isZh ? '已编辑' : 'edited'})
                    </span>
                  )}
                </div>

                {/* Message Bubble */}
                <div
                  className={`w-full rounded-2xl px-4 py-2.5 text-[13.5px] ${
                    isHuman
                      ? 'rounded-tr-sm bg-slate-200 text-slate-900 dark:bg-slate-700 dark:text-slate-50'
                      : 'rounded-tl-sm bg-white text-slate-800 dark:bg-slate-900 dark:text-slate-100'
                  }`}
                >
                  {/* Quoted Parent Message */}
                  {parentMsg && (
                    <div
                      className="mb-2 rounded-lg border-l-2 border-indigo-500 bg-slate-100/70 px-2.5 py-1 text-[11px] text-slate-500 dark:bg-slate-800/70 dark:text-slate-400"
                    >
                      <span className="font-semibold">{parentMsg.sender_name}</span>:{' '}
                      <span className="line-clamp-1">{parentMsg.title || parentMsg.body}</span>
                    </div>
                  )}

                  {/* Optional Title & Kind */}
                  {(msg.title || (msg.kind && msg.kind !== 'update')) && !isEditing && (
                    <div className="mb-1.5 flex items-center gap-1.5">
                      <span
                        className={`rounded px-1.5 py-0.2 text-[10px] font-semibold uppercase ${
                          isHuman
                            ? 'bg-slate-900/[0.06] text-slate-600 dark:bg-white/10 dark:text-slate-300'
                            : 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                        }`}
                      >
                        {t(`kind_${msg.kind}` as TranslationKey) || msg.kind}
                      </span>
                      {msg.title && (
                        <span className="font-bold">{msg.title}</span>
                      )}
                    </div>
                  )}

                  {/* Body or Inline Edit */}
                  {isEditing ? (
                    <div className="space-y-2 text-slate-800 dark:text-slate-100">
                      <input
                        type="text"
                        value={editTitle}
                        onChange={(e) => setEditTitle(e.target.value)}
                        placeholder={isZh ? '标题' : 'Title'}
                        className="w-full rounded-lg border border-transparent bg-white px-2.5 py-1 text-xs dark:border-transparent dark:bg-slate-800"
                      />
                      <textarea
                        rows={3}
                        value={editBody}
                        onChange={(e) => setEditBody(e.target.value)}
                        className="w-full rounded-lg border border-transparent bg-white px-2.5 py-1.5 text-xs dark:border-transparent dark:bg-slate-800"
                      />
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2 text-[11px]">
                          {msg.deliveries?.some(
                            (d) => d.status === 'delivered' || d.status === 'acked',
                          ) && (
                            <label
                              className={`inline-flex cursor-pointer items-center gap-1.5 ${
                                isHuman ? 'text-indigo-100 dark:text-slate-300' : 'text-slate-600 dark:text-slate-300'
                              }`}
                            >
                              <input
                                type="checkbox"
                                checked={editRequeue}
                                onChange={(e) => setEditRequeue(e.target.checked)}
                                className="rounded border-transparent text-indigo-600 focus:ring-indigo-500"
                              />
                              <span>
                                {isZh ? '保存后重新投递' : 'Requeue after saving'}
                              </span>
                            </label>
                          )}
                          {msg.deliveries?.some((d) => d.status === 'changes_requested') && (
                            <span
                              className={`text-[10px] ${
                                isHuman ? 'text-amber-200 dark:text-amber-300' : 'text-amber-600 dark:text-amber-400'
                              }`}
                            >
                              {isZh ? '保存后将自动重新提交审批' : 'Saving will resubmit for approval'}
                            </span>
                          )}
                        </div>
                        <div className="flex justify-end gap-1.5">
                          <button
                            type="button"
                            onClick={() => {
                              setEditingMsgId(null);
                              setEditRequeue(false);
                            }}
                            className="rounded-lg bg-slate-100 px-2.5 py-1 text-[11px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                          >
                            {t('cancel')}
                          </button>
                          <button
                            type="button"
                            disabled={savingEdit}
                            onClick={() => handleSaveEdit(msg.id)}
                            className="inline-flex items-center gap-1 rounded-lg bg-emerald-600 px-2.5 py-1 text-[11px] font-medium text-white"
                          >
                            <Check className="h-3 w-3" />
                            {isZh ? '保存' : 'Save'}
                          </button>
                        </div>
                      </div>
                    </div>
                  ) : (
                    <MarkdownBody content={msg.body} />
                  )}

                  {/* Attached Files */}
                  {msg.files && msg.files.length > 0 && (
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {msg.files.map((f) => (
                        <div
                          key={f.id}
                          className={`inline-flex items-center gap-1.5 rounded-lg border px-2 py-1 text-[11px] ${
                            isHuman
                              ? 'border-white/25 bg-white/40 text-slate-700 dark:bg-white/10 dark:text-slate-200'
                              : 'border-transparent bg-slate-50 text-slate-700 dark:border-transparent dark:bg-slate-800 dark:text-slate-200'
                          }`}
                        >
                          <Paperclip className="h-3 w-3 shrink-0" />
                          <span className="max-w-[160px] truncate font-mono">{f.name}</span>
                          <button
                            type="button"
                            onClick={() => setPreviewFile(f)}
                            title={isZh ? '预览' : 'Preview'}
                            className="opacity-80 hover:opacity-100"
                          >
                            <Eye className="h-3 w-3" />
                          </button>
                          <a
                            href={api.getFileDownloadUrl(team.id, f.id)}
                            title={isZh ? '下载' : 'Download'}
                            className="opacity-80 hover:opacity-100"
                          >
                            <Download className="h-3 w-3" />
                          </a>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Delivery Chips & Hover Actions Row */}
                <div
                  className={`mt-1 flex items-center gap-1.5 ${
                    isHuman ? 'flex-row-reverse' : 'flex-row'
                  }`}
                >
                  {msg.deliveries && msg.deliveries.length > 0 && (
                    <div
                      className={`flex flex-wrap items-center gap-1.5 ${
                        isHuman ? 'justify-end' : 'justify-start'
                      }`}
                    >
                      {msg.deliveries.map((d) => renderDeliveryChip(d))}
                    </div>
                  )}

                  <div className="pointer-events-auto inline-flex shrink-0 items-center gap-1 opacity-100 transition md:pointer-events-none md:opacity-0 md:group-hover:pointer-events-auto md:group-hover:opacity-100">
                    <button
                      type="button"
                      onClick={() => {
                        setReplyTo(msg);
                        if (!isDm && !isHuman && senderAgent) {
                          addAgentMention(senderAgent);
                        } else {
                          textareaRef.current?.focus();
                        }
                      }}
                      title={isZh ? '回复此消息' : 'Reply'}
                      className="rounded p-1 text-slate-400 hover:bg-slate-200/70 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    >
                      <CornerUpLeft className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        setOpenFeedbackMsgId(openFeedbackMsgId === msg.id ? null : msg.id)
                      }
                      title={isZh ? '添加反馈/评论' : 'Add feedback'}
                      className="rounded p-1 text-slate-400 hover:bg-slate-200/70 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    >
                      <MessageSquarePlus className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setEditingMsgId(msg.id);
                        setEditTitle(msg.title || '');
                        setEditBody(msg.body || '');
                      }}
                      title={isZh ? '编辑' : 'Edit'}
                      className="rounded p-1 text-slate-400 hover:bg-slate-200/70 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    >
                      <Pencil className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      disabled={deletingMsgId === msg.id}
                      onClick={() => handleDeleteMsg(msg)}
                      title={isZh ? '删除' : 'Delete'}
                      className="rounded p-1 text-slate-400 hover:bg-rose-100 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>
                </div>

                {/* Inline Feedback Thread */}
                {msg.feedbacks && msg.feedbacks.length > 0 && (
                  <div className="mt-1.5 w-full space-y-1">
                    {msg.feedbacks.map((fb) => {
                      const fStyle = FEEDBACK_CLS[fb.kind] || FEEDBACK_CLS.comment;
                      return (
                        <div
                          key={fb.id}
                          className="rounded-xl border border-transparent bg-white/90 px-3 py-1.5 text-[11px] text-slate-700 dark:border-transparent dark:bg-slate-900/90 dark:text-slate-300"
                        >
                          <span className={`mr-1.5 rounded px-1.5 py-0.2 text-[10px] font-medium ${fStyle.cls}`}>
                            {t(fStyle.key)}
                          </span>
                          <span className="font-semibold">{fb.author_name}:</span> {fb.content}
                        </div>
                      );
                    })}
                  </div>
                )}

                {/* Quick Feedback Input */}
                {openFeedbackMsgId === msg.id && (
                  <div className="mt-1.5 flex w-full items-center gap-1.5 rounded-xl border border-transparent bg-white p-2 dark:border-transparent dark:bg-slate-900">
                    <IconSelect
                      value={fbKind}
                      onChange={setFbKind}
                      label={isZh ? '反馈类型' : 'Feedback kind'}
                      icon={MessageSquare}
                      options={[
                        { value: 'suggestion', label: t('fb_suggestion') },
                        { value: 'question', label: t('fb_question') },
                        { value: 'change_request', label: t('fb_change_request') },
                        { value: 'issue', label: t('fb_issue') },
                        { value: 'comment', label: t('fb_comment') },
                        { value: 'praise', label: t('fb_praise') },
                      ]}
                    />

                    <input
                      type="text"
                      value={fbContent}
                      onChange={(e) => setFbContent(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                          e.preventDefault();
                          handleCreateFeedback(msg.id);
                        }
                      }}
                      placeholder={isZh ? '输入反馈建议，按 Enter 提交...' : 'Write feedback, press Enter...'}
                      className="flex-1 rounded-lg border border-transparent bg-slate-50 px-2.5 py-1 text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800"
                    />
                    <button
                      type="button"
                      onClick={() => handleCreateFeedback(msg.id)}
                      className="rounded-lg bg-indigo-600 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-indigo-700"
                    >
                      {isZh ? '提交' : 'Send'}
                    </button>
                  </div>
                )}
              </div>
            </div>
          );
        })}

        {/* Live Local Agent "Working / Typing" Bubbles */}
        {activeRuns.map((run) => {
          const chunks = liveLogs[run.id] || [];
          const expanded = Boolean(expandedRunIds[run.id]);
          const latestChunk = chunks[chunks.length - 1];
          return (
            <div key={run.id} className="flex items-start gap-2.5">
              <EntityAvatar
                id={run.agent_id}
                name={run.agent_name || run.agent_id}
                role={agents.find((a) => a.id === run.agent_id)?.role}
                online
              />
              <div className="min-w-0 max-w-[min(88%,calc(100%_-_2.625rem))] rounded-2xl rounded-tl-sm bg-white px-3.5 py-2.5 text-xs sm:max-w-[min(80%,calc(100%_-_2.625rem))] dark:bg-slate-900">
                <div className="flex items-center justify-between gap-3">
                  <div className="flex items-center gap-1.5 font-semibold text-indigo-800 dark:text-indigo-300">
                    <span>{run.agent_name || run.agent_id}</span>
                    <span className="text-[11px] font-normal opacity-80">
                      {isZh ? '正在处理中...' : 'working...'}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    {chunks.length > 0 && (
                      <button
                        type="button"
                        onClick={() =>
                          setExpandedRunIds((prev) => ({ ...prev, [run.id]: !expanded }))
                        }
                        className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-indigo-700 hover:bg-indigo-100 dark:text-indigo-300 dark:hover:bg-indigo-900/50"
                      >
                        {expanded ? <ChevronUp className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
                        {expanded ? (isZh ? '收起' : 'Hide') : `${chunks.length} ${isZh ? '条记录' : 'events'}`}
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => handleCancelRun(run.id)}
                      className="inline-flex items-center gap-1 rounded bg-rose-600 px-2 py-0.5 text-[10px] font-medium text-white hover:bg-rose-700"
                    >
                      <Square className="h-2.5 w-2.5" />
                      {isZh ? '停止' : 'Stop'}
                    </button>
                  </div>
                </div>
                {expanded ? (
                  <div className="mt-2 max-h-72 overflow-y-auto rounded-lg bg-slate-950 p-2.5">
                    <RunLogTimeline
                      entries={chunks.slice(-160)}
                      markdown={['acp', 'claude_code', 'codex'].includes(run.runtime_type)}
                      active
                    />
                  </div>
                ) : (
                  latestChunk && (
                    <div className="mt-1 truncate font-mono text-[11px] text-slate-600 dark:text-slate-400">
                      {liveLogSummary(latestChunk, isZh)}
                    </div>
                  )
                )}
              </div>
            </div>
          );
        })}

        <div ref={bottomRef} />
      </div>

      {/* Error Toast */}
      {error && (
        <div className="flex items-center justify-between border-t border-transparent bg-rose-50 px-4 py-1.5 text-xs text-rose-700 dark:border-transparent dark:bg-rose-950/50 dark:text-rose-300">
          <span>{error}</span>
          <button onClick={() => setError('')} className="ml-2 hover:opacity-70">
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {/* Sticky Bottom Chat Composer */}
      <div className="relative bg-white px-3 py-2.5 sm:px-4 sm:py-3 dark:bg-slate-900">
        {/* @mention Autocomplete Popup */}
        {mentionQuery !== null && mentionCandidates.length > 0 && (
          <div
            id="mention-candidates"
            role="listbox"
            className="absolute bottom-full left-4 z-20 mb-1 w-64 overflow-hidden rounded-xl border border-transparent bg-white shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] dark:border-transparent dark:bg-slate-900"
          >
            {mentionCandidates.map((cand, index) => (
              <button
                key={cand.id}
                id={`mention-option-${cand.id}`}
                type="button"
                role="option"
                aria-selected={index === activeMentionIndex}
                onMouseEnter={() => setActiveMentionIndex(index)}
                onClick={() => applyMention(cand)}
                className={`flex w-full items-center justify-between px-3 py-2 text-left text-xs ${
                  index === activeMentionIndex
                    ? 'bg-indigo-50 dark:bg-indigo-950/50'
                    : 'hover:bg-indigo-50 dark:hover:bg-indigo-950/50'
                }`}
              >
                <span className="font-semibold text-indigo-700 dark:text-indigo-300">
                  {cand.label}
                </span>
                <span className="text-[10px] text-slate-400">{cand.sub}</span>
              </button>
            ))}
          </div>
        )}

        {/* Reply Banner */}
        {replyTo && (
          <div className="mb-2 flex items-center justify-between rounded-lg border-l-2 border-indigo-500 bg-indigo-50/60 px-3 py-1.5 text-[11px] text-slate-700 dark:bg-indigo-950/30 dark:text-slate-300">
            <div className="truncate">
              <span className="font-semibold text-indigo-700 dark:text-indigo-300">
                {isZh ? '回复' : 'Replying to'} {replyTo.sender_name}:
              </span>{' '}
              {replyTo.title || replyTo.body}
            </div>
            <button
              type="button"
              onClick={() => setReplyTo(null)}
              className="ml-2 text-slate-400 hover:text-slate-600"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {(showCustomTargetSummary || kind !== 'task' || showHiddenTitleSummary) && (
          <div className="mb-2 flex flex-wrap items-center gap-1.5">
            {showCustomTargetSummary && (
              <button
                type="button"
                title={isZh ? '编辑发送对象' : 'Edit send target'}
                onClick={() => {
                  setComposerMenuView('target');
                  setComposerMenuOpen(true);
                }}
                className="inline-flex min-w-0 items-center gap-1 rounded-lg bg-slate-50 px-2 py-1 text-[10px] font-medium text-slate-600 transition hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
              >
                {targetType === 'agent' ? (
                  <Users className="h-3 w-3 shrink-0" />
                ) : (
                  <Briefcase className="h-3 w-3 shrink-0" />
                )}
                <span className="max-w-48 truncate sm:max-w-64">{customTargetSummary}</span>
              </button>
            )}
            {kind !== 'task' && (
              <button
                type="button"
                title={isZh ? '编辑消息类型' : 'Edit message kind'}
                onClick={() => {
                  setComposerMenuView('kind');
                  setComposerMenuOpen(true);
                }}
                className="inline-flex items-center gap-1 rounded-lg bg-slate-50 px-2 py-1 text-[10px] font-medium text-slate-600 transition hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
              >
                <Tag className="h-3 w-3" />
                {formatKindLabel(kind)}
              </button>
            )}
            {showHiddenTitleSummary && (
              <button
                type="button"
                title={isZh ? '显示消息标题' : 'Show message title'}
                onClick={() => setShowTitleInput(true)}
                className="inline-flex min-w-0 items-center gap-1 rounded-lg bg-slate-50 px-2 py-1 text-[10px] font-medium text-slate-600 transition hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
              >
                <Type className="h-3 w-3 shrink-0" />
                <span className="max-w-48 truncate sm:max-w-64">{title.trim()}</span>
              </button>
            )}
          </div>
        )}

        {/* Attached Files Preview */}
        {attachedFileIds.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-1.5">
            {attachedFileIds.map((fid) => {
              const f = files.find((x) => x.id === fid);
              return (
                <span
                  key={fid}
                  className="inline-flex items-center gap-1 rounded-lg border border-transparent bg-indigo-50 px-2 py-0.5 text-[11px] text-indigo-700 dark:border-transparent dark:bg-indigo-950/50 dark:text-indigo-300"
                >
                  <Paperclip className="h-3 w-3" />
                  <span className="max-w-[140px] truncate font-mono">{f?.name || fid}</span>
                  <button
                    type="button"
                    onClick={() => setAttachedFileIds((prev) => prev.filter((x) => x !== fid))}
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              );
            })}
          </div>
        )}

        {/* Optional Title Input */}
        {!isDm && showTitleInput && (
          <input
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder={isZh ? '消息标题' : 'Message title'}
            className="mb-2 w-full rounded-xl border border-transparent bg-slate-50 px-3 py-1.5 text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800"
          />
        )}

        {/* File Vault Quick Picker */}
        {showVaultPicker && files.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-1.5 rounded-xl border border-transparent bg-slate-50 p-2 dark:border-transparent dark:bg-slate-800/70">
            {files.slice(0, 12).map((f) => {
              const picked = attachedFileIds.includes(f.id);
              return (
                <button
                  key={f.id}
                  type="button"
                  onClick={() =>
                    setAttachedFileIds((prev) =>
                      picked ? prev.filter((x) => x !== f.id) : [...prev, f.id],
                    )
                  }
                  className={`rounded-md border px-2 py-0.5 font-mono text-[10px] ${
                    picked
                      ? 'border-transparent bg-indigo-100 text-indigo-700 dark:bg-indigo-950 dark:text-indigo-300'
                      : 'border-transparent bg-white text-slate-600 dark:border-transparent dark:bg-slate-900 dark:text-slate-300'
                  }`}
                >
                  {picked ? '✓ ' : '+ '}
                  {f.name}
                </button>
              );
            })}
          </div>
        )}

        {/* Main Input Box (Enter to Send, Shift+Enter for newline) */}
        <div className="flex items-end gap-2">
          <input ref={fileInputRef} type="file" onChange={handleUploadFile} className="hidden" />
          <div className="flex items-center gap-1 pb-1">
            <IconSelect
              size="md"
              variant="ghost"
              radiusClassName="rounded-xl"
              tone="amber"
              menuClassName="w-60"
              value={forceApproval ? approverScope : '__none__'}
              onChange={(next) => {
                if (next === '__none__') {
                  setForceApproval(false);
                  setApproverScope('');
                } else {
                  setForceApproval(true);
                  setApproverScope(next);
                }
              }}
              label={isZh ? '审批选项' : 'Approval options'}
              icon={ShieldAlert}
              active={forceApproval}
              options={approvalMenuOptions}
            />

            {!isDm && (
              <div ref={memberPickerRef} className="relative">
                <button
                  type="button"
                  onClick={() => {
                    setComposerMenuOpen((open) => {
                      const next = !open;
                      if (next) {
                        setComposerMenuView('root');
                        setMemberPickerOpen(false);
                      }
                      return next;
                    });
                  }}
                  aria-haspopup="menu"
                  aria-expanded={composerMenuOpen}
                  title={isZh ? '发送选项' : 'Send options'}
                  className={`relative inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-transparent outline-none transition ${
                    composerMenuOpen || composerOptionsActive
                      ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                      : 'text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-200'
                  }`}
                >
                  <SlidersHorizontal className="h-4 w-4" />
                  {composerOptionsActive && (
                    <span className="absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-indigo-500" />
                  )}
                </button>

                {composerMenuOpen && (
                  <div
                    role="menu"
                    className="absolute bottom-full left-0 z-30 mb-1 w-64 overflow-hidden rounded-xl border border-transparent bg-white p-1 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] dark:bg-slate-900"
                  >
                    {composerMenuView === 'root' ? (
                      <>
                        {!isGroup && (
                          <ComposerMenuItem
                            icon={Users}
                            label={isZh ? '发送对象' : 'Send target'}
                            value={targetTypeLabel}
                            chevron
                            onClick={() => setComposerMenuView('target')}
                          />
                        )}
                        {!isGroup && targetType === 'agent' && (
                          <ComposerMenuItem
                            icon={UserRound}
                            label={isZh ? '选择成员' : 'Members'}
                            value={
                              selectedAgents.length === 0
                                ? isZh
                                  ? '未选择'
                                  : 'None'
                                : isZh
                                  ? `已选 ${selectedAgents.length} 人`
                                  : `${selectedAgents.length} selected`
                            }
                            onClick={() => {
                              closeComposerMenu();
                              setMemberPickerOpen(true);
                            }}
                          />
                        )}
                        {!isGroup && targetType === 'role' && (
                          <ComposerMenuItem
                            icon={Briefcase}
                            label={isZh ? '目标角色' : 'Target role'}
                            value={formatRoleLabel(targetRole)}
                            chevron
                            onClick={() => setComposerMenuView('role')}
                          />
                        )}
                        <ComposerMenuItem
                          icon={Tag}
                          label={isZh ? '消息类型' : 'Message kind'}
                          value={formatKindLabel(kind)}
                          chevron
                          onClick={() => setComposerMenuView('kind')}
                        />
                        <ComposerMenuItem
                          icon={Type}
                          label={isZh ? '标题' : 'Title'}
                          value={title.trim() || undefined}
                          selected={showTitleInput || Boolean(title.trim())}
                          onClick={() => {
                            closeComposerMenu();
                            setShowTitleInput((value) => !value);
                          }}
                        />
                        {projects.length > 0 && (
                          <ComposerMenuItem
                            icon={FolderKanban}
                            label={isZh ? '项目' : 'Project'}
                            value={activeProject?.name}
                            chevron
                            onClick={() => setComposerMenuView('project')}
                          />
                        )}
                      </>
                    ) : (
                      <>
                        <button
                          type="button"
                          onClick={() => setComposerMenuView('root')}
                          className="mb-0.5 flex w-full items-center gap-1.5 rounded-lg px-2 py-1.5 text-left text-[11px] font-medium text-slate-500 transition hover:bg-slate-50 dark:text-slate-400 dark:hover:bg-slate-800"
                        >
                          <ChevronLeft className="h-3 w-3" />
                          {isZh ? '返回' : 'Back'}
                        </button>
                        {composerMenuView === 'target' &&
                          (
                            [
                              { value: 'team', label: isZh ? '全项目' : 'Project' },
                              { value: 'agent', label: isZh ? '指定成员' : 'Members' },
                              { value: 'role', label: isZh ? '按角色' : 'Role' },
                            ] as const
                          ).map((option) => (
                            <ComposerMenuItem
                              key={option.value}
                              label={option.label}
                              selected={targetType === option.value}
                              onClick={() => {
                                if (option.value !== targetType) {
                                  setTargetType(option.value);
                                  setSelectedAgents([]);
                                }
                                setMemberPickerOpen(option.value === 'agent');
                                if (option.value === 'role') {
                                  setComposerMenuView('role');
                                } else {
                                  closeComposerMenu();
                                }
                              }}
                            />
                          ))}
                        {composerMenuView === 'kind' &&
                          kindMenuOptions.map((option) => (
                            <ComposerMenuItem
                              key={option.value}
                              label={option.label}
                              selected={kind === option.value}
                              onClick={() => {
                                setKind(option.value);
                                closeComposerMenu();
                              }}
                            />
                          ))}
                        {composerMenuView === 'role' &&
                          availableRoles.map((role) => (
                            <ComposerMenuItem
                              key={role}
                              label={formatRoleLabel(role)}
                              selected={targetRole === role}
                              onClick={() => {
                                setTargetRole(role);
                                closeComposerMenu();
                              }}
                            />
                          ))}
                        {composerMenuView === 'project' &&
                          projects.map((project) => (
                            <ComposerMenuItem
                              key={project.id}
                              label={project.name}
                              selected={activeProject?.id === project.id}
                              onClick={() => {
                                onSelectProject?.(project);
                                closeComposerMenu();
                              }}
                            />
                          ))}
                      </>
                    )}
                  </div>
                )}

                {memberPickerOpen && targetType === 'agent' && (
                  <div className="fixed inset-x-3 bottom-24 z-40 max-h-[55vh] overflow-hidden rounded-xl border border-transparent bg-white shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] sm:absolute sm:inset-auto sm:bottom-full sm:left-0 sm:right-auto sm:z-20 sm:mb-1 sm:max-h-none sm:w-64 dark:border-transparent dark:bg-slate-900">
                    <div className="border-b border-transparent p-2 dark:border-transparent">
                      <div className="relative">
                        <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
                        <input
                          value={memberQuery}
                          onChange={(e) => setMemberQuery(e.target.value)}
                          placeholder={isZh ? '搜索成员或角色…' : 'Search members or roles…'}
                          className="h-7 w-full rounded-lg border border-transparent bg-slate-50 pl-7 pr-2 text-[11px] text-slate-700 outline-none focus:border-transparent lg:h-8 dark:border-transparent dark:bg-slate-800 dark:text-slate-200"
                        />
                      </div>
                    </div>
                    <div className="max-h-[40vh] overflow-y-auto p-1 sm:max-h-64">
                      {memberMatches.length === 0 ? (
                        <div className="px-2 py-3 text-center text-[11px] text-slate-400">
                          {isZh ? '没有匹配的成员' : 'No matching members'}
                        </div>
                      ) : (
                        memberMatches.map((a) => {
                          const active = selectedAgents.includes(a.id);
                          return (
                            <button
                              key={a.id}
                              type="button"
                              onClick={() => toggleAgentSelection(a.id)}
                              className={`flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left transition ${
                                active
                                  ? 'bg-indigo-50 dark:bg-indigo-950/60'
                                  : 'hover:bg-slate-50 dark:hover:bg-slate-800'
                              }`}
                            >
                              <EntityAvatar
                                id={a.id}
                                name={a.name}
                                role={a.role}
                                online={a.online}
                                size="xs"
                              />
                              <span className="min-w-0 flex-1">
                                <span className="block truncate text-[11px] font-medium text-slate-700 dark:text-slate-200">
                                  {a.name}
                                </span>
                                <span className="flex items-center gap-1 text-[10px] text-slate-400 dark:text-slate-500">
                                  <RoleIcon role={a.role} className="h-2.5 w-2.5" />
                                  {formatRoleLabel(a.role)}
                                  <span>·</span>
                                  <span>
                                    {a.online
                                      ? isZh
                                        ? '在线'
                                        : 'Online'
                                      : isZh
                                        ? '离线'
                                        : 'Offline'}
                                  </span>
                                </span>
                              </span>
                              <span
                                className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                                  active
                                    ? 'border-indigo-600 bg-indigo-600 text-white'
                                    : 'border-slate-300 dark:border-slate-600'
                                }`}
                              >
                                {active && <Check className="h-3 w-3" />}
                              </span>
                            </button>
                          );
                        })
                      )}
                    </div>
                    <div className="flex items-center justify-between border-t border-transparent px-2 py-1.5 text-[10px] dark:border-transparent">
                      <button
                        type="button"
                        onClick={() => setSelectedAgents([])}
                        className="text-slate-400 hover:text-rose-500"
                      >
                        {isZh ? '清空' : 'Clear'}
                      </button>
                      <span className="text-slate-400">{isZh ? '可多选' : 'Multi-select'}</span>
                      <button
                        type="button"
                        onClick={() => setMemberPickerOpen(false)}
                        className="font-medium text-indigo-600 hover:text-indigo-700 dark:text-indigo-400 dark:hover:text-indigo-300"
                      >
                        {isZh ? '完成' : 'Done'}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>

          <div className="relative min-w-0 flex-1">
            <textarea
              ref={textareaRef}
              rows={1}
              value={body}
              onChange={(e) => handleBodyChange(e.target.value)}
              onCompositionStart={() => {
                isComposingRef.current = true;
              }}
              onCompositionEnd={() => {
                isComposingRef.current = false;
                resizeComposerTextarea();
              }}
              onKeyDown={handleKeyDown}
              aria-autocomplete="list"
              aria-controls={mentionQuery !== null && mentionCandidates.length > 0 ? 'mention-candidates' : undefined}
              aria-expanded={mentionQuery !== null && mentionCandidates.length > 0}
              aria-activedescendant={
                mentionQuery !== null && mentionCandidates[activeMentionIndex]
                  ? `mention-option-${mentionCandidates[activeMentionIndex].id}`
                  : undefined
              }
              placeholder={
                group
                  ? t('groupPlaceholder', { name: group.name })
                  : dmAgent
                    ? t('dmPlaceholder', { name: dmAgent.name })
                    : isZh
                      ? '输入消息…'
                      : 'Write a message…'
              }
              className="block max-h-40 min-h-[40px] w-full resize-none rounded-xl border border-transparent bg-slate-50 px-3.5 py-2 pr-11 text-[13.5px] leading-6 text-slate-800 outline-none focus:border-transparent focus:bg-white [-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden dark:border-transparent dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-800"
            />
            {uploading ? (
              <span className="absolute bottom-1.5 right-1.5 flex h-7 w-7 items-center justify-center text-slate-400">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              </span>
            ) : files.length === 0 ? (
              <button
                type="button"
                onClick={() => fileInputRef.current?.click()}
                aria-label={isZh ? '上传附件' : 'Upload attachment'}
                title={isZh ? '上传附件' : 'Upload attachment'}
                className="absolute bottom-1.5 right-1.5 inline-flex h-7 w-7 items-center justify-center rounded-lg bg-transparent text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700 dark:hover:text-slate-200"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
            ) : (
              <div className="absolute bottom-1.5 right-1.5">
                <IconSelect
                  variant="ghost"
                  align="right"
                  menuClassName="w-48"
                  value=""
                  onChange={(next) => {
                    if (next === 'upload') {
                      fileInputRef.current?.click();
                    } else if (next === 'vault') {
                      setShowVaultPicker((value) => !value);
                    }
                  }}
                  label={isZh ? '添加附件' : 'Add attachment'}
                  icon={Plus}
                  options={[
                    { value: 'upload', label: isZh ? '上传本地文件' : 'Upload local file' },
                    {
                      value: 'vault',
                      label: isZh ? '从文件库引用' : 'Attach from File Vault',
                    },
                  ]}
                />
              </div>
            )}
          </div>

          <button
            type="button"
            disabled={sending || !body.trim()}
            onClick={handleSend}
            className="inline-flex h-10 shrink-0 items-center gap-1.5 rounded-xl bg-indigo-600 px-3 text-xs font-semibold text-white transition hover:bg-indigo-700 disabled:opacity-50 sm:px-4"
          >
            {sending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
            <span className="hidden sm:inline">{isZh ? '发送' : 'Send'}</span>
          </button>
        </div>
      </div>
        </>
      )}

      {previewFile && (
        <FilePreviewModal
          teamId={team.id}
          file={previewFile}
          onClose={() => setPreviewFile(null)}
        />
      )}

      {sessionSettingsOpen && (
        <div
          className="mobile-sheet-overlay fixed inset-0 z-50 m-0 flex items-end justify-center bg-slate-950/60 p-0 backdrop-blur-xs sm:items-center sm:p-4"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !groupBusy) setSessionSettingsOpen(false);
          }}
        >
          <div
            className={`flex max-h-[88vh] w-full flex-col overflow-hidden rounded-t-2xl bg-white shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] sm:rounded-2xl dark:bg-slate-900 ${
              group ? 'max-w-lg' : 'max-w-md'
            }`}
          >
            <div className="flex items-center justify-between border-b border-slate-100 px-5 py-3.5 dark:border-slate-800">
              <div className="flex min-w-0 items-center gap-2">
                {group ? (
                  <Users className="h-4 w-4 shrink-0 text-indigo-500" />
                ) : (
                  <Settings className="h-4 w-4 shrink-0 text-slate-400" />
                )}
                <h3 className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
                  {group ? t('groupEditTitle') : t('sessionSettingsTitle')}
                </h3>
              </div>
              <button
                type="button"
                disabled={groupBusy}
                onClick={() => setSessionSettingsOpen(false)}
                className="rounded-lg p-1 text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 disabled:opacity-50 dark:hover:bg-slate-800 dark:hover:text-slate-200"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {group && (
              <div className="flex items-center gap-1 border-b border-slate-100 px-5 py-2 dark:border-slate-800">
                <button
                  type="button"
                  onClick={() => setSettingsTab('group')}
                  className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition ${
                    settingsTab === 'group'
                      ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                      : 'text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
                  }`}
                >
                  <Users className="h-3.5 w-3.5" />
                  {isZh ? '群聊信息' : 'Group Info'}
                </button>
                <button
                  type="button"
                  onClick={() => setSettingsTab('sessions')}
                  className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition ${
                    settingsTab === 'sessions'
                      ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                      : 'text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
                  }`}
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {t('sessionSettingsTitle')}
                </button>
              </div>
            )}

            {group && settingsTab === 'group' ? (
              <form onSubmit={handleSaveGroupSettings} className="flex min-h-0 flex-1 flex-col">
                <div className="space-y-4 overflow-y-auto px-5 py-4">
                  <div>
                    <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                      {t('groupNameLabel')}
                    </label>
                    <input
                      required
                      value={groupName}
                      onChange={(e) => setGroupName(e.target.value)}
                      placeholder={t('groupNamePlaceholder')}
                      className="w-full rounded-xl border border-transparent bg-slate-50 px-3.5 py-2 text-xs text-slate-800 outline-none focus:bg-white dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-800"
                    />
                  </div>

                  <div>
                    <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                      {t('groupDescLabel')}
                    </label>
                    <textarea
                      rows={2}
                      value={groupDesc}
                      onChange={(e) => setGroupDesc(e.target.value)}
                      placeholder={t('groupDescPlaceholder')}
                      className="w-full resize-none rounded-xl border border-transparent bg-slate-50 px-3.5 py-2 text-xs text-slate-800 outline-none focus:bg-white dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-800"
                    />
                  </div>

                  <div>
                    <div className="mb-1 flex items-center justify-between gap-2">
                      <label className="text-xs font-medium text-slate-700 dark:text-slate-300">
                        {t('groupMembersLabel')}
                        <span className="ml-1 text-[10px] font-normal text-slate-400">
                          {t('groupSelectedCount', { n: groupMemberIds.length })}
                        </span>
                      </label>
                    </div>

                    <div className="overflow-hidden rounded-xl bg-slate-50 dark:bg-slate-800/60">
                      <div className="relative border-b border-slate-200/60 p-2 dark:border-slate-700/60">
                        <Search className="pointer-events-none absolute left-4 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
                        <input
                          value={groupMemberQuery}
                          onChange={(e) => setGroupMemberQuery(e.target.value)}
                          placeholder={t('groupSearchMembers')}
                          className="h-7 w-full rounded-lg border border-transparent bg-white pl-7 pr-2 text-[11px] text-slate-700 outline-none lg:h-8 dark:bg-slate-900 dark:text-slate-200"
                        />
                      </div>

                      <div className="max-h-52 overflow-y-auto p-1">
                        {matchingGroupMemberCandidates.length === 0 ? (
                          <div className="px-2 py-6 text-center text-[11px] text-slate-400">
                            {agents.length === 0 ? t('noSelectableAgents') : t('groupNoMatchingMembers')}
                          </div>
                        ) : (
                          matchingGroupMemberCandidates.map((agent) => {
                            const active = groupMemberIds.includes(agent.id);
                            const roleLabel =
                              agent.role in ROLE_PRESETS
                                ? t(`role_${agent.role}` as TranslationKey)
                                : agent.role;
                            return (
                              <button
                                key={agent.id}
                                type="button"
                                onClick={() => toggleGroupMember(agent.id)}
                                className={`flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left transition ${
                                  active
                                    ? 'bg-indigo-50 dark:bg-indigo-950/60'
                                    : 'hover:bg-white dark:hover:bg-slate-900'
                                }`}
                              >
                                <EntityAvatar
                                  id={agent.id}
                                  name={agent.name}
                                  role={agent.role}
                                  online={agent.online}
                                  size="xs"
                                />
                                <span className="min-w-0 flex-1">
                                  <span className="block truncate text-[11px] font-medium text-slate-700 dark:text-slate-200">
                                    {agent.name}
                                  </span>
                                  <span className="flex items-center gap-1 text-[10px] text-slate-400 dark:text-slate-500">
                                    <RoleIcon role={agent.role} className="h-2.5 w-2.5" />
                                    {roleLabel}
                                    <span>·</span>
                                    <span>{agent.online ? t('online') : isZh ? '离线' : 'Offline'}</span>
                                  </span>
                                </span>
                                <span
                                  className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                                    active
                                      ? 'border-indigo-600 bg-indigo-600 text-white'
                                      : 'border-slate-300 dark:border-slate-600'
                                  }`}
                                >
                                  {active && <Check className="h-3 w-3" />}
                                </span>
                              </button>
                            );
                          })
                        )}
                      </div>
                    </div>
                  </div>

                  {groupError && (
                    <div className="rounded-xl bg-rose-50 px-3 py-2 text-[11px] text-rose-700 dark:bg-rose-950/40 dark:text-rose-300">
                      {t('apiErrorPrefix')}
                      {groupError}
                    </div>
                  )}
                </div>

                <div className="flex items-center justify-between gap-2 border-t border-slate-100 px-5 py-3 dark:border-slate-800">
                  <button
                    type="button"
                    onClick={() => void handleDeleteGroupFromSettings()}
                    disabled={groupBusy}
                    className="inline-flex items-center gap-1.5 rounded-xl px-2.5 py-2 text-xs font-medium text-rose-600 transition hover:bg-rose-50 disabled:opacity-50 dark:text-rose-400 dark:hover:bg-rose-950/40"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {t('groupDelete')}
                  </button>

                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => setSessionSettingsOpen(false)}
                      disabled={groupBusy}
                      className="rounded-xl px-3.5 py-2 text-xs text-slate-500 transition hover:bg-slate-100 disabled:opacity-50 dark:text-slate-400 dark:hover:bg-slate-800"
                    >
                      {t('cancel')}
                    </button>
                    <button
                      type="submit"
                      disabled={groupBusy}
                      className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white transition hover:bg-indigo-700 disabled:opacity-50"
                    >
                      {groupBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                      {t('groupSave')}
                    </button>
                  </div>
                </div>
              </form>
            ) : (
              <div className="max-h-[65vh] space-y-2 overflow-y-auto p-4">
                {dmAgent && dmSession && (dmSession.working_dir || dmSession.worktree_enabled !== undefined) && (
                  <div className="flex items-center justify-between gap-2 rounded-xl bg-slate-50 px-3 py-2.5 text-xs dark:bg-slate-800/60">
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                      <FolderOpen className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                      <span
                        title={dmSession.working_dir || dmAgent.working_dir || ''}
                        className="truncate font-mono text-[11px] text-slate-700 dark:text-slate-200"
                      >
                        {dmSession.working_dir || dmAgent.working_dir || '-'}
                      </span>
                    </div>
                    {dmSession.worktree_enabled && (
                      <span className="inline-flex shrink-0 items-center gap-1 rounded-md bg-indigo-50 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600 dark:bg-indigo-950/60 dark:text-indigo-300">
                        <GitBranch className="h-3 w-3" />
                        Worktree
                      </span>
                    )}
                  </div>
                )}
                {sessionResetError && (
                  <div className="rounded-xl bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/50 dark:text-rose-300">
                    {sessionResetError}
                  </div>
                )}

                {sessionSettingsAgents.length === 0 ? (
                  <div className="py-6 text-center text-xs text-slate-400 dark:text-slate-500">
                    {t('sessionSettingsEmpty')}
                  </div>
                ) : (
                  sessionSettingsAgents.map((agent) => {
                    const sid = getAgentActiveRuntimeSessionId(agent);
                    const isResetting = resettingAgentId === agent.id;
                    return (
                      <div
                        key={agent.id}
                        className="flex items-center justify-between gap-3 rounded-xl bg-slate-50 px-3 py-2.5 dark:bg-slate-800/60"
                      >
                        <div className="flex min-w-0 flex-1 items-center gap-2.5">
                          <EntityAvatar
                            id={agent.id}
                            name={agent.name}
                            role={agent.role}
                            online={agent.online}
                            size="xs"
                          />
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-xs font-medium text-slate-800 dark:text-slate-100">
                              {agent.name}
                            </div>
                            <div
                              title={sid || undefined}
                              className={`truncate text-[11px] ${
                                sid
                                  ? 'font-mono text-indigo-600 dark:text-indigo-400'
                                  : 'text-slate-400 dark:text-slate-500'
                              }`}
                            >
                              {sid || t('sessionSettingsNone')}
                            </div>
                          </div>
                        </div>
                        <button
                          type="button"
                          disabled={!sid || Boolean(resettingAgentId)}
                          onClick={() => void handleResetChannelAgentSession(agent)}
                          className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-white px-2.5 py-1.5 text-[11px] font-medium text-slate-700 transition hover:bg-slate-100 disabled:cursor-not-allowed disabled:opacity-45 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-700"
                        >
                          <RotateCcw className={`h-3 w-3 ${isResetting ? 'animate-spin' : ''}`} />
                          {isResetting ? t('sessionSettingsResetting') : t('sessionSettingsReset')}
                        </button>
                      </div>
                    );
                  })
                )}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
