import { useEffect, useState } from 'react';
import {
  KeyRound,
  Plug,
  Plus,
  Shield,
  ShieldCheck,
  Trash2,
  Zap,
  Inbox,
  Clock,
  SlidersHorizontal,
  Tags,
  Pencil,
  Check,
  X,
  Cpu,
  Play,
  FileDiff,
  Search,
  Users,
  FolderKanban,
} from 'lucide-react';
import { api } from '../api/client';
import {
  ALL_PERMISSIONS,
  APPROVER_SCOPE_OPTIONS,
  ROLE_PRESETS,
  type Agent,
  type ApprovalMode,
  type ApproverScope,
  type Project,
  type Team,
  type TeamRole,
} from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { useConfirm } from '../contexts/ConfirmContext';
import type { TranslationKey } from '../i18n/translations';
import { ConnectModal } from './ConnectModal';
import { LocalRuntimeModal } from './LocalRuntimeModal';
import { EntityAvatar } from './EntityAvatar';
import { RoleIcon } from './RoleIcon';
import { PopupSelect } from './PopupSelect';
import { MobileSheet } from './MobileSheet';
import { useMediaQuery } from '../hooks/useMediaQuery';

const CUSTOM_ROLE_SENTINEL = '__custom__';

interface Props {
  team: Team;
  agents: Agent[];
  roles: TeamRole[];
  projects: Project[];
  onRefresh: () => void;
  onOpenDiff?: (agentId: string) => void;
}

