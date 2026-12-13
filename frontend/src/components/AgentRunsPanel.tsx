import { useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  Clock,
  ListTree,
  Loader2,
  Play,
  RefreshCw,
  Square,
  SquareTerminal,
  Terminal,
  Trash2,
  XCircle,
  Ban,
  Cpu,
} from 'lucide-react';
import { api } from '../api/client';
import type { Agent, AgentRun, RunLogChunk, Team } from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { PopupSelect } from './PopupSelect';
import { useConfirm } from '../contexts/ConfirmContext';
import { RoleIcon } from './RoleIcon';
import { RunLogTimeline } from './RunLogTimeline';
import { MobileSheet } from './MobileSheet';
import { useMediaQuery } from '../hooks/useMediaQuery';

interface Props {
  team: Team;
  agents: Agent[];
  runs: AgentRun[];
  liveLogs: Record<string, RunLogChunk[]>;
  runsHasMore?: boolean;
  loadingMoreRuns?: boolean;
  onLoadMoreRuns?: () => Promise<void> | void;
  onRefresh: () => void;
  onOpenTerminal?: (agentId: string) => void;
}

function logEntryKey(entry: RunLogChunk): string {
  const status = typeof entry.meta?.status === 'string' ? entry.meta.status : '';
  const toolID = typeof entry.meta?.tool_call_id === 'string' ? entry.meta.tool_call_id : '';
  return `${entry.timestamp}|${entry.kind || ''}|${entry.stream}|${entry.text}|${toolID}|${status}`;
}

function isNewerRunLogEntry(candidate: RunLogChunk, existing: RunLogChunk): boolean {
  const candTs = Date.parse(candidate.timestamp);
  const existTs = Date.parse(existing.timestamp);
  if (!Number.isNaN(candTs) && !Number.isNaN(existTs) && candTs !== existTs) {
    return candTs > existTs;
  }
  return (candidate.text?.length || 0) >= (existing.text?.length || 0);
}

function mergeRunLogEntries(base: RunLogChunk[], live: RunLogChunk[]): RunLogChunk[] {
  if (live.length === 0) return base;
  const seen = new Set(base.map(logEntryKey));
  const seqIndex = new Map<number, number>();
  const merged = [...base];
  merged.forEach((entry, idx) => {
    if (typeof entry.seq === 'number' && entry.seq > 0) {
      seqIndex.set(entry.seq, idx);
    }
  });
  for (const entry of live) {
    if (typeof entry.seq === 'number' && entry.seq > 0) {
      const existingIdx = seqIndex.get(entry.seq);
      if (existingIdx !== undefined) {
        if (isNewerRunLogEntry(entry, merged[existingIdx])) {
          merged[existingIdx] = entry;
        }
        continue;
      }
      seqIndex.set(entry.seq, merged.length);
      merged.push(entry);
      continue;
    }
    const key = logEntryKey(entry);
    if (seen.has(key)) continue;
    seen.add(key);
    merged.push(entry);
  }
  return merged;
}

function formatRuntime(rt: string | undefined, isZh: boolean) {
  switch (rt) {
    case 'claude_code':
      return 'Claude Code';
    case 'codex':
      return 'Codex';
    case 'acp':
      return isZh ? 'ACP 协议' : 'ACP';
    case 'custom_cmd':
      return isZh ? '自定义命令' : 'Custom';
    default:
      return rt || '';
  }
}

function formatRawLogEntry(entry: RunLogChunk): string {
  const date = new Date(entry.timestamp);
  const timestamp = Number.isNaN(date.getTime()) ? entry.timestamp : date.toISOString();
  const kind = entry.kind || '';
  let text = entry.text || '';
  if (kind === 'thought') {
    text = `[thought] ${text}`;
  } else if (kind === 'tool') {
    const status = typeof entry.meta?.status === 'string' ? entry.meta.status : '';
    text = `[tool] ${text || 'tool call'}${status ? ` (${status})` : ''}`;
  } else if (kind === 'plan') {
    text = `[plan] ${text}`;
  }
  return `[${timestamp}][${entry.stream}] ${text}`;
}

