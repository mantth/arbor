import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import {
  CircleStop,
  Eraser,
  Loader2,
  Play,
  RefreshCw,
  RotateCw,
  SquareTerminal,
  WifiOff,
} from 'lucide-react';
import {
  createAgentTerminalWebSocket,
  createTeamTerminalWebSocket,
  api,
} from '../api/client';
import type {
  Agent,
  AgentTerminalStatus,
  Team,
  TerminalServerEvent,
  TerminalShell,
} from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { PopupSelect } from './PopupSelect';
import { useConfirm } from '../contexts/ConfirmContext';

interface Props {
  team: Team;
  agents: Agent[];
  selectedAgentId: string | null;
  onSelectAgent: (agentId: string) => void;
  /** Compact mode renders a dropdown selector so the panel fits a narrow sidebar. */
  compact?: boolean;
  /** Hide the agent selector when the panel is embedded for a fixed agent (DM terminal mode). */
  hideAgentSelector?: boolean;
  /** Generic local shell mode for the right sidebar; agent settings are ignored. */
  shell?: boolean;
}

const TERMINAL_RUNTIMES = new Set(['claude_code', 'codex', 'custom_cmd']);
const TERMINAL_SHELL_STORAGE_KEY = 'arbor.terminalShellId';

export function isTerminalAgent(agent: Agent): boolean {
  return (
    Boolean(agent.terminal_command?.trim()) || TERMINAL_RUNTIMES.has(agent.runtime_type)
  );
}

const DARK_THEME = {
  background: '#0b0b0c',
  foreground: '#e5e7eb',
  cursor: '#b3c5df',
  cursorAccent: '#0b0b0c',
  selectionBackground: '#334155',
  black: '#1f2937',
  red: '#f87171',
  green: '#34d399',
  yellow: '#fbbf24',
  blue: '#60a5fa',
  magenta: '#c084fc',
  cyan: '#22d3ee',
  white: '#e5e7eb',
  brightBlack: '#6b7280',
  brightRed: '#fca5a5',
  brightGreen: '#6ee7b7',
  brightYellow: '#fde68a',
  brightBlue: '#93c5fd',
  brightMagenta: '#d8b4fe',
  brightCyan: '#67e8f9',
  brightWhite: '#f9fafb',
};

const LIGHT_THEME = {
  background: '#ffffff',
  foreground: '#1f2937',
  cursor: '#5272a2',
  cursorAccent: '#ffffff',
  selectionBackground: '#d5e0ee',
  black: '#111827',
  red: '#dc2626',
  green: '#059669',
  yellow: '#b45309',
  blue: '#2563eb',
  magenta: '#9333ea',
  cyan: '#0891b2',
  white: '#f9fafb',
  brightBlack: '#6b7280',
  brightRed: '#ef4444',
  brightGreen: '#10b981',
  brightYellow: '#d97706',
  brightBlue: '#3b82f6',
  brightMagenta: '#a855f7',
  brightCyan: '#06b6d4',
  brightWhite: '#ffffff',
};

function encodeBase64(data: Uint8Array): string {
  let binary = '';
  const chunk = 0x8000;
  for (let i = 0; i < data.length; i += chunk) {
    binary += String.fromCharCode(...data.subarray(i, i + chunk));
  }
  return btoa(binary);
}

function encodeText(text: string): string {
  return encodeBase64(new TextEncoder().encode(text));
}

function decodeBase64(data: string): Uint8Array {
  const binary = atob(data);
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    out[i] = binary.charCodeAt(i);
  }
  return out;
}