export function AgentRoster({ team, agents, roles, projects, onRefresh, onOpenDiff }: Props) {
  const { lang, t } = usePreferences();
  const confirmDialog = useConfirm();
  const isZh = lang === 'zh';
  const isMobile = useMediaQuery('(max-width: 767px)');

  const [showCreate, setShowCreate] = useState(false);
  const [showRolesPanel, setShowRolesPanel] = useState(false);
  const [connectAgent, setConnectAgent] = useState<Agent | null>(null);
  const [runtimeAgent, setRuntimeAgent] = useState<Agent | null>(null);
  const [configAgentId, setConfigAgentId] = useState<string | null>(null);
  const configAgent = configAgentId
    ? agents.find((agent) => agent.id === configAgentId) || null
    : null;
  const [editingPermsId, setEditingPermsId] = useState<string | null>(null);
  const [selectedAgentId, setSelectedAgentId] = useState<string | null>(null);
  const [agentQuery, setAgentQuery] = useState('');
  const [editingRoleId, setEditingRoleId] = useState<string | null>(null);
  const [editAgentRoleVal, setEditAgentRoleVal] = useState('');
  const [editAgentRoleCustom, setEditAgentRoleCustom] = useState('');
  const [editingDescId, setEditingDescId] = useState<string | null>(null);
  const [editAgentDescVal, setEditAgentDescVal] = useState('');
  const [error, setError] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);

  const handleDispatch = async (agent: Agent) => {
    setBusyId(agent.id);
    setError('');
    try {
      await api.dispatchAgent(team.id, agent.id);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  // Create Agent form
  const [name, setName] = useState('');
  const [projectKey, setProjectKey] = useState(projects[0]?.key || '');
  const [roleChoice, setRoleChoice] = useState('developer');
  const [customRoleName, setCustomRoleName] = useState('');
  const [perms, setPerms] = useState<string[]>(ROLE_PRESETS.developer.permissions);
  const [description, setDescription] = useState('');
  const [approvalMode, setApprovalMode] = useState<ApprovalMode>('auto');
  const [approverScope, setApproverScope] = useState<ApproverScope>('any_member');

  // Custom Role Template form
  const [editingTemplateId, setEditingTemplateId] = useState<string | null>(null);
  const [tplName, setTplName] = useState('');
  const [tplDesc, setTplDesc] = useState('');
  const [tplPerms, setTplPerms] = useState<string[]>([
    'message.send',
    'file.read',
    'feedback.create',
  ]);

  const permLabel = (key: string) => t(`perm_${key}` as TranslationKey);
  const roleLabel = (key: string) =>
    ROLE_PRESETS[key] ? t(`role_${key}` as TranslationKey) : key;
  const scopeLabel = (val: string) => t(`scope_${val}_label` as TranslationKey);
  const scopeDesc = (val: string) => t(`scope_${val}_desc` as TranslationKey);

  const findTemplateByName = (rname: string) =>
    roles.find((r) => r.name.toLowerCase() === rname.toLowerCase());

  const handleRoleChoiceChange = (nextChoice: string) => {
    setRoleChoice(nextChoice);
    if (nextChoice === CUSTOM_ROLE_SENTINEL) {
      return;
    }
    if (ROLE_PRESETS[nextChoice]) {
      setPerms([...ROLE_PRESETS[nextChoice].permissions]);
      return;
    }
    const tpl = findTemplateByName(nextChoice);
    if (tpl) {
      setPerms([...tpl.permissions]);
    }
  };

  const togglePerm = (list: string[], setList: (v: string[]) => void, perm: string) => {
    if (list.includes(perm)) {
      setList(list.filter((p) => p !== perm));
    } else {
      setList([...list, perm]);
    }
  };

  useEffect(() => {
    if (!projectKey && projects[0]) {
      setProjectKey(projects[0].key);
      return;
    }
    if (projectKey && projects.length > 0 && !projects.some((p) => p.key === projectKey)) {
      setProjectKey(projects[0].key);
    }
  }, [projects, projectKey]);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    const finalRole =
      roleChoice === CUSTOM_ROLE_SENTINEL ? customRoleName.trim() : roleChoice.trim();
    if (!finalRole) {
      setError(t('customRoleInputPlaceholder'));
      return;
    }
    try {
      const created = await api.createAgent(team.id, {
        name: name.trim(),
        project: projectKey || undefined,
        role: finalRole,
        permissions: perms,
        description: description.trim(),
        approval_mode: approvalMode,
        approver_scope: approverScope,
      });
      setName('');
      setCustomRoleName('');
      setDescription('');
      setShowCreate(false);
      setSelectedAgentId(created.id);
      onRefresh();
      setConnectAgent(created);
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleSaveRoleTemplate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    if (!tplName.trim()) return;
    try {
      if (editingTemplateId) {
        await api.updateRole(team.id, editingTemplateId, {
          name: tplName.trim(),
          description: tplDesc.trim(),
          permissions: tplPerms,
        });
      } else {
        await api.createRole(team.id, {
          name: tplName.trim(),
          description: tplDesc.trim(),
          permissions: tplPerms,
        });
      }
      setEditingTemplateId(null);
      setTplName('');
      setTplDesc('');
      setTplPerms(['message.send', 'file.read', 'feedback.create']);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const startEditRoleTemplate = (r: TeamRole) => {
    setEditingTemplateId(r.id);
    setTplName(r.name);
    setTplDesc(r.description);
    setTplPerms([...r.permissions]);
  };

  const handleDeleteRoleTemplate = async (r: TeamRole) => {
    const confirmed = await confirmDialog({
      title: isZh ? '删除角色模板' : 'Delete Role Template',
      description: t('confirmDeleteRole', { name: r.name }),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setError('');
    try {
      await api.deleteRole(team.id, r.id);
      if (editingTemplateId === r.id) {
        setEditingTemplateId(null);
        setTplName('');
        setTplDesc('');
      }
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const startInlineRoleEdit = (agent: Agent) => {
    setEditingRoleId(agent.id);
    const isKnown = Boolean(ROLE_PRESETS[agent.role] || findTemplateByName(agent.role));
    if (isKnown) {
      setEditAgentRoleVal(agent.role);
      setEditAgentRoleCustom('');
    } else {
      setEditAgentRoleVal(CUSTOM_ROLE_SENTINEL);
      setEditAgentRoleCustom(agent.role);
    }
  };

  const saveInlineAgentRole = async (agent: Agent) => {
    const finalRole =
      editAgentRoleVal === CUSTOM_ROLE_SENTINEL
        ? editAgentRoleCustom.trim()
        : editAgentRoleVal.trim();
    if (!finalRole) return;
    setBusyId(agent.id);
    setError('');
    try {
      await api.updateAgent(team.id, agent.id, { role: finalRole });
      setEditingRoleId(null);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const startInlineDescEdit = (agent: Agent) => {
    setEditingDescId(agent.id);
    setEditAgentDescVal(agent.description || '');
  };

  const saveInlineAgentDesc = async (agent: Agent) => {
    setBusyId(agent.id);
    setError('');
    try {
      await api.updateAgent(team.id, agent.id, { description: editAgentDescVal.trim() });
      setEditingDescId(null);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleTogglePolicy = async (agent: Agent) => {
    setBusyId(agent.id);
    setError('');
    try {
      const nextMode: ApprovalMode =
        agent.approval_mode === 'auto' ? 'require_approval' : 'auto';
      await api.updateAgent(team.id, agent.id, { approval_mode: nextMode });
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleToggleFIFO = async (agent: Agent) => {
    setBusyId(agent.id);
    setError('');
    try {
      const current = agent.strict_fifo !== false;
      await api.updateAgent(team.id, agent.id, { strict_fifo: !current });
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleChangeScope = async (agent: Agent, nextScope: ApproverScope) => {
    setBusyId(agent.id);
    setError('');
    try {
      await api.updateAgent(team.id, agent.id, { approver_scope: nextScope });
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleToggleAgentPerm = async (agent: Agent, permKey: string) => {
    setBusyId(agent.id);
    setError('');
    try {
      const nextPerms = agent.permissions.includes(permKey)
        ? agent.permissions.filter((p) => p !== permKey)
        : [...agent.permissions, permKey];
      await api.updateAgent(team.id, agent.id, { permissions: nextPerms });
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleRotateToken = async (agent: Agent) => {
    const confirmed = await confirmDialog({
      title: isZh ? '重置访问凭据' : 'Reset Access Token',
      description: t('confirmRotateToken', { name: agent.name }),
      confirmLabel: t('dialogConfirm'),
      tone: 'warning',
    });
    if (!confirmed) return;
    setBusyId(agent.id);
    try {
      const updated = await api.rotateAgentToken(team.id, agent.id);
      onRefresh();
      setConnectAgent(updated);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async (agent: Agent) => {
    const confirmed = await confirmDialog({
      title: isZh ? '移除团队成员' : 'Remove Team Member',
      description: t('confirmDeleteAgent', { name: agent.name }),
      confirmLabel: t('removeAgent'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setBusyId(agent.id);
    try {
      await api.deleteAgent(team.id, agent.id);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const selectedAgent =
    agents.find((agent) => agent.id === selectedAgentId) ?? agents[0] ?? null;
  const normalizedAgentQuery = agentQuery.trim().toLowerCase();
  const visibleAgents = normalizedAgentQuery
    ? agents.filter(
        (agent) =>
          agent.name.toLowerCase().includes(normalizedAgentQuery) ||
          agent.role.toLowerCase().includes(normalizedAgentQuery) ||
          agent.description.toLowerCase().includes(normalizedAgentQuery) ||
          roleLabel(agent.role).toLowerCase().includes(normalizedAgentQuery),
      )
    : agents;

  const renderAgentConfig = (agent: Agent) => {
    const isAuto = agent.approval_mode === 'auto';
    const isExpanded = editingPermsId === agent.id;
    return (
      <>
                {/* Local Runtime Binding Bar */}
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-transparent bg-slate-50/70 px-3.5 py-2 dark:border-transparent dark:bg-slate-800/40">
                  <div className="flex items-center gap-2 min-w-0">
                    <Cpu className="h-4 w-4 shrink-0 text-slate-400" />
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5 text-xs font-medium text-slate-800 dark:text-slate-100">
                        <span>{isZh ? '运行方式' : 'Runtime'}</span>
                        <span className="rounded bg-indigo-100/80 px-1.5 py-0.2 text-[10px] font-semibold text-indigo-700 dark:bg-indigo-950/70 dark:text-indigo-300">
                          {agent.runtime_type === 'claude_code'
                            ? 'Claude Code'
                            : agent.runtime_type === 'codex'
                              ? 'Codex'
                              : agent.runtime_type === 'acp'
                                ? isZh
                                  ? 'ACP 协议'
                                  : 'ACP'
                                : agent.runtime_type === 'custom_cmd'
                                  ? isZh
                                    ? '自定义命令'
                                    : 'Custom'
                                  : isZh
                                    ? '外部接入'
                                    : 'External'}
                        </span>
                        {agent.runtime_type && agent.runtime_type !== 'external' && agent.auto_dispatch && (
                          <span className="rounded bg-emerald-100 px-1.5 py-0.2 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-950/70 dark:text-emerald-300">
                            {isZh ? '自动唤醒' : 'Auto'}
                          </span>
                        )}
                      </div>
                      {agent.working_dir && (
                        <div className="truncate font-mono text-[10px] text-slate-500 dark:text-slate-400">
                          {agent.working_dir}
                        </div>
                      )}
                    </div>
                  </div>
                  <div className="flex items-center gap-1.5">
                    {agent.runtime_type && agent.runtime_type !== 'external' && (
                      <button
                        disabled={busyId === agent.id}
                        onClick={() => handleDispatch(agent)}
                        className="inline-flex items-center gap-1 rounded-lg bg-indigo-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
                      >
                        <Play className="h-3 w-3" />
                        {isZh ? '唤醒' : 'Wake'}
                      </button>
                    )}
                    {agent.working_dir && onOpenDiff && (
                      <button
                        onClick={() => onOpenDiff(agent.id)}
                        title={t('rosterOpenDiffTip')}
                        className="inline-flex items-center gap-1 rounded-lg border border-transparent bg-white px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-50 dark:border-transparent dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
                      >
                        <FileDiff className="h-3 w-3" />
                        {t('rosterOpenDiff')}
                      </button>
                    )}
                    <button
                  onClick={() => {
                    setRuntimeAgent(agent);
                    setConfigAgentId(null);
                  }}
                      className="rounded-lg border border-transparent bg-white px-2.5 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-50 dark:border-transparent dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
                    >
                      {isZh ? '配置' : 'Configure'}
                    </button>
                  </div>
                </div>

                {/* Agent-level Collaboration Policy Switch */}
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-transparent bg-slate-50/70 px-3.5 py-2.5 dark:border-transparent dark:bg-slate-800/40">
                  <div className="flex items-center gap-2">
                    {isAuto ? (
                      <Zap className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                    ) : (
                      <ShieldCheck className="h-4 w-4 text-amber-600 dark:text-amber-400" />
                    )}
                    <div>
                      <div className="text-xs font-medium text-slate-800 dark:text-slate-100">
                        {isAuto ? t('policyAutoTitle') : t('policyRequireTitle')}
                      </div>
                      <div className="text-[11px] text-slate-500 dark:text-slate-400">
                        {isAuto ? t('policyAutoDesc') : scopeDesc(agent.approver_scope)}
                      </div>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {!isAuto && (
                      <PopupSelect
                        disabled={busyId === agent.id}
                        value={agent.approver_scope}
                        options={APPROVER_SCOPE_OPTIONS.map((option) => ({
                          value: option.value,
                          label: scopeLabel(option.value),
                        }))}
                        onChange={(value) =>
                          handleChangeScope(agent, value as ApproverScope)
                        }
                        ariaLabel={t('approverScopeLabel')}
                        className="rounded-lg border border-transparent bg-white px-2 py-1 text-[11px] text-slate-700 dark:border-transparent dark:bg-slate-900 dark:text-slate-200"
                      />
                    )}
                    <button
                      disabled={busyId === agent.id}
                      onClick={() => handleTogglePolicy(agent)}
                      className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                        isAuto
                          ? 'bg-amber-100 text-amber-800 hover:bg-amber-200 dark:bg-amber-950/70 dark:text-amber-300 dark:hover:bg-amber-900/70'
                          : 'bg-emerald-100 text-emerald-800 hover:bg-emerald-200 dark:bg-emerald-950/70 dark:text-emerald-300 dark:hover:bg-emerald-900/70'
                      }`}
                    >
                      {isAuto ? t('switchToRequire') : t('switchToAuto')}
                    </button>
                  </div>
                </div>

                {/* Per-Project Strict FIFO Toggle & Risk Notice */}
                <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-transparent bg-slate-50/70 px-3.5 py-2 dark:border-transparent dark:bg-slate-800/40">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 text-xs font-medium text-slate-800 dark:text-slate-100">
                      <span>{isZh ? '项目顺序处理' : 'Project ordering'}</span>
                      <span
                        className={`rounded px-1.5 py-0.2 text-[10px] font-semibold ${
                          agent.strict_fifo !== false
                            ? 'bg-indigo-100 text-indigo-700 dark:bg-indigo-950/70 dark:text-indigo-300'
                            : 'bg-slate-200 text-slate-600 dark:bg-slate-700 dark:text-slate-300'
                        }`}
                      >
                        {agent.strict_fifo !== false
                          ? isZh
                            ? '已开启'
                            : 'Enabled'
                          : isZh
                            ? '已关闭'
                            : 'Disabled'}
                      </span>
                    </div>
                    <div className="mt-0.5 text-[11px] leading-snug text-slate-500 dark:text-slate-400">
                      {agent.strict_fifo !== false
                        ? isZh
                          ? '同一项目的消息逐条处理'
                          : 'Process messages one at a time within each project'
                        : isZh
                          ? '允许同项目消息并发处理'
                          : 'Allow concurrent processing within each project'}
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={busyId === agent.id}
                    onClick={() => handleToggleFIFO(agent)}
                    className={`shrink-0 rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                      agent.strict_fifo !== false
                        ? 'bg-slate-200 text-slate-700 hover:bg-slate-300 dark:bg-slate-700 dark:text-slate-200 dark:hover:bg-slate-600'
                        : 'bg-indigo-100 text-indigo-700 hover:bg-indigo-200 dark:bg-indigo-950/70 dark:text-indigo-300 dark:hover:bg-indigo-900/70'
                    }`}
                  >
                    {agent.strict_fifo !== false
                      ? isZh
                        ? '关闭 FIFO'
                        : 'Disable FIFO'
                      : isZh
                        ? '开启 FIFO'
                        : 'Enable FIFO'}
                  </button>
                </div>

                {/* Permissions */}
                <div className="mt-3">
                  <div className="flex items-center justify-between">
                    <span className="inline-flex items-center gap-1 text-[11px] font-medium text-slate-500 dark:text-slate-400">
                      <Shield className="h-3 w-3" />
                      {t('permsCountLabel')}
                    </span>
                    <button
                      onClick={() => setEditingPermsId(isExpanded ? null : agent.id)}
                      className="inline-flex items-center gap-1 text-[11px] text-indigo-600 hover:underline dark:text-indigo-400"
                    >
                      <SlidersHorizontal className="h-3 w-3" />
                      {isExpanded ? t('collapsePerms') : t('editPerms')}
                    </button>
                  </div>
                  <div className="mt-1.5 flex flex-wrap gap-1.5">
                    {isExpanded
                      ? ALL_PERMISSIONS.map((p) => {
                          const has = agent.permissions.includes(p.key);
                          return (
                            <button
                              key={p.key}
                              disabled={busyId === agent.id}
                              onClick={() => handleToggleAgentPerm(agent, p.key)}
                              className={`rounded-md border px-2 py-0.5 text-[11px] transition ${
                                has
                                  ? 'border-transparent bg-indigo-50 font-medium text-indigo-700 dark:border-transparent dark:bg-indigo-950/60 dark:text-indigo-300'
                                  : 'border-transparent bg-white text-slate-400 hover:bg-slate-50 dark:border-transparent dark:bg-slate-800 dark:text-slate-400 dark:hover:bg-slate-700'
                              }`}
                            >
                              {has ? '✓ ' : '+ '}
                              {permLabel(p.key)}
                            </button>
                          );
                        })
                      : agent.permissions.map((p) => (
                          <span
                            key={p}
                            className="rounded-md bg-slate-100 px-2 py-0.5 text-[10px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                          >
                            {permLabel(p)}
                          </span>
                        ))}
                  </div>
                </div>
      </>
    );
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-900 dark:text-slate-50">
            {t('rosterTitle')}
          </h2>
        </div>
        <div className="flex items-center gap-2">
          <button
            onClick={() => setShowRolesPanel((v) => !v)}
            className={`inline-flex items-center gap-1.5 rounded-xl border px-3.5 py-2 text-xs font-medium transition ${
              showRolesPanel
                ? 'border-transparent bg-indigo-50 text-indigo-700 dark:border-transparent dark:bg-indigo-950/60 dark:text-indigo-300'
                : 'border-transparent bg-white text-slate-700 hover:bg-slate-50 dark:border-transparent dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700'
            }`}
          >
            <Tags className="h-3.5 w-3.5" />
            {t('manageRolesBtn')}
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-transparent bg-rose-50 px-4 py-2.5 text-xs text-rose-700 dark:border-transparent dark:bg-rose-950/50 dark:text-rose-300">
          {error}
        </div>
      )}

      {/* Team Custom Role Templates Manager */}
      {showRolesPanel && (
        <div
          className="mobile-sheet-overlay fixed inset-0 z-50 m-0 flex items-end justify-center bg-slate-900/60 p-0 backdrop-blur-xs sm:items-center sm:p-4"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setShowRolesPanel(false);
          }}
        >
        <div className="max-h-[92vh] w-full max-w-4xl space-y-4 overflow-y-auto rounded-t-2xl border border-transparent bg-white p-4 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] sm:rounded-2xl sm:p-5 dark:border-transparent dark:bg-slate-900">
          <div className="flex items-center justify-between">
            <div>
              <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-50">
                {t('customRolesTitle')}
              </h3>
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                {t('customRolesSubtitle')}
              </p>
            </div>
            <button
              type="button"
              onClick={() => setShowRolesPanel(false)}
              className="rounded-lg p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-800 dark:hover:text-slate-200"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {roles.length > 0 ? (
            <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2">
              {roles.map((r) => (
                <div
                  key={r.id}
                  className="flex flex-col justify-between rounded-xl border border-transparent bg-slate-50/70 p-3.5 dark:border-transparent dark:bg-slate-800/50"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div>
                      <div className="flex items-center gap-1.5 font-mono text-xs font-semibold text-slate-700 dark:text-slate-300">
                        <RoleIcon role={r.name} className="h-3.5 w-3.5 text-slate-400" />
                        {r.name}
                      </div>
                      {r.description && (
                        <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                          {r.description}
                        </div>
                      )}
                    </div>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        onClick={() => startEditRoleTemplate(r)}
                        className="rounded p-1 text-slate-400 hover:bg-white hover:text-indigo-600 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDeleteRoleTemplate(r)}
                        className="rounded p-1 text-slate-400 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                  <div className="mt-2 flex flex-wrap gap-1">
                    {r.permissions.map((p) => (
                      <span
                        key={p}
                        className="rounded bg-white px-1.5 py-0.5 font-mono text-[10px] text-slate-600 border border-transparent dark:border-transparent dark:bg-slate-900 dark:text-slate-300"
                      >
                        {p}
                      </span>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="rounded-xl border border-dashed border-transparent px-4 py-4 text-center text-xs text-slate-400 dark:border-transparent">
              {t('noCustomRolesYet')}
            </div>
          )}

          {/* Create / Edit Role Template Form */}
          <form
            onSubmit={handleSaveRoleTemplate}
            className="rounded-xl border border-transparent bg-indigo-50/30 p-4 space-y-3 dark:border-transparent dark:bg-indigo-950/20"
          >
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {t('roleNameLabel')}
                </label>
                <input
                  required
                  value={tplName}
                  onChange={(e) => setTplName(e.target.value)}
                  placeholder={t('roleNamePlaceholder')}
                  className="w-full rounded-lg border border-transparent bg-white px-3 py-1.5 font-mono text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {t('roleDescLabel')}
                </label>
                <input
                  value={tplDesc}
                  onChange={(e) => setTplDesc(e.target.value)}
                  placeholder={t('roleDescPlaceholder')}
                  className="w-full rounded-lg border border-transparent bg-white px-3 py-1.5 text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
                />
              </div>
            </div>

            <div className="flex flex-wrap gap-1.5">
              {ALL_PERMISSIONS.map((p) => {
                const active = tplPerms.includes(p.key);
                return (
                  <button
                    key={p.key}
                    type="button"
                    onClick={() => togglePerm(tplPerms, setTplPerms, p.key)}
                    className={`rounded-lg border px-2.5 py-1 text-xs transition ${
                      active
                        ? 'border-transparent bg-indigo-50 font-medium text-indigo-700 dark:border-transparent dark:bg-indigo-950/70 dark:text-indigo-300'
                        : 'border-transparent bg-white text-slate-500 hover:bg-slate-50 dark:border-transparent dark:bg-slate-800 dark:text-slate-400'
                    }`}
                  >
                    {permLabel(p.key)}
                  </button>
                );
              })}
            </div>

            <div className="flex justify-end gap-2">
              {editingTemplateId && (
                <button
                  type="button"
                  onClick={() => {
                    setEditingTemplateId(null);
                    setTplName('');
                    setTplDesc('');
                    setTplPerms(['message.send', 'file.read', 'feedback.create']);
                  }}
                  className="rounded-lg px-3 py-1.5 text-xs text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800"
                >
                  {t('cancel')}
                </button>
              )}
              <button
                type="submit"
                className="rounded-xl bg-indigo-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
              >
                {t('saveRoleBtn')}
              </button>
            </div>
          </form>
        </div>
        </div>
      )}

      {/* Register Agent Form */}
      {showCreate && (
        <div
          className="mobile-sheet-overlay fixed inset-0 z-50 m-0 flex items-end justify-center bg-slate-900/60 p-0 backdrop-blur-xs sm:items-center sm:p-4"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setShowCreate(false);
          }}
        >
        <form
          onSubmit={handleCreate}
          className="max-h-[92vh] w-full max-w-2xl space-y-4 overflow-y-auto rounded-t-2xl border border-transparent bg-white p-4 shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] sm:rounded-2xl sm:p-5 dark:border-transparent dark:bg-slate-900"
        >
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-50">
              {t('registerAgentFormTitle')}
            </h3>
            <button
              type="button"
              onClick={() => setShowCreate(false)}
              className="text-xs text-slate-400 hover:text-slate-600 dark:hover:text-slate-200"
            >
              {t('cancel')}
            </button>
          </div>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {t('agentNameLabel')}
              </label>
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t('agentNamePlaceholder')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
            </div>
            <div>
              <label className="mb-1 flex items-center gap-1.5 text-xs font-medium text-slate-700 dark:text-slate-300">
                <RoleIcon
                  role={roleChoice === CUSTOM_ROLE_SENTINEL ? customRoleName : roleChoice}
                  className="h-3.5 w-3.5 text-slate-400"
                />
                {t('rolePresetLabel')}
              </label>
              <PopupSelect
                value={roleChoice}
                options={[
                  ...Object.keys(ROLE_PRESETS).map((key) => ({
                    value: key,
                    label: roleLabel(key),
                    group: t('builtinGroup'),
                  })),
                  ...roles.map((role) => ({
                    value: role.name,
                    label: `${role.name}${role.description ? ` · ${role.description}` : ''}`,
                    group: t('customGroup'),
                  })),
                  { value: CUSTOM_ROLE_SENTINEL, label: t('customFreeOption') },
                ]}
                onChange={handleRoleChoiceChange}
                ariaLabel={t('rolePresetLabel')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
              {roleChoice === CUSTOM_ROLE_SENTINEL && (
                <input
                  required
                  value={customRoleName}
                  onChange={(e) => setCustomRoleName(e.target.value)}
                  placeholder={t('customRoleInputPlaceholder')}
                  className="mt-2 w-full rounded-lg border border-transparent bg-white px-3 py-1.5 font-mono text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
                />
              )}
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {t('approvalModeLabel')}
              </label>
              <PopupSelect
                value={approvalMode}
                options={[
                  { value: 'auto', label: t('modeAutoOption') },
                  { value: 'require_approval', label: t('modeRequireOption') },
                ]}
                onChange={(value) => setApprovalMode(value as ApprovalMode)}
                ariaLabel={t('approvalModeLabel')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {t('agentProjectLabel')}
              </label>
              <PopupSelect
                value={projectKey}
                options={projects.map((project) => ({
                  value: project.key,
                  label: project.name,
                }))}
                onChange={setProjectKey}
                ariaLabel={t('agentProjectLabel')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {t('agentDescLabel')}
              </label>
              <input
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder={t('agentDescPlaceholder')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {t('approverScopeLabel')}
              </label>
              <PopupSelect
                value={approverScope}
                options={APPROVER_SCOPE_OPTIONS.map((option) => ({
                  value: option.value,
                  label: scopeLabel(option.value),
                }))}
                onChange={(value) => setApproverScope(value as ApproverScope)}
                ariaLabel={t('approverScopeLabel')}
                className="w-full rounded-lg border border-transparent bg-white px-3 py-2 text-xs dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
              />
            </div>
          </div>

          <div>
            <label className="mb-2 block text-xs font-medium text-slate-700 dark:text-slate-300">
              {t('permissionsLabel')}
            </label>
            <div className="flex flex-wrap gap-2">
              {ALL_PERMISSIONS.map((p) => {
                const active = perms.includes(p.key);
                return (
                  <button
                    key={p.key}
                    type="button"
                    onClick={() => togglePerm(perms, setPerms, p.key)}
                    className={`rounded-lg border px-2.5 py-1 text-xs transition ${
                      active
                        ? 'border-transparent bg-indigo-50 font-medium text-indigo-700 dark:border-transparent dark:bg-indigo-950/60 dark:text-indigo-300'
                        : 'border-transparent bg-slate-50 text-slate-500 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-400 dark:hover:bg-slate-700'
                    }`}
                  >
                    {permLabel(p.key)}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="submit"
              className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white hover:bg-indigo-700"
            >
              {t('createAndGetToken')}
            </button>
          </div>
        </form>
        </div>
      )}

      {/* Master-detail: agent list + selected agent settings */}
      <div className="flex flex-col gap-4 xl:flex-row xl:items-start">
        <aside className="w-full shrink-0 xl:w-72 2xl:w-80">
          <div className="rounded-2xl bg-white p-3 dark:bg-slate-900">
            <div className="mb-2 flex items-center justify-between px-1">
              <span className="text-[11px] font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
                {t('rosterAgentList')} ({agents.length})
              </span>
            </div>
            <button
              type="button"
              onClick={() => setShowCreate(true)}
              className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white transition hover:bg-indigo-700"
            >
              <Plus className="h-4 w-4" />
              {t('rosterAddAgent')}
            </button>
            <div className="relative mb-2">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
              <input
                value={agentQuery}
                onChange={(e) => setAgentQuery(e.target.value)}
                placeholder={t('rosterSearchAgent')}
                className="h-7 w-full rounded-lg border border-transparent bg-slate-50 pl-8 pr-2 text-[11px] text-slate-700 outline-none focus:border-transparent lg:h-8 dark:border-transparent dark:bg-slate-800 dark:text-slate-200"
              />
            </div>

            <div className="max-h-[40vh] space-y-1 overflow-y-auto pr-0.5 xl:max-h-[62vh]">
              {visibleAgents.map((agent) => {
                const active = selectedAgent?.id === agent.id;
                return (
                  <button
                    key={agent.id}
                    type="button"
                    onClick={() => {
                      setSelectedAgentId(agent.id);
                      setEditingPermsId(null);
                    }}
                    className={`flex w-full items-center gap-2 rounded-xl px-2.5 py-2 text-left transition ${
                      active
                        ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                        : 'text-slate-700 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800/70'
                    }`}
                  >
                    <EntityAvatar
                      id={agent.id}
                      name={agent.name}
                      role={agent.role}
                      online={agent.online}
                      size="sm"
                    />
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-1.5">
                        <span className="truncate text-xs font-semibold">{agent.name}</span>
                        {agent.pending_count > 0 && (
                          <span
                            className={`rounded-full px-1.5 text-[9px] font-bold ${
                              active
                                ? 'bg-white/20 text-white'
                                : 'bg-amber-100 text-amber-700 dark:bg-amber-950/70 dark:text-amber-300'
                            }`}
                          >
                            {agent.pending_count}
                          </span>
                        )}
                      </span>
                      <span
                        className={`mt-0.5 flex min-w-0 items-center gap-1 text-[10px] ${
                          active
                            ? 'text-indigo-100'
                            : 'text-slate-400 dark:text-slate-500'
                        }`}
                      >
                        <RoleIcon role={agent.role} className="h-2.5 w-2.5 shrink-0" />
                        <span className="truncate">{roleLabel(agent.role)}</span>
                      </span>
                    </span>
                  </button>
                );
              })}

              {agents.length === 0 && (
                <div className="rounded-xl border border-dashed border-transparent px-3 py-6 text-center text-[11px] text-slate-400 dark:border-transparent">
                  {t('noAgentsYet')}
                </div>
              )}
              {agents.length > 0 && visibleAgents.length === 0 && (
                <div className="px-3 py-6 text-center text-[11px] text-slate-400">
                  {t('rosterNoMatches')}
                </div>
              )}
            </div>
          </div>
        </aside>

        <div className="min-w-0 flex-1">
          <div className="grid grid-cols-1 gap-4">
        {agents.map((agent) => {
          if (agent.id !== selectedAgent?.id) return null;
          const isEditingRole = editingRoleId === agent.id;
          return (
            <div
              key={agent.id}
              className="flex flex-col justify-between rounded-2xl border border-transparent bg-white p-5 transition hover:border-transparent dark:border-transparent dark:bg-slate-900 dark:hover:border-transparent"
            >
              <div>
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-1 items-start gap-3">
                    <EntityAvatar
                      id={agent.id}
                      name={agent.name}
                      role={agent.role}
                      online={agent.online}
                      size="md"
                      className="mt-0.5"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-sm font-semibold text-slate-900 dark:text-slate-100">
                          {agent.name}
                        </span>
                        {!isEditingRole ? (
                          <button
                            type="button"
                            onClick={() => startInlineRoleEdit(agent)}
                            title={t('changeRoleTip')}
                            className="inline-flex items-center gap-1 rounded-md bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-slate-600 transition hover:bg-indigo-50 hover:text-indigo-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-indigo-950/60 dark:hover:text-indigo-300"
                          >
                            <RoleIcon role={agent.role} className="h-3 w-3" />
                            {roleLabel(agent.role)}
                            <Pencil className="h-2.5 w-2.5 opacity-60" />
                          </button>
                        ) : (
                          <div className="flex flex-wrap items-center gap-1">
                            <RoleIcon
                              role={
                                editAgentRoleVal === CUSTOM_ROLE_SENTINEL
                                  ? editAgentRoleCustom
                                  : editAgentRoleVal
                              }
                              className="h-3 w-3 text-slate-400"
                            />
                            <PopupSelect
                              value={editAgentRoleVal}
                              options={[
                                ...Object.keys(ROLE_PRESETS).map((key) => ({
                                  value: key,
                                  label: roleLabel(key),
                                  group: t('builtinGroup'),
                                })),
                                ...roles.map((role) => ({
                                  value: role.name,
                                  label: role.name,
                                  group: t('customGroup'),
                                })),
                                {
                                  value: CUSTOM_ROLE_SENTINEL,
                                  label: t('customFreeOption'),
                                },
                              ]}
                              onChange={setEditAgentRoleVal}
                              ariaLabel={t('rolePresetLabel')}
                              className="rounded-md border border-transparent bg-white px-1.5 py-0.5 text-[11px] dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
                            />
                            {editAgentRoleVal === CUSTOM_ROLE_SENTINEL && (
                              <input
                                value={editAgentRoleCustom}
                                onChange={(e) => setEditAgentRoleCustom(e.target.value)}
                                placeholder="qa / devops"
                                className="w-24 rounded-md border border-transparent bg-white px-1.5 py-0.5 font-mono text-[11px] outline-none dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
                              />
                            )}
                            <button
                              type="button"
                              disabled={busyId === agent.id}
                              onClick={() => saveInlineAgentRole(agent)}
                              className="rounded bg-indigo-600 p-1 text-white hover:bg-indigo-700"
                            >
                              <Check className="h-3 w-3" />
                            </button>
                            <button
                              type="button"
                              onClick={() => setEditingRoleId(null)}
                              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          </div>
                        )}
                        {projects.length > 0 && (
                          <span className="inline-flex items-center gap-1 rounded-md bg-slate-100 px-1.5 py-0.5 text-[11px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                            <FolderKanban className="h-3 w-3 text-slate-400" />
                            <PopupSelect
                              value={
                                projects.some((p) => p.key === agent.project)
                                  ? agent.project || ''
                                  : projects[0].key
                              }
                              options={projects.map((project) => ({
                                value: project.key,
                                label: project.name,
                              }))}
                              disabled={busyId === agent.id}
                              onChange={async (nextProject) => {
                                setBusyId(agent.id);
                                setError('');
                                try {
                                  await api.updateAgent(team.id, agent.id, { project: nextProject });
                                  onRefresh();
                                } catch (err) {
                                  setError((err as Error).message);
                                } finally {
                                  setBusyId(null);
                                }
                              }}
                              ariaLabel={t('agentProjectLabel')}
                              title={t('agentProjectTip')}
                              className="max-w-[8rem] bg-transparent p-0"
                            />
                          </span>
                        )}
                        <span
                          className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                            agent.online
                              ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-400'
                              : 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'
                          }`}
                        >
                          {agent.online ? t('online') : t('offline')}
                        </span>
                      </div>
                      {editingDescId === agent.id ? (
                        <div className="mt-1.5 flex items-start gap-1.5">
                          <textarea
                            rows={2}
                            autoFocus
                            value={editAgentDescVal}
                            onChange={(e) => setEditAgentDescVal(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.nativeEvent.isComposing) return;
                              if (e.key === 'Escape') {
                                e.preventDefault();
                                setEditingDescId(null);
                              } else if (e.key === 'Enter' && (!e.shiftKey || e.ctrlKey || e.metaKey)) {
                                e.preventDefault();
                                void saveInlineAgentDesc(agent);
                              }
                            }}
                            placeholder={t('agentDescPlaceholder')}
                            aria-label={t('agentDescLabel')}
                            className="min-w-0 flex-1 resize-none rounded-lg border border-transparent bg-slate-100 px-2.5 py-1.5 text-xs leading-relaxed text-slate-800 outline-none dark:bg-slate-800 dark:text-slate-100"
                          />
                          <div className="flex shrink-0 flex-col gap-1">
                            <button
                              type="button"
                              disabled={busyId === agent.id}
                              onClick={() => void saveInlineAgentDesc(agent)}
                              title={isZh ? '保存职责说明' : 'Save description'}
                              aria-label={isZh ? '保存职责说明' : 'Save description'}
                              className="rounded-md bg-indigo-600 p-1.5 text-white transition hover:bg-indigo-700 disabled:opacity-50"
                            >
                              <Check className="h-3 w-3" />
                            </button>
                            <button
                              type="button"
                              onClick={() => setEditingDescId(null)}
                              title={isZh ? '取消' : 'Cancel'}
                              aria-label={isZh ? '取消' : 'Cancel'}
                              className="rounded-md p-1.5 text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          </div>
                        </div>
                      ) : (
                        <button
                          type="button"
                          onClick={() => startInlineDescEdit(agent)}
                          title={isZh ? '点击修改职责说明' : 'Click to edit responsibility description'}
                          className="group/desc mt-1 inline-flex max-w-full items-start gap-1.5 rounded-md text-left text-xs text-slate-500 transition hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                        >
                          <span className="whitespace-pre-wrap break-words">
                            {agent.description || t('noDescription')}
                          </span>
                          <Pencil className="mt-0.5 h-3 w-3 shrink-0 opacity-45 transition group-hover/desc:opacity-100" />
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => {
                        setConfigAgentId(agent.id);
                        setEditingPermsId(agent.id);
                      }}
                      title={isZh ? '成员配置' : 'Member configuration'}
                      aria-label={isZh ? '成员配置' : 'Member configuration'}
                      className="inline-flex h-8 w-8 items-center justify-center rounded-lg bg-slate-100 text-slate-600 transition hover:bg-slate-200 md:hidden dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                    >
                      <SlidersHorizontal className="h-4 w-4" />
                    </button>
                    <button
                      onClick={() => setConnectAgent(agent)}
                      title={t('connectMcpCliTip')}
                      className="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border border-transparent bg-indigo-50 px-2.5 text-xs font-medium text-indigo-700 hover:bg-indigo-100 dark:border-transparent dark:bg-indigo-950/60 dark:text-indigo-300 dark:hover:bg-indigo-900/60"
                    >
                      <Plug className="h-3.5 w-3.5" />
                      {t('connectMcpCli')}
                    </button>
                  </div>
                </div>

                {/* Live Durable Queue Metrics */}
                <div className="mt-4 grid grid-cols-2 gap-2.5">
                  <div className="flex items-center justify-between rounded-xl border border-transparent bg-slate-50 px-3 py-2 dark:border-transparent dark:bg-slate-800/50">
                    <span className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
                      <Inbox className="h-3.5 w-3.5 text-slate-400" />
                      {t('pendingInboxLabel')}
                    </span>
                    <span className="font-mono text-sm font-semibold text-slate-900 dark:text-slate-100">
                      {agent.pending_count}
                    </span>
                  </div>
                  <div className="flex items-center justify-between rounded-xl border border-transparent bg-slate-50 px-3 py-2 dark:border-transparent dark:bg-slate-800/50">
                    <span className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
                      <Clock className="h-3.5 w-3.5 text-amber-500 dark:text-amber-400" />
                      {t('awaitingApprovalLabel')}
                    </span>
                    <span className="font-mono text-sm font-semibold text-slate-900 dark:text-slate-100">
                      {agent.awaiting_approval_count}
                    </span>
                  </div>
                </div>

                {!isMobile && renderAgentConfig(agent)}
              </div>

              <div className="mt-4 flex items-center justify-end gap-3 border-t border-transparent pt-3 text-[11px] text-slate-400 dark:border-transparent">
                <button
                  onClick={() => handleRotateToken(agent)}
                  className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                >
                  <KeyRound className="h-3 w-3" />
                  {t('rotateToken')}
                </button>
                <button
                  onClick={() => handleDelete(agent)}
                  className="inline-flex items-center gap-1 text-rose-500 hover:text-rose-700 dark:text-rose-400 dark:hover:text-rose-300"
                >
                  <Trash2 className="h-3 w-3" />
                  {t('removeAgent')}
                </button>
              </div>
            </div>
          );
        })}
          </div>

          {!selectedAgent && (
            <div className="flex min-h-[320px] flex-col items-center justify-center rounded-2xl border border-dashed border-transparent bg-white p-10 text-center dark:border-transparent dark:bg-slate-900">
              <Users className="mb-3 h-8 w-8 text-slate-300 dark:text-slate-600" />
              <p className="text-sm font-medium text-slate-600 dark:text-slate-300">
                {t('rosterSelectAgent')}
              </p>
              <p className="mt-1 max-w-xs text-xs text-slate-400 dark:text-slate-500">
                {t('rosterSelectAgentHint')}
              </p>
              <button
                type="button"
                onClick={() => setShowCreate(true)}
                className="mt-4 inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-medium text-white transition hover:bg-indigo-700"
              >
                <Plus className="h-3.5 w-3.5" />
                {t('rosterAddAgent')}
              </button>
            </div>
          )}
        </div>
      </div>

      {configAgent && (
        <MobileSheet
          open
          onClose={() => {
            setConfigAgentId(null);
            setEditingPermsId(null);
          }}
          title={`${configAgent.name} · ${
            isZh ? '成员配置' : 'Member configuration'
          }`}
          bodyClassName="overflow-y-auto px-4 py-4"
          footer={
            <button
              type="button"
              onClick={() => {
                setConfigAgentId(null);
                setEditingPermsId(null);
              }}
              className="w-full rounded-xl bg-indigo-600 px-4 py-2.5 text-sm font-semibold text-white transition hover:bg-indigo-700"
            >
              {isZh ? '完成' : 'Done'}
            </button>
          }
        >
          {renderAgentConfig(configAgent)}
        </MobileSheet>
      )}
      {connectAgent && (
        <ConnectModal agent={connectAgent} team={team} onClose={() => setConnectAgent(null)} />
      )}
      {runtimeAgent && (
        <LocalRuntimeModal
          agent={runtimeAgent}
          team={team}
          onClose={() => setRuntimeAgent(null)}
          onSaved={onRefresh}
        />
      )}
    </div>
  );
}