interface RunLogPanelProps {
  selectedRun: AgentRun | null;
  agents: Agent[];
  loadingLogs: boolean;
  persistedLogs: string;
  timelineEntries: RunLogChunk[];
  rawLogs: string;
  logView: 'trace' | 'raw';
  onLogViewChange: (view: 'trace' | 'raw') => void;
  mobile?: boolean;
}

function RunLogPanel({
  selectedRun,
  agents,
  loadingLogs,
  persistedLogs,
  timelineEntries,
  rawLogs,
  logView,
  onLogViewChange,
  mobile = false,
}: RunLogPanelProps) {
  const { lang, t } = usePreferences();
  const isZh = lang === 'zh';
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);

  useEffect(() => {
    stickToBottomRef.current = true;
  }, [selectedRun?.id, logView]);

  useEffect(() => {
    const element = scrollRef.current;
    if (!element || !stickToBottomRef.current) return;
    element.scrollTop = element.scrollHeight;
  }, [timelineEntries, persistedLogs, selectedRun?.id, logView]);

  return (
    <div
      className={`flex min-h-0 flex-col bg-slate-950 text-slate-100 ${
        mobile
          ? 'h-full'
          : 'hidden rounded-2xl border border-transparent md:flex lg:col-span-7 dark:border-transparent'
      }`}
    >
      <div
        className={`flex flex-wrap items-center gap-2 border-b border-transparent px-3 py-2.5 text-xs sm:px-4 ${
          mobile ? 'justify-end' : 'justify-between'
        }`}
      >
        {!mobile && (
          <div className="flex items-center gap-2 text-slate-300">
            <Terminal className="h-3.5 w-3.5 text-emerald-400" />
            {selectedRun ? (
              <span className="inline-flex items-center gap-1.5">
                <RoleIcon
                  role={agents.find((agent) => agent.id === selectedRun.agent_id)?.role}
                  className="h-3.5 w-3.5 text-slate-400"
                />
                {selectedRun.agent_name || selectedRun.agent_id} ·{' '}
                {formatRuntime(selectedRun.runtime_type, isZh)}
              </span>
            ) : (
              <span>{isZh ? '选择一条执行记录查看日志' : 'Select a run to view logs'}</span>
            )}
          </div>
        )}
        {selectedRun && (
          <div className="flex flex-wrap items-center justify-end gap-2">
            <div className="inline-flex rounded-lg bg-slate-800/80 p-0.5">
              <button
                type="button"
                onClick={() => onLogViewChange('trace')}
                className={`inline-flex items-center gap-1 rounded-md px-2 py-1 text-[10px] font-medium transition ${
                  logView === 'trace'
                    ? 'bg-slate-700 text-slate-100'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                <ListTree className="h-3 w-3" />
                {t('runLogTrace')}
              </button>
              <button
                type="button"
                onClick={() => onLogViewChange('raw')}
                className={`inline-flex items-center gap-1 rounded-md px-2 py-1 text-[10px] font-medium transition ${
                  logView === 'raw'
                    ? 'bg-slate-700 text-slate-100'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                <Terminal className="h-3 w-3" />
                {t('runLogRaw')}
              </button>
            </div>
            {selectedRun.exit_code !== undefined && selectedRun.status !== 'running' && (
              <span className="text-[11px] text-slate-400">
                {isZh ? `退出码 ${selectedRun.exit_code}` : `Exit ${selectedRun.exit_code}`}
              </span>
            )}
          </div>
        )}
      </div>

      <div
        ref={scrollRef}
        onScroll={(event) => {
          const element = event.currentTarget;
          stickToBottomRef.current =
            element.scrollHeight - element.scrollTop - element.clientHeight < 48;
        }}
        className={
          mobile
            ? 'min-h-0 flex-1 overflow-y-auto p-3 pb-8 text-[11px] leading-relaxed'
            : 'h-[420px] overflow-y-auto p-3 text-[11px] leading-relaxed sm:h-[460px] sm:p-4'
        }
      >
        {loadingLogs && timelineEntries.length === 0 && !persistedLogs ? (
          <div className="text-slate-500">{isZh ? '正在加载日志...' : 'Loading logs...'}</div>
        ) : !selectedRun ? (
          <div className="text-slate-500">
            {isZh ? '等待本地 Agent 执行输出...' : 'Waiting for local agent output...'}
          </div>
        ) : logView === 'raw' ? (
          rawLogs ? (
            <pre className="whitespace-pre-wrap break-words font-mono text-[11px] text-slate-200">
              {rawLogs}
            </pre>
          ) : (
            <div className="text-slate-500">{t('runLogNoOutput')}</div>
          )
        ) : (
          <RunLogTimeline
            entries={timelineEntries}
            markdown={['acp', 'claude_code', 'codex'].includes(selectedRun.runtime_type)}
            active={selectedRun.status === 'running'}
          />
        )}
      </div>
    </div>
  );
}

export function AgentRunsPanel({
  team,
  agents,
  runs,
  liveLogs,
  runsHasMore = false,
  loadingMoreRuns = false,
  onLoadMoreRuns,
  onRefresh,
  onOpenTerminal,
}: Props) {
  const { lang, t } = usePreferences();
  const confirmDialog = useConfirm();
  const isZh = lang === 'zh';
  const isMobile = useMediaQuery('(max-width: 767px)');

  const [selectedRunId, setSelectedRunId] = useState<string>('');
  const [filterAgentId, setFilterAgentId] = useState<string>('all');
  const [persistedLogs, setPersistedLogs] = useState<string>('');
  const [persistedEntries, setPersistedEntries] = useState<RunLogChunk[]>([]);
  const [logView, setLogView] = useState<'trace' | 'raw'>('trace');
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState('');
  const [mobileLogOpen, setMobileLogOpen] = useState(false);
  const loadedRunIdRef = useRef('');

  const filteredRuns = runs.filter((r) => filterAgentId === 'all' || r.agent_id === filterAgentId);
  const selectedRun =
    filteredRuns.find((r) => r.id === selectedRunId) || filteredRuns[0] || null;

  useEffect(() => {
    if (selectedRun && selectedRun.id !== selectedRunId) {
      setSelectedRunId(selectedRun.id);
    }
  }, [selectedRun, selectedRunId]);

  useEffect(() => {
    if (!selectedRun) {
      loadedRunIdRef.current = '';
      setPersistedLogs('');
      setPersistedEntries([]);
      return;
    }
    if (loadedRunIdRef.current !== selectedRun.id) {
      loadedRunIdRef.current = selectedRun.id;
      setPersistedLogs('');
      setPersistedEntries([]);
    }
    let cancelled = false;
    setLoadingLogs(true);
    api
      .getAgentRunLogs(team.id, selectedRun.id)
      .then((res) => {
        if (!cancelled) {
          setPersistedLogs(res.logs || '');
          setPersistedEntries(res.entries || []);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setPersistedLogs('');
          setPersistedEntries([]);
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingLogs(false);
      });
    return () => {
      cancelled = true;
    };
  }, [team.id, selectedRun?.id, selectedRun?.status]);

  const currentLiveChunks = selectedRun ? liveLogs[selectedRun.id] || [] : [];
  const timelineEntries = useMemo(
    () =>
      mergeRunLogEntries(
        persistedEntries,
        selectedRun?.status === 'running' ? currentLiveChunks : [],
      ),
    [persistedEntries, currentLiveChunks, selectedRun?.status],
  );
  const rawLogs = useMemo(
    () =>
      selectedRun?.status === 'running' && timelineEntries.length > 0
        ? timelineEntries.map(formatRawLogEntry).join('\n')
        : persistedLogs ||
          (timelineEntries.length > 0 ? timelineEntries.map(formatRawLogEntry).join('\n') : ''),
    [selectedRun?.status, timelineEntries, persistedLogs],
  );

  useEffect(() => {
    if (!selectedRun) setMobileLogOpen(false);
  }, [selectedRun]);

  const handleCancel = async (runId: string) => {
    setBusyId(runId);
    setError('');
    try {
      await api.cancelAgentRun(team.id, runId);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async (run: AgentRun) => {
    if (run.status === 'running') return;
    const confirmed = await confirmDialog({
      title: t('runDelete'),
      description: t('runDeleteConfirm'),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setBusyId(run.id);
    setError('');
    try {
      await api.deleteAgentRun(team.id, run.id);
      if (selectedRunId === run.id) {
        setSelectedRunId('');
        setMobileLogOpen(false);
      }
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const clearableCount = useMemo(
    () => filteredRuns.filter((r) => r.status !== 'running').length,
    [filteredRuns],
  );

  const handleClearHistory = async () => {
    if (clearableCount === 0 || busyId === '__clear__') return;
    const confirmed = await confirmDialog({
      title: t('runClearHistory'),
      description: t('runClearHistoryConfirm'),
      confirmLabel: t('dialogDelete'),
      tone: 'danger',
    });
    if (!confirmed) return;
    setBusyId('__clear__');
    setError('');
    try {
      await api.clearAgentRuns(team.id, {
        agent_id: filterAgentId !== 'all' ? filterAgentId : undefined,
      });
      if (selectedRun && selectedRun.status !== 'running') {
        setSelectedRunId('');
        setMobileLogOpen(false);
      }
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const handleDispatch = async (agentId: string) => {
    setBusyId(agentId);
    setError('');
    try {
      await api.dispatchAgent(team.id, agentId);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyId(null);
    }
  };

  const localAgents = agents.filter((a) => a.runtime_type && a.runtime_type !== 'external');

  const statusBadge = (status: AgentRun['status']) => {
    switch (status) {
      case 'running':
        return (
          <span className="inline-flex items-center gap-1 rounded-full bg-indigo-100 px-2 py-0.5 text-[11px] font-medium text-indigo-700 dark:bg-indigo-950/70 dark:text-indigo-300">
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-indigo-500" />
            {isZh ? '运行中' : 'Running'}
          </span>
        );
      case 'succeeded':
        return (
          <span className="inline-flex items-center gap-1 rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-950/70 dark:text-emerald-300">
            <CheckCircle2 className="h-3 w-3" />
            {isZh ? '已完成' : 'Succeeded'}
          </span>
        );
      case 'failed':
        return (
          <span className="inline-flex items-center gap-1 rounded-full bg-rose-100 px-2 py-0.5 text-[11px] font-medium text-rose-700 dark:bg-rose-950/70 dark:text-rose-300">
            <XCircle className="h-3 w-3" />
            {isZh ? '失败' : 'Failed'}
          </span>
        );
      case 'canceled':
        return (
          <span className="inline-flex items-center gap-1 rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-950/70 dark:text-amber-300">
            <Ban className="h-3 w-3" />
            {isZh ? '已取消' : 'Canceled'}
          </span>
        );
      default:
        return (
          <span className="inline-flex items-center gap-1 rounded-full bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
            <Clock className="h-3 w-3" />
            {status}
          </span>
        );
    }
  };

  return (
    <div className="space-y-5">
      {/* Header & Quick Manual Dispatch */}
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-transparent bg-white p-4 sm:p-5 dark:border-transparent dark:bg-slate-900">
        <div>
          <h2 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
            <Terminal className="h-4 w-4 text-slate-400" />
            {isZh ? '本地执行记录' : 'Run History'}
            <span className="rounded-full bg-slate-100 px-2 py-0.5 text-[10px] font-medium text-slate-500 dark:bg-slate-800 dark:text-slate-400">
              {runs.length}
            </span>
          </h2>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <PopupSelect
            value={filterAgentId}
            options={[
              { value: 'all', label: isZh ? '全部成员' : 'All Members' },
              ...agents.map((agent) => ({ value: agent.id, label: agent.name })),
            ]}
            onChange={setFilterAgentId}
            ariaLabel={isZh ? '按成员筛选运行记录' : 'Filter runs by member'}
            className="rounded-xl border border-transparent bg-slate-50 px-3 py-1.5 text-xs text-slate-700 dark:border-transparent dark:bg-slate-800 dark:text-slate-200"
          />

          <button
            type="button"
            disabled={clearableCount === 0 || busyId === '__clear__'}
            onClick={handleClearHistory}
            className="inline-flex items-center gap-1.5 rounded-xl border border-transparent bg-white px-3 py-1.5 text-xs font-medium text-rose-600 hover:bg-rose-50 disabled:cursor-not-allowed disabled:opacity-40 dark:border-transparent dark:bg-slate-800 dark:text-rose-400 dark:hover:bg-rose-950/40"
          >
            <Trash2 className="h-3.5 w-3.5" />
            {t('runClearHistory')}
          </button>

          <button
            onClick={onRefresh}
            className="inline-flex items-center gap-1.5 rounded-xl border border-transparent bg-white px-3 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-transparent dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            {isZh ? '刷新' : 'Refresh'}
          </button>
        </div>
      </div>

      {/* Local Agent Quick Wake Bar */}
      {localAgents.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 rounded-2xl bg-white px-4 py-3 dark:bg-slate-900">
          <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-600 dark:text-slate-300">
            <Cpu className="h-3.5 w-3.5" />
            {isZh ? '快速唤醒：' : 'Quick Wake:'}
          </span>
          {localAgents.map((a) => (
            <span
              key={a.id}
              className="inline-flex items-center overflow-hidden rounded-lg bg-slate-100 dark:bg-slate-800"
            >
              <button
                disabled={busyId === a.id}
                onClick={() => handleDispatch(a.id)}
                title={isZh ? '立即唤醒处理待办消息' : 'Wake member to handle pending messages'}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 text-xs font-medium text-slate-600 transition hover:bg-slate-200 disabled:opacity-50 dark:text-slate-300 dark:hover:bg-slate-700"
              >
                <Play className="h-3 w-3" />
                <span>{a.name}</span>
                <span className="text-[10px] opacity-65">· {formatRuntime(a.runtime_type, isZh)}</span>
                {a.pending_count > 0 && (
                  <span className="rounded-full bg-amber-500 px-1.5 text-[10px] font-bold text-white">
                    {a.pending_count}
                  </span>
                )}
              </button>
              {onOpenTerminal && (
                <button
                  type="button"
                  onClick={() => onOpenTerminal(a.id)}
                  title={t('terminalOpenFromRuns')}
                  className="inline-flex items-center self-stretch border-l border-slate-200/80 px-2 text-slate-500 transition hover:bg-slate-200 hover:text-slate-700 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-200"
                >
                  <SquareTerminal className="h-3.5 w-3.5" />
                </button>
              )}
            </span>
          ))}
        </div>
      )}

      {error && (
        <div className="rounded-xl border border-transparent bg-rose-50 px-4 py-2.5 text-xs text-rose-700 dark:border-transparent dark:bg-rose-950/40 dark:text-rose-300">
          {error}
        </div>
      )}

      {/* Master-Detail: Run List + Live Log Terminal */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Run List */}
        <div className="flex flex-col lg:col-span-5">
          <div className="max-h-[45vh] space-y-2 overflow-y-auto pr-1 sm:max-h-[560px]">
            {filteredRuns.length === 0 ? (
              <div className="rounded-2xl border border-dashed border-transparent bg-white p-8 text-center text-xs text-slate-400 dark:border-transparent dark:bg-slate-900 dark:text-slate-500">
                {isZh
                  ? '暂无本地执行记录。在「团队成员」中配置本地运行方式并开启自动唤醒，或点击上方按钮手动触发。'
                  : 'No local runs yet. Configure a local runtime in Members and enable Auto Wake, or trigger one above.'}
              </div>
            ) : (
            filteredRuns.map((run) => {
              const active = selectedRun?.id === run.id;
              return (
                <div
                  key={run.id}
                  onClick={() => {
                    setSelectedRunId(run.id);
                    if (isMobile) setMobileLogOpen(true);
                  }}
                  className={`cursor-pointer rounded-2xl border p-3.5 transition ${
                    active
                      ? 'border-transparent bg-indigo-50/40 dark:border-transparent dark:bg-indigo-950/30'
                      : 'border-transparent bg-white hover:border-transparent dark:border-transparent dark:bg-slate-900 dark:hover:border-transparent'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <RoleIcon
                        role={agents.find((a) => a.id === run.agent_id)?.role}
                        className="h-3.5 w-3.5 shrink-0 text-slate-400"
                      />
                      <span className="truncate text-xs font-bold text-slate-900 dark:text-slate-100">
                        {run.agent_name || run.agent_id}
                      </span>
                      <span className="rounded bg-slate-100 px-1.5 py-0.5 text-[10px] text-slate-500 dark:bg-slate-800 dark:text-slate-400">
                        {formatRuntime(run.runtime_type, isZh)}
                      </span>
                    </div>
                    <div className="flex items-center gap-1">
                      {statusBadge(run.status)}
                      <button
                        type="button"
                        disabled={run.status === 'running' || busyId === run.id}
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleDelete(run);
                        }}
                        title={run.status === 'running' ? t('runDeleteRunning') : t('runDelete')}
                        className="rounded-md p-1 text-slate-400 transition hover:bg-rose-50 hover:text-rose-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:bg-rose-950/60 dark:hover:text-rose-400"
                      >
                        {busyId === run.id ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Trash2 className="h-3.5 w-3.5" />
                        )}
                      </button>
                    </div>
                  </div>

                  <div className="mt-1.5 flex items-center justify-between text-[11px] text-slate-500 dark:text-slate-400">
                    <span>{new Date(run.created_at).toLocaleString()}</span>
                  </div>

                  {run.error_message && (
                    <p className="mt-1.5 line-clamp-2 text-[11px] text-rose-600 dark:text-rose-400">
                      {run.error_message}
                    </p>
                  )}
                  {!run.error_message && run.summary && (
                    <p className="mt-1.5 line-clamp-2 text-[11px] text-slate-600 dark:text-slate-300">
                      {run.summary}
                    </p>
                  )}

                  {run.status === 'running' && (
                    <div className="mt-2 flex justify-end">
                      <button
                        type="button"
                        disabled={busyId === run.id}
                        onClick={(e) => {
                          e.stopPropagation();
                          handleCancel(run.id);
                        }}
                        className="inline-flex items-center gap-1 rounded-lg bg-rose-600 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                      >
                        <Square className="h-3 w-3" />
                        {isZh ? '停止' : 'Stop'}
                      </button>
                    </div>
                  )}
                </div>
              );
            })
            )}
          </div>

          {runsHasMore && onLoadMoreRuns && (
            <button
              type="button"
              onClick={() => void onLoadMoreRuns()}
              disabled={loadingMoreRuns}
              className="mt-2 inline-flex w-full items-center justify-center gap-1.5 rounded-xl bg-white px-3 py-2 text-xs font-medium text-slate-600 transition hover:bg-slate-50 disabled:opacity-50 dark:bg-slate-900 dark:text-slate-300 dark:hover:bg-slate-800"
            >
              {loadingMoreRuns ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5" />
              )}
              {loadingMoreRuns ? t('runLoadingMore') : t('runLoadMore')}
            </button>
          )}
        </div>

        {!isMobile && (
          <RunLogPanel
            selectedRun={selectedRun}
            agents={agents}
            loadingLogs={loadingLogs}
            persistedLogs={persistedLogs}
            timelineEntries={timelineEntries}
            rawLogs={rawLogs}
            logView={logView}
            onLogViewChange={setLogView}
          />
        )}
      </div>

      {selectedRun && (
        <MobileSheet
          open={mobileLogOpen}
          onClose={() => setMobileLogOpen(false)}
          title={`${selectedRun.agent_name || selectedRun.agent_id} · ${
            isZh ? '运行日志' : 'Run log'
          }`}
        >
          <RunLogPanel
            mobile
            selectedRun={selectedRun}
            agents={agents}
            loadingLogs={loadingLogs}
            persistedLogs={persistedLogs}
            timelineEntries={timelineEntries}
            rawLogs={rawLogs}
            logView={logView}
            onLogViewChange={setLogView}
          />
        </MobileSheet>
      )}
    </div>
  );
}