export function TerminalPanel({
  team,
  agents,
  selectedAgentId,
  onSelectAgent,
  compact = false,
  hideAgentSelector = false,
  shell = false,
}: Props) {
  const { lang, theme, t } = usePreferences();
  const confirmDialog = useConfirm();
  const isZh = lang === 'zh';

  const localAgents = useMemo(
    () => (shell ? [] : agents.filter((a) => isTerminalAgent(a))),
    [agents, shell],
  );
  const selected = shell
    ? null
    : localAgents.find((a) => a.id === selectedAgentId) || localAgents[0] || null;

  const [statuses, setStatuses] = useState<Record<string, AgentTerminalStatus>>({});
  const [shellStatus, setShellStatus] = useState<AgentTerminalStatus | undefined>(undefined);
  const [shells, setShells] = useState<TerminalShell[]>([]);
  const [shellId, setShellId] = useState(() => {
    try {
      return localStorage.getItem(TERMINAL_SHELL_STORAGE_KEY) || '';
    } catch {
      return '';
    }
  });
  const [shellsLoading, setShellsLoading] = useState(shell);
  const [connState, setConnState] = useState<'connecting' | 'open' | 'closed'>('connecting');
  const [error, setError] = useState('');
  const [connectNonce, setConnectNonce] = useState(0);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);

  const refreshStatuses = useCallback(async () => {
    if (shell) return;
    try {
      const list = await api.listAgentTerminals(team.id);
      const map: Record<string, AgentTerminalStatus> = {};
      for (const st of list) map[st.agent_id] = st;
      setStatuses(map);
    } catch {
      // status polling is best-effort
    }
  }, [team.id, shell]);

  useEffect(() => {
    if (shell) return;
    if (
      localAgents.length > 0 &&
      (!selectedAgentId || !localAgents.some((a) => a.id === selectedAgentId))
    ) {
      onSelectAgent(localAgents[0].id);
    }
  }, [selectedAgentId, localAgents, onSelectAgent, shell]);

  useEffect(() => {
    if (shell) return;
    void refreshStatuses();
    const timer = window.setInterval(() => {
      void refreshStatuses();
    }, 10000);
    return () => window.clearInterval(timer);
  }, [refreshStatuses, shell]);

  useEffect(() => {
    if (!shell) {
      setShellsLoading(false);
      return;
    }
    let cancelled = false;
    setShellsLoading(true);
    api
      .listTerminalShells()
      .then((info) => {
        if (cancelled) return;
        const available = (info.shells || []).filter((item) => item.available);
        setShells(available);
        setShellId((prev) => {
          if (prev && available.some((item) => item.id === prev)) return prev;
          return info.default_id || available[0]?.id || '';
        });
      })
      .catch((err) => {
        if (!cancelled) {
          setShells([]);
          setShellId('');
          setError((err as Error).message);
        }
      })
      .finally(() => {
        if (!cancelled) setShellsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [shell]);

  useEffect(() => {
    if (!shell || !shellId) return;
    try {
      localStorage.setItem(TERMINAL_SHELL_STORAGE_KEY, shellId);
    } catch {
      // storage may be unavailable
    }
  }, [shell, shellId]);

  // Create the xterm instance once.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const term = new Terminal({
      cursorBlink: true,
      fontFamily:
        'ui-monospace, "Cascadia Code", "SFMono-Regular", Consolas, "Liberation Mono", Menlo, monospace',
      fontSize: 12.5,
      lineHeight: 1.3,
      scrollback: 8000,
      theme: theme === 'dark' ? DARK_THEME : LIGHT_THEME,
      allowProposedApi: true,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    termRef.current = term;
    fitRef.current = fit;

    const send = (msg: Record<string, unknown>) => {
      const ws = wsRef.current;
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify(msg));
      }
    };

    const dataDisposable = term.onData((data) => {
      send({ type: 'input', data: encodeText(data) });
    });
    const resizeDisposable = term.onResize(({ cols, rows }) => {
      send({ type: 'resize', cols, rows });
    });

    const observer = new ResizeObserver(() => {
      window.requestAnimationFrame(() => {
        try {
          fit.fit();
        } catch {
          // ignore transient layout failures
        }
      });
    });
    observer.observe(el);
    window.requestAnimationFrame(() => {
      try {
        fit.fit();
      } catch {
        // ignore
      }
    });

    return () => {
      observer.disconnect();
      dataDisposable.dispose();
      resizeDisposable.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
    // The terminal instance is intentionally created once; theme is updated below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const term = termRef.current;
    if (term) {
      term.options.theme = theme === 'dark' ? DARK_THEME : LIGHT_THEME;
    }
  }, [theme]);

  // Connect to the selected agent terminal, or the generic team shell.
  const selectedId = selected?.id;
  useEffect(() => {
    if (!shell && !selectedId) return;
    if (shell && shellsLoading) return;
    const term = termRef.current;
    term?.reset();
    setConnState('connecting');
    setError('');
    if (shell) setShellStatus(undefined);

    const handleEvent = (ev: TerminalServerEvent) => {
      if (ev.type === 'state' && ev.status) {
        if (ev.status.running) term?.reset();
        if (shell) {
          setShellStatus(ev.status);
        } else {
          setStatuses((prev) => ({ ...prev, [ev.status!.agent_id]: ev.status! }));
        }
        return;
      }
      if (ev.type === 'history' && ev.data) {
        term?.reset();
        term?.write(decodeBase64(ev.data));
        return;
      }
      if (ev.type === 'output' && ev.data) {
        term?.write(decodeBase64(ev.data));
        return;
      }
      if (ev.type === 'exit') {
        if (ev.status) {
          if (shell) {
            setShellStatus(ev.status);
          } else {
            setStatuses((prev) => ({ ...prev, [ev.status!.agent_id]: ev.status! }));
          }
        }
        term?.write(
          `\r\n\x1b[90m[${isZh ? '进程已退出' : 'process exited'}${ev.exit_code !== undefined ? ` · code ${ev.exit_code}` : ''}]\x1b[0m\r\n`,
        );
        if (!shell) void refreshStatuses();
        return;
      }
      if (ev.type === 'error' && ev.error) {
        setError(ev.error);
      }
    };

    const ws = shell
      ? createTeamTerminalWebSocket(team.id, shellId, handleEvent)
      : createAgentTerminalWebSocket(team.id, selectedId!, handleEvent);
    wsRef.current = ws;
    ws.onopen = () => {
      setConnState('open');
      window.requestAnimationFrame(() => {
        try {
          fitRef.current?.fit();
        } catch {
          // ignore
        }
        const termNow = termRef.current;
        if (!termNow) return;
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', cols: termNow.cols, rows: termNow.rows }));
        }
      });
    };
    ws.onclose = () => {
      if (wsRef.current === ws) {
        setConnState('closed');
        void refreshStatuses();
      }
    };
    ws.onerror = () => {
      setConnState('closed');
    };

    return () => {
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      ws.close();
    };
  }, [team.id, selectedId, isZh, refreshStatuses, connectNonce, shell, shellId, shellsLoading]);

  const status = shell ? shellStatus : selected ? statuses[selected.id] : undefined;
  const running = Boolean(status?.running);

  const send = (msg: Record<string, unknown>) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(msg));
    }
  };

  const terminalSize = () => {
    const term = termRef.current;
    return { cols: term?.cols || 120, rows: term?.rows || 32 };
  };

  const startTerminal = () => {
    setError('');
    const { cols, rows } = terminalSize();
    send({ type: 'start', cols, rows });
  };

  const restartTerminal = () => {
    setError('');
    const { cols, rows } = terminalSize();
    send({ type: 'restart', cols, rows });
  };

  const stopTerminal = async () => {
    const confirmed = await confirmDialog({
      title: isZh ? '停止终端进程' : 'Stop Terminal Process',
      description: t('terminalConfirmStop'),
      confirmLabel: t('terminalStop'),
      tone: 'warning',
    });
    if (!confirmed) return;
    send({ type: 'stop' });
  };

  const clearTerminal = () => {
    termRef.current?.clear();
  };

  const formatRuntime = (rt?: string) => {
    switch (rt) {
      case 'claude_code':
        return 'Claude Code';
      case 'codex':
        return 'Codex';
      case 'custom_cmd':
        return isZh ? '自定义命令' : 'Custom';
      case 'acp':
        return 'ACP';
      case 'external':
        return isZh ? '外部接入' : 'External';
      default:
        return rt || '';
    }
  };

  const runningCount = localAgents.filter((a) => statuses[a.id]?.running).length;

  if (!shell && localAgents.length === 0) {
    return (
      <div className="flex h-full items-center justify-center rounded-2xl bg-white p-10 text-center dark:bg-slate-900">
        <div>
          <SquareTerminal className="mx-auto h-8 w-8 text-slate-300 dark:text-slate-600" />
          <p className="mt-3 text-sm font-medium text-slate-600 dark:text-slate-300">
            {t('terminalNoAgentsTitle')}
          </p>
          <p className="mt-1 text-xs text-slate-400 dark:text-slate-500">{t('terminalNoAgentsHint')}</p>
        </div>
      </div>
    );
  }

  return (
    <div
      className={`flex h-full min-h-0 flex-col gap-3 ${
        compact || hideAgentSelector || shell ? '' : 'lg:flex-row'
      }`}
    >
      {/* Agent selector (wide layout, agent terminal only) */}
      {!compact && !hideAgentSelector && !shell && (
        <aside className="flex shrink-0 gap-1.5 overflow-x-auto rounded-2xl bg-white p-2 lg:w-60 lg:flex-col lg:overflow-y-auto dark:bg-slate-900">
          <div className="hidden px-2 pb-1 pt-1 lg:block">
            <div className="text-xs font-bold text-slate-700 dark:text-slate-200">
              {t('terminalTitle')}
            </div>
            <div className="mt-0.5 text-[10px] text-slate-400 dark:text-slate-500">
              {runningCount > 0
                ? t('terminalRunningCount', { n: runningCount })
                : t('terminalSubtitle')}
            </div>
          </div>
          {localAgents.map((agent) => {
            const st = statuses[agent.id];
            const active = selected?.id === agent.id;
            return (
              <button
                key={agent.id}
                type="button"
                onClick={() => onSelectAgent(agent.id)}
                className={`flex w-full min-w-[150px] items-center gap-2 rounded-xl px-2.5 py-2 text-left text-xs transition lg:min-w-0 ${
                  active
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800'
                }`}
              >
                <span
                  className={`h-2 w-2 shrink-0 rounded-full ${
                    st?.running
                      ? 'bg-emerald-400'
                      : st?.exited_at
                        ? 'bg-amber-400'
                        : 'bg-slate-300 dark:bg-slate-600'
                  }`}
                />
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{agent.name}</span>
                  <span
                    className={`block truncate text-[10px] ${
                      active ? 'text-indigo-100' : 'text-slate-400 dark:text-slate-500'
                    }`}
                  >
                    {formatRuntime(agent.runtime_type)}
                    {st?.pid ? ` · PID ${st.pid}` : ''}
                  </span>
                </span>
              </button>
            );
          })}
        </aside>
      )}

      {/* Terminal surface */}
      <section className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-2xl bg-white dark:bg-slate-900">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <SquareTerminal className="h-4 w-4 shrink-0 text-slate-400" />
              {shell ? (
                <div className="flex min-w-0 items-center gap-1.5">
                  <span className="truncate text-sm font-semibold text-slate-800 dark:text-slate-100">
                    {t('terminalShellTitle')}
                  </span>
                  {shells.length > 1 && (
                    <PopupSelect
                      value={shellId}
                      options={shells.map((item) => ({
                        value: item.id,
                        label: item.label,
                      }))}
                      onChange={setShellId}
                      ariaLabel={t('terminalShellSelect')}
                      title={t('terminalShellSelect')}
                      className="max-w-[9rem] rounded-lg bg-slate-100 px-2 py-1 text-[11px] font-medium text-slate-700 dark:bg-slate-800 dark:text-slate-200"
                    />
                  )}
                </div>
              ) : compact && !hideAgentSelector ? (
                <PopupSelect
                  value={selected?.id || ''}
                  options={localAgents.map((agent) => ({
                    value: agent.id,
                    label: agent.name,
                  }))}
                  onChange={onSelectAgent}
                  ariaLabel={isZh ? '选择终端成员' : 'Select terminal member'}
                  className="max-w-[9.5rem] rounded-lg bg-slate-100 px-2 py-1 text-xs font-semibold text-slate-800 dark:bg-slate-800 dark:text-slate-100"
                />
              ) : (
                <span className="truncate text-sm font-semibold text-slate-800 dark:text-slate-100">
                  {selected?.name}
                </span>
              )}
              <span
                className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                  running
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300'
                    : status?.exited_at
                      ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/60 dark:text-amber-300'
                      : 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'
                }`}
              >
                {running
                  ? t('terminalStatusRunning')
                  : status?.exited_at
                    ? t('terminalStatusExited')
                    : t('terminalStatusStopped')}
              </span>
              {connState !== 'open' && (
                <span className="inline-flex items-center gap-1 text-[10px] text-amber-600 dark:text-amber-400">
                  <WifiOff className="h-3 w-3" />
                  {connState === 'connecting' ? t('terminalConnecting') : t('terminalDisconnected')}
                </span>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {running ? (
              <>
                <button
                  type="button"
                  onClick={restartTerminal}
                  disabled={connState !== 'open'}
                  title={t('terminalRestart')}
                  className={`inline-flex items-center gap-1 rounded-lg bg-slate-100 py-1.5 text-[11px] font-medium text-slate-600 transition hover:bg-slate-200 disabled:opacity-50 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700 ${
                    compact ? 'px-1.5' : 'px-2.5'
                  }`}
                >
                  <RotateCw className="h-3 w-3" />
                  {!compact && t('terminalRestart')}
                </button>
                <button
                  type="button"
                  onClick={stopTerminal}
                  disabled={connState !== 'open'}
                  title={t('terminalStop')}
                  className={`inline-flex items-center gap-1 rounded-lg bg-rose-50 py-1.5 text-[11px] font-medium text-rose-700 transition hover:bg-rose-100 disabled:opacity-50 dark:bg-rose-950/50 dark:text-rose-300 dark:hover:bg-rose-900/60 ${
                    compact ? 'px-1.5' : 'px-2.5'
                  }`}
                >
                  <CircleStop className="h-3 w-3" />
                  {!compact && t('terminalStop')}
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={startTerminal}
                disabled={connState !== 'open'}
                title={t('terminalStart')}
                className={`inline-flex items-center gap-1 rounded-lg bg-indigo-600 py-1.5 text-[11px] font-medium text-white transition hover:bg-indigo-700 disabled:opacity-50 ${
                  compact ? 'px-1.5' : 'px-2.5'
                }`}
              >
                <Play className="h-3 w-3" />
                {!compact && t('terminalStart')}
              </button>
            )}
            <button
              type="button"
              onClick={clearTerminal}
              title={t('terminalClear')}
              className={`inline-flex items-center gap-1 rounded-lg bg-slate-100 py-1.5 text-[11px] font-medium text-slate-600 transition hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700 ${
                compact ? 'px-1.5' : 'px-2.5'
              }`}
            >
              <Eraser className="h-3 w-3" />
              {!compact && t('terminalClear')}
            </button>
            {connState === 'closed' && (
              <button
                type="button"
                onClick={() => setConnectNonce((v) => v + 1)}
                title={t('terminalReconnect')}
                className={`inline-flex items-center gap-1 rounded-lg bg-amber-50 py-1.5 text-[11px] font-medium text-amber-700 transition hover:bg-amber-100 dark:bg-amber-950/50 dark:text-amber-300 dark:hover:bg-amber-900/60 ${
                  compact ? 'px-1.5' : 'px-2.5'
                }`}
              >
                <RefreshCw className="h-3 w-3" />
                {!compact && t('terminalReconnect')}
              </button>
            )}
          </div>
        </div>

        {error && (
          <div className="mx-4 mb-2 rounded-lg bg-rose-50 px-3 py-1.5 text-[11px] text-rose-700 dark:bg-rose-950/50 dark:text-rose-300">
            {error}
          </div>
        )}

        <div className="relative min-h-0 flex-1">
          <div
            ref={containerRef}
            className={`h-full w-full p-2 ${theme === 'dark' ? 'bg-[#0b0b0c]' : 'bg-white'}`}
          />
          {connState === 'connecting' && (
            <div className="absolute inset-0 z-10 flex flex-col items-center justify-center gap-2 bg-white/80 text-xs text-slate-500 backdrop-blur-[1px] dark:bg-slate-950/80 dark:text-slate-400">
              <Loader2 className="h-5 w-5 animate-spin" />
              {t('terminalConnecting')}
            </div>
          )}
          {connState === 'closed' && (
            <div className="absolute inset-0 z-10 flex flex-col items-center justify-center gap-3 bg-white/85 px-6 text-center backdrop-blur-[1px] dark:bg-slate-950/85">
              <WifiOff className="h-7 w-7 text-slate-300 dark:text-slate-600" />
              <p className="text-xs text-slate-500 dark:text-slate-400">{t('terminalDisconnected')}</p>
              <button
                type="button"
                onClick={() => setConnectNonce((v) => v + 1)}
                className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-indigo-700"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t('terminalReconnect')}
              </button>
            </div>
          )}
          {connState === 'open' && !running && (
            <div className="absolute inset-0 z-10 flex flex-col items-center justify-center gap-3 bg-white/85 px-6 text-center backdrop-blur-[1px] dark:bg-slate-950/85">
              <SquareTerminal className="h-8 w-8 text-slate-300 dark:text-slate-600" />
              {status?.exited_at && (
                <p className="max-w-md text-xs text-slate-500 dark:text-slate-400">
                  {t('terminalExitedCode', { code: status.exit_code ?? -1 })}
                </p>
              )}
              {status?.error && (
                <p className="max-w-md text-[11px] text-rose-500 dark:text-rose-400">{status.error}</p>
              )}
              <button
                type="button"
                onClick={status?.exited_at ? restartTerminal : startTerminal}
                className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-indigo-700"
              >
                {status?.exited_at ? <RotateCw className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
                {status?.exited_at ? t('terminalRestart') : t('terminalStart')}
              </button>
            </div>
          )}
        </div>

        {status?.command && (
          <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 text-[10px] text-slate-400 dark:text-slate-500">
            <span
              className={`truncate font-mono ${compact ? 'w-full' : 'max-w-[60%]'}`}
              title={status.command}
            >
              {status.command}
            </span>
          </div>
        )}
      </section>
    </div>
  );
}
