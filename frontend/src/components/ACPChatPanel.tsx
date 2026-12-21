import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  Circle,
  CircleSlash,
  Clock,
  FileCode2,
  FileText,
  FolderInput,
  Globe,
  ListTodo,
  Loader2,
  Pencil,
  Search,
  Send,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
  Square,
  Terminal,
  Trash2,
  Wrench,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  ACPDiffBlock,
  ACPLocation,
  ACPPermissionOption,
  ACPPermissionRequest,
  ACPSessionState,
  Agent,
  AgentRun,
  DMSession,
  Message,
  RunLogChunk,
  Team,
} from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { MarkdownBody } from './CodeDocRenderer';
import { EntityAvatar } from './EntityAvatar';
import { PopupSelect } from './PopupSelect';

export function isClaudeCodeACPAgent(agent: Agent | null | undefined): boolean {
  if (!agent || agent.runtime_type !== 'acp') return false;
  const bin = (agent.binary_path || '').toLowerCase();
  if (bin.includes('claude-code-acp') || bin.includes('claude-agent-acp')) {
    return true;
  }
  for (const arg of agent.extra_args || []) {
    const lower = (arg || '').toLowerCase();
    if (lower.includes('claude-code-acp') || lower.includes('claude-agent-acp')) {
      return true;
    }
  }
  return false;
}

export function isACPChatAgent(
  agent: Agent | null | undefined,
  acpState?: ACPSessionState | null,
): boolean {
  if (!agent || agent.runtime_type !== 'acp') return false;
  if (acpState?.profile && acpState.profile.id !== 'none') {
    return Boolean(acpState.profile.supports_interactive_chat);
  }
  return true;
}

interface Props {
  team: Team;
  agent: Agent;
  dmSession: DMSession | null;
  messages: Message[];
  runs: AgentRun[];
  liveLogs: Record<string, RunLogChunk[]>;
  pendingPermissions: ACPPermissionRequest[];
  acpState: ACPSessionState | null;
  onAcpStateChange?: (state: ACPSessionState) => void;
  onRefreshAcpState: () => void;
  onRefresh: () => void;
}

type ACPEventKind = 'message' | 'thought' | 'tool' | 'plan' | 'permission' | 'system' | 'stderr';

interface PlanEntry {
  content: string;
  status: string;
  priority: string;
}

interface ParsedEventItem {
  key: string;
  type: ACPEventKind;
  timestamp: string;
  text: string;
  delta?: boolean;
  title?: string;
  toolKind?: string;
  status?: string;
  command?: string;
  commandDescription?: string;
  locations?: ACPLocation[];
  diffs?: ACPDiffBlock[];
  contentText?: string;
  rawInput?: unknown;
  rawOutput?: unknown;
  entries?: PlanEntry[];
  permissionId?: string;
  permissionOptions?: ACPPermissionOption[];
  permissionOutcome?: string;
  selectedOptionId?: string;
  selectedLabel?: string;
}

function metaString(meta: Record<string, unknown> | undefined, ...keys: string[]): string {
  if (!meta) return '';
  for (const key of keys) {
    const value = meta[key];
    if (typeof value === 'string' && value) return value;
  }
  return '';
}

function metaValue(meta: Record<string, unknown> | undefined, ...keys: string[]): unknown {
  if (!meta) return undefined;
  for (const key of keys) {
    if (meta[key] !== undefined && meta[key] !== null) return meta[key];
  }
  return undefined;
}

function parseLocations(value: unknown): ACPLocation[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((raw) => {
    if (!raw || typeof raw !== 'object') return [];
    const rec = raw as Record<string, unknown>;
    if (typeof rec.path !== 'string' || !rec.path.trim()) return [];
    return [
      {
        path: rec.path,
        line: typeof rec.line === 'number' ? rec.line : undefined,
      },
    ];
  });
}

function parseDiffs(value: unknown): ACPDiffBlock[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((raw) => {
    if (!raw || typeof raw !== 'object') return [];
    const rec = raw as Record<string, unknown>;
    const newText = typeof rec.new_text === 'string' ? rec.new_text : typeof rec.newText === 'string' ? rec.newText : '';
    const oldText = typeof rec.old_text === 'string' ? rec.old_text : typeof rec.oldText === 'string' ? rec.oldText : '';
    const path = typeof rec.path === 'string' ? rec.path : '';
    if (!path && !oldText && !newText) return [];
    return [
      {
        path,
        old_text: oldText,
        new_text: newText,
        is_new: Boolean(rec.is_new),
      },
    ];
  });
}

function parsePermissionOptions(value: unknown): ACPPermissionOption[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((raw) => {
    if (!raw || typeof raw !== 'object') return [];
    const rec = raw as Record<string, unknown>;
    const optionId =
      typeof rec.option_id === 'string'
        ? rec.option_id
        : typeof rec.optionId === 'string'
          ? rec.optionId
          : '';
    if (!optionId) return [];
    return [
      {
        option_id: optionId,
        name: typeof rec.name === 'string' ? rec.name : optionId,
        kind: typeof rec.kind === 'string' ? rec.kind : '',
      },
    ];
  });
}

function parsePlanEntries(value: unknown): PlanEntry[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((raw) => {
    if (!raw || typeof raw !== 'object') return [];
    const rec = raw as Record<string, unknown>;
    if (typeof rec.content !== 'string' || !rec.content.trim()) return [];
    return [
      {
        content: rec.content,
        status: typeof rec.status === 'string' ? rec.status : '',
        priority: typeof rec.priority === 'string' ? rec.priority : '',
      },
    ];
  });
}

function resolveKind(entry: RunLogChunk): ACPEventKind {
  const kind = (entry.kind || '').toLowerCase();
  if (
    kind === 'message' ||
    kind === 'thought' ||
    kind === 'tool' ||
    kind === 'plan' ||
    kind === 'permission' ||
    kind === 'system' ||
    kind === 'stderr'
  ) {
    return kind;
  }
  if (entry.stream === 'stderr') return 'stderr';
  if (entry.stream === 'system') return 'system';
  return 'message';
}

function buildTurnItems(entries: RunLogChunk[]): ParsedEventItem[] {
  const items: ParsedEventItem[] = [];
  const toolIndex = new Map<string, number>();
  const permIndex = new Map<string, number>();
  let planIndex = -1;

  entries.forEach((entry, index) => {
    const kind = resolveKind(entry);
    const text = entry.text || '';

    if (kind === 'message' || kind === 'thought') {
      if (!text) return;
      const delta = entry.meta?.delta === true;
      const last = items[items.length - 1];
      if (last && last.type === kind) {
        if (kind === 'thought' || (last.delta && delta)) {
          last.text += text;
        } else {
          last.text += (last.text ? '\n' : '') + text;
        }
        last.delta = delta;
        last.timestamp = entry.timestamp;
        return;
      }
      items.push({
        key: `${kind}-${index}`,
        type: kind,
        text,
        delta,
        timestamp: entry.timestamp,
      });
      return;
    }

    if (kind === 'tool') {
      const meta = entry.meta;
      const id = metaString(meta, 'tool_call_id', 'toolCallId');
      const title = metaString(meta, 'title') || text;
      const status = metaString(meta, 'status');
      const toolKind = metaString(meta, 'tool_kind', 'toolKind');
      const command = metaString(meta, 'command');
      const commandDescription = metaString(meta, 'command_description');
      const contentText = metaString(meta, 'content_text');
      const locations = parseLocations(metaValue(meta, 'locations'));
      const diffs = parseDiffs(metaValue(meta, 'diffs'));
      const rawInput = metaValue(meta, 'raw_input', 'rawInput');
      const rawOutput = metaValue(meta, 'raw_output', 'rawOutput');

      const existing = id ? toolIndex.get(id) : undefined;
      if (existing !== undefined) {
        const item = items[existing];
        if (title) item.title = title;
        if (status) item.status = status;
        if (toolKind) item.toolKind = toolKind;
        if (command) item.command = command;
        if (commandDescription) item.commandDescription = commandDescription;
        if (contentText) item.contentText = contentText;
        if (locations.length > 0) item.locations = locations;
        if (diffs.length > 0) item.diffs = diffs;
        if (rawInput !== undefined) item.rawInput = rawInput;
        if (rawOutput !== undefined) item.rawOutput = rawOutput;
        item.timestamp = entry.timestamp;
        return;
      }

      const itemIdx = items.length;
      if (id) toolIndex.set(id, itemIdx);
      items.push({
        key: id ? `tool-${id}` : `tool-${index}`,
        type: 'tool',
        text: title,
        title: title || toolKind || 'Tool',
        toolKind,
        status,
        command,
        commandDescription,
        locations,
        diffs,
        contentText,
        rawInput,
        rawOutput,
        timestamp: entry.timestamp,
      });
      return;
    }

    if (kind === 'permission') {
      const meta = entry.meta;
      const permId = metaString(meta, 'permission_id');
      const title = metaString(meta, 'title') || text;
      const toolKind = metaString(meta, 'tool_kind');
      const status = metaString(meta, 'status') || 'pending';
      const outcome = metaString(meta, 'outcome');
      const selectedOptionId = metaString(meta, 'selected_option_id');
      const selectedLabel = metaString(meta, 'selected_label');
      const command = metaString(meta, 'command');
      const locations = parseLocations(metaValue(meta, 'locations'));
      const diffs = parseDiffs(metaValue(meta, 'diffs'));
      const rawInput = metaValue(meta, 'raw_input');
      const options = parsePermissionOptions(metaValue(meta, 'options'));

      const existing = permId ? permIndex.get(permId) : undefined;
      if (existing !== undefined) {
        const item = items[existing];
        if (title) item.title = title;
        if (toolKind) item.toolKind = toolKind;
        if (status) item.status = status;
        if (outcome) item.permissionOutcome = outcome;
        if (selectedOptionId) item.selectedOptionId = selectedOptionId;
        if (selectedLabel) item.selectedLabel = selectedLabel;
        if (command) item.command = command;
        if (locations.length > 0) item.locations = locations;
        if (diffs.length > 0) item.diffs = diffs;
        if (rawInput !== undefined) item.rawInput = rawInput;
        if (options.length > 0) item.permissionOptions = options;
        item.timestamp = entry.timestamp;
        return;
      }

      const itemIdx = items.length;
      if (permId) permIndex.set(permId, itemIdx);
      items.push({
        key: permId ? `perm-${permId}` : `perm-${index}`,
        type: 'permission',
        text: title,
        title,
        toolKind,
        status,
        command,
        locations,
        diffs,
        rawInput,
        permissionId: permId,
        permissionOptions: options,
        permissionOutcome: outcome,
        selectedOptionId,
        selectedLabel,
        timestamp: entry.timestamp,
      });
      return;
    }

    if (kind === 'plan') {
      const parsed = parsePlanEntries(entry.meta?.entries);
      if (planIndex >= 0 && items[planIndex]?.type === 'plan') {
        items[planIndex].entries = parsed;
        items[planIndex].timestamp = entry.timestamp;
        return;
      }
      planIndex = items.length;
      items.push({
        key: `plan-${index}`,
        type: 'plan',
        text,
        entries: parsed,
        timestamp: entry.timestamp,
      });
      return;
    }

    if (kind === 'stderr' && text.trim()) {
      items.push({
        key: `stderr-${index}`,
        type: 'stderr',
        text,
        timestamp: entry.timestamp,
      });
    }
  });

  return items;
}

interface DiffLine {
  kind: 'context' | 'add' | 'remove';
  text: string;
}

function computeSimpleDiff(oldText: string, newText: string, isNew?: boolean): {
  lines: DiffLine[];
  added: number;
  removed: number;
} {
  const newLines = newText === '' ? [] : newText.replace(/\r\n/g, '\n').split('\n');
  if (isNew || !oldText) {
    return {
      lines: newLines.slice(0, 200).map((line) => ({ kind: 'add', text: line })),
      added: newLines.length,
      removed: 0,
    };
  }
  const oldLines = oldText.replace(/\r\n/g, '\n').split('\n');

  // Trim common prefix and suffix for crisp hunks without heavy O(N*M) memory.
  let prefix = 0;
  while (prefix < oldLines.length && prefix < newLines.length && oldLines[prefix] === newLines[prefix]) {
    prefix += 1;
  }
  let suffix = 0;
  while (
    suffix < oldLines.length - prefix &&
    suffix < newLines.length - prefix &&
    oldLines[oldLines.length - 1 - suffix] === newLines[newLines.length - 1 - suffix]
  ) {
    suffix += 1;
  }

  const oldMid = oldLines.slice(prefix, oldLines.length - suffix);
  const newMid = newLines.slice(prefix, newLines.length - suffix);

  const lines: DiffLine[] = [];
  const contextBefore = oldLines.slice(Math.max(0, prefix - 2), prefix);
  contextBefore.forEach((l) => lines.push({ kind: 'context', text: l }));

  if (oldMid.length * newMid.length <= 40000) {
    const m = oldMid.length;
    const n = newMid.length;
    const dp: number[][] = Array.from({ length: m + 1 }, () => new Array<number>(n + 1).fill(0));
    for (let i = m - 1; i >= 0; i -= 1) {
      for (let j = n - 1; j >= 0; j -= 1) {
        dp[i][j] =
          oldMid[i] === newMid[j]
            ? dp[i + 1][j + 1] + 1
            : Math.max(dp[i + 1][j], dp[i][j + 1]);
      }
    }
    let i = 0;
    let j = 0;
    while (i < m && j < n) {
      if (oldMid[i] === newMid[j]) {
        lines.push({ kind: 'context', text: oldMid[i] });
        i += 1;
        j += 1;
      } else if (dp[i + 1][j] >= dp[i][j + 1]) {
        lines.push({ kind: 'remove', text: oldMid[i] });
        i += 1;
      } else {
        lines.push({ kind: 'add', text: newMid[j] });
        j += 1;
      }
    }
    while (i < m) {
      lines.push({ kind: 'remove', text: oldMid[i] });
      i += 1;
    }
    while (j < n) {
      lines.push({ kind: 'add', text: newMid[j] });
      j += 1;
    }
  } else {
    oldMid.forEach((l) => lines.push({ kind: 'remove', text: l }));
    newMid.forEach((l) => lines.push({ kind: 'add', text: l }));
  }

  const contextAfter = oldLines.slice(oldLines.length - suffix, oldLines.length - suffix + 2);
  contextAfter.forEach((l) => lines.push({ kind: 'context', text: l }));

  let added = 0;
  let removed = 0;
  for (const l of lines) {
    if (l.kind === 'add') added += 1;
    else if (l.kind === 'remove') removed += 1;
  }
  return { lines: lines.slice(0, 240), added, removed };
}

function InlineDiffView({ diff, defaultOpen = true }: { diff: ACPDiffBlock; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen);
  const computed = useMemo(
    () => computeSimpleDiff(diff.old_text || '', diff.new_text || '', diff.is_new),
    [diff.old_text, diff.new_text, diff.is_new],
  );

  return (
    <div className="overflow-hidden rounded-lg border border-slate-200/80 bg-white dark:border-slate-700/80 dark:bg-slate-950/70">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 bg-slate-50/90 px-2.5 py-1.5 text-left text-[11px] hover:bg-slate-100/80 dark:bg-slate-900/80 dark:hover:bg-slate-800/80"
      >
        <FileCode2 className="h-3.5 w-3.5 shrink-0 text-indigo-500" />
        <span className="min-w-0 flex-1 truncate font-mono text-slate-700 dark:text-slate-200">
          {diff.path || 'file'}
        </span>
        <span className="flex shrink-0 items-center gap-1.5 font-mono text-[10px]">
          {computed.added > 0 && <span className="text-emerald-600 dark:text-emerald-400">+{computed.added}</span>}
          {computed.removed > 0 && <span className="text-rose-600 dark:text-rose-400">-{computed.removed}</span>}
        </span>
        <ChevronDown className={`h-3.5 w-3.5 shrink-0 text-slate-400 transition ${open ? 'rotate-180' : ''}`} />
      </button>
      {open && (
        <div className="max-h-72 overflow-auto font-mono text-[11px] leading-5">
          {computed.lines.map((line, idx) => (
            <div
              key={idx}
              className={`whitespace-pre-wrap break-all px-2.5 ${
                line.kind === 'add'
                  ? 'bg-emerald-50/90 text-emerald-900 dark:bg-emerald-950/45 dark:text-emerald-200'
                  : line.kind === 'remove'
                    ? 'bg-rose-50/90 text-rose-900 dark:bg-rose-950/45 dark:text-rose-200'
                    : 'text-slate-600 dark:text-slate-400'
              }`}
            >
              <span className="mr-2 inline-block w-3 select-none opacity-60">
                {line.kind === 'add' ? '+' : line.kind === 'remove' ? '-' : ' '}
              </span>
              {line.text}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function ToolKindIcon({ kind }: { kind?: string }) {
  switch ((kind || '').toLowerCase()) {
    case 'read':
      return <FileText className="h-3.5 w-3.5 shrink-0 text-sky-500" />;
    case 'edit':
      return <Pencil className="h-3.5 w-3.5 shrink-0 text-amber-500" />;
    case 'delete':
      return <Trash2 className="h-3.5 w-3.5 shrink-0 text-rose-500" />;
    case 'move':
      return <FolderInput className="h-3.5 w-3.5 shrink-0 text-amber-500" />;
    case 'search':
      return <Search className="h-3.5 w-3.5 shrink-0 text-indigo-500" />;
    case 'execute':
      return <Terminal className="h-3.5 w-3.5 shrink-0 text-emerald-500" />;
    case 'fetch':
      return <Globe className="h-3.5 w-3.5 shrink-0 text-cyan-500" />;
    case 'think':
      return <Brain className="h-3.5 w-3.5 shrink-0 text-violet-500" />;
    default:
      return <Wrench className="h-3.5 w-3.5 shrink-0 text-slate-400" />;
  }
}

function ToolStatusBadge({ status, isZh }: { status?: string; isZh: boolean }) {
  switch ((status || '').toLowerCase()) {
    case 'completed':
      return <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-500" />;
    case 'failed':
      return <XCircle className="h-3.5 w-3.5 shrink-0 text-rose-500" />;
    case 'canceled':
    case 'cancelled':
      return <CircleSlash className="h-3.5 w-3.5 shrink-0 text-slate-400" />;
    case 'in_progress':
      return (
        <span className="inline-flex items-center gap-1 text-[10px] text-indigo-600 dark:text-indigo-400">
          <Loader2 className="h-3 w-3 animate-spin" />
          {isZh ? '执行中' : 'Running'}
        </span>
      );
    case 'pending':
      return <Clock className="h-3.5 w-3.5 shrink-0 text-amber-500" />;
    default:
      return null;
  }
}

function formatJson(value: unknown): string {
  if (typeof value === 'string') return value;
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

function ToolCallCard({
  item,
  isZh,
  defaultOpen = false,
}: {
  item: ParsedEventItem;
  isZh: boolean;
  defaultOpen?: boolean;
}) {
  const hasDiffs = Boolean(item.diffs && item.diffs.length > 0);
  const hasDetails = Boolean(
    item.command ||
      hasDiffs ||
      item.contentText ||
      item.rawInput !== undefined ||
      item.rawOutput !== undefined ||
      (item.locations && item.locations.length > 0),
  );
  const [open, setOpen] = useState(defaultOpen && hasDetails);
  const [showRaw, setShowRaw] = useState(false);

  return (
    <div className="overflow-hidden rounded-xl border border-slate-200/70 bg-slate-50/70 dark:border-slate-800 dark:bg-slate-900/70">
      <button
        type="button"
        onClick={() => hasDetails && setOpen((v) => !v)}
        className={`flex w-full items-center gap-2 px-3 py-2 text-left text-xs ${
          hasDetails ? 'hover:bg-slate-100/70 dark:hover:bg-slate-800/60' : 'cursor-default'
        }`}
      >
        <ToolKindIcon kind={item.toolKind} />
        <span className="min-w-0 flex-1 truncate font-medium text-slate-800 dark:text-slate-100">
          {item.title || item.toolKind || 'Tool'}
        </span>
        {item.locations && item.locations.length > 0 && (
          <span className="hidden max-w-[200px] truncate rounded bg-white/80 px-1.5 py-0.5 font-mono text-[10px] text-slate-500 sm:inline dark:bg-slate-800 dark:text-slate-400">
            {item.locations[0].path.split(/[/\\]/).pop()}
            {item.locations[0].line ? `:${item.locations[0].line}` : ''}
          </span>
        )}
        <ToolStatusBadge status={item.status} isZh={isZh} />
        {hasDetails && (
          <ChevronDown className={`h-3.5 w-3.5 shrink-0 text-slate-400 transition ${open ? 'rotate-180' : ''}`} />
        )}
      </button>

      {open && hasDetails && (
        <div className="space-y-2 border-t border-slate-200/60 px-3 py-2.5 dark:border-slate-800">
          {item.command && (
            <div className="rounded-lg bg-slate-900 px-3 py-2 font-mono text-[11px] text-emerald-300 dark:bg-slate-950">
              <span className="mr-1.5 select-none text-slate-500">$</span>
              <span className="whitespace-pre-wrap break-all">{item.command}</span>
            </div>
          )}

          {item.diffs && item.diffs.length > 0 && (
            <div className="space-y-2">
              {item.diffs.map((d, idx) => (
                <InlineDiffView key={`${d.path}-${idx}`} diff={d} defaultOpen />
              ))}
            </div>
          )}

          {item.contentText && (
            <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-white/90 p-2.5 font-mono text-[11px] text-slate-700 dark:bg-slate-950/70 dark:text-slate-300">
              {item.contentText}
            </pre>
          )}

          {(item.rawInput !== undefined || item.rawOutput !== undefined) && (
            <div>
              <button
                type="button"
                onClick={() => setShowRaw((v) => !v)}
                className="text-[10px] font-medium text-slate-400 hover:text-slate-600 dark:hover:text-slate-200"
              >
                {showRaw
                  ? isZh
                    ? '隐藏原始数据'
                    : 'Hide raw payload'
                  : isZh
                    ? '查看输入/输出'
                    : 'Inspect input/output'}
              </button>
              {showRaw && (
                <div className="mt-1.5 space-y-1.5">
                  {item.rawInput !== undefined && (
                    <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-white p-2 font-mono text-[10px] text-slate-600 dark:bg-slate-950 dark:text-slate-300">
                      {formatJson(item.rawInput)}
                    </pre>
                  )}
                  {item.rawOutput !== undefined && (
                    <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-white p-2 font-mono text-[10px] text-slate-600 dark:bg-slate-950 dark:text-slate-300">
                      {formatJson(item.rawOutput)}
                    </pre>
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function PermissionCard({
  perm,
  isZh,
  busyId,
  onRespond,
}: {
  perm: {
    id: string;
    title: string;
    toolKind?: string;
    command?: string;
    locations?: ACPLocation[];
    diffs?: ACPDiffBlock[];
    rawInput?: unknown;
    options: ACPPermissionOption[];
    status: string;
    outcome?: string;
    selectedLabel?: string;
  };
  isZh: boolean;
  busyId: string | null;
  onRespond: (permissionId: string, outcome: 'selected' | 'cancelled', optionId?: string) => void;
}) {
  const isPending = perm.status === 'pending';
  const isBusy = busyId === perm.id;

  if (!isPending) {
    const allowed = perm.outcome === 'selected' && !perm.selectedLabel?.toLowerCase().includes('reject') && !perm.selectedLabel?.toLowerCase().includes('deny');
    return (
      <div className="flex items-center gap-2 rounded-xl bg-slate-50 px-3 py-2 text-xs text-slate-600 dark:bg-slate-800/50 dark:text-slate-300">
        {allowed ? (
          <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
        ) : (
          <ShieldX className="h-3.5 w-3.5 shrink-0 text-rose-500" />
        )}
        <span className="min-w-0 flex-1 truncate font-medium">{perm.title}</span>
        <span className="shrink-0 rounded-md bg-white px-2 py-0.5 text-[10px] font-medium text-slate-600 dark:bg-slate-900 dark:text-slate-300">
          {perm.selectedLabel || (perm.outcome === 'cancelled' ? (isZh ? '已取消' : 'Cancelled') : perm.status)}
        </span>
      </div>
    );
  }

  return (
    <div className="overflow-hidden rounded-xl border border-amber-300/80 bg-amber-50/70 shadow-xs dark:border-amber-700/60 dark:bg-amber-950/30">
      <div className="flex items-center gap-2 border-b border-amber-200/70 px-3.5 py-2.5 dark:border-amber-800/50">
        <ShieldAlert className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
        <span className="text-xs font-semibold text-amber-950 dark:text-amber-100">
          {isZh ? '权限审批' : 'Permission Request'}
        </span>
        <span className="min-w-0 flex-1 truncate text-xs text-amber-800 dark:text-amber-200">
          {perm.title}
        </span>
        {perm.toolKind && (
          <span className="rounded bg-amber-100 px-1.5 py-0.5 font-mono text-[10px] text-amber-800 dark:bg-amber-900/60 dark:text-amber-200">
            {perm.toolKind}
          </span>
        )}
      </div>

      <div className="space-y-2.5 px-3.5 py-3">
        {perm.command && (
          <div className="rounded-lg bg-slate-900 px-3 py-2 font-mono text-[11px] text-emerald-300 dark:bg-slate-950">
            <span className="mr-1.5 select-none text-slate-500">$</span>
            <span className="whitespace-pre-wrap break-all">{perm.command}</span>
          </div>
        )}

        {perm.diffs && perm.diffs.length > 0 && (
          <div className="space-y-2">
            {perm.diffs.map((d, idx) => (
              <InlineDiffView key={`${d.path}-${idx}`} diff={d} defaultOpen />
            ))}
          </div>
        )}

        {!perm.command && (!perm.diffs || perm.diffs.length === 0) && perm.rawInput !== undefined && (
          <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-white/90 p-2 font-mono text-[10px] text-slate-700 dark:bg-slate-950/70 dark:text-slate-300">
            {formatJson(perm.rawInput)}
          </pre>
        )}

        <div className="flex flex-wrap items-center gap-2 pt-0.5">
          {perm.options.map((opt) => {
            const isAllow = opt.kind === 'allow_once' || opt.kind === 'allow_always';
            const isReject = opt.kind === 'reject_once' || opt.kind === 'reject_always';
            return (
              <button
                key={opt.option_id}
                type="button"
                disabled={Boolean(busyId)}
                onClick={() => onRespond(perm.id, 'selected', opt.option_id)}
                className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition disabled:opacity-50 ${
                  opt.kind === 'allow_once'
                    ? 'bg-indigo-600 text-white hover:bg-indigo-700'
                    : isAllow
                      ? 'bg-emerald-600 text-white hover:bg-emerald-700'
                      : isReject
                        ? 'bg-rose-600 text-white hover:bg-rose-700'
                        : 'bg-white text-slate-700 hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700'
                }`}
              >
                {isBusy ? <Loader2 className="h-3 w-3 animate-spin" /> : isAllow ? <Check className="h-3 w-3" /> : null}
                {opt.name}
              </button>
            );
          })}
          <button
            type="button"
            disabled={Boolean(busyId)}
            onClick={() => onRespond(perm.id, 'cancelled')}
            className="rounded-lg bg-white/80 px-2.5 py-1.5 text-xs text-slate-600 transition hover:bg-white disabled:opacity-50 dark:bg-slate-900/70 dark:text-slate-300 dark:hover:bg-slate-800"
          >
            {isZh ? '取消' : 'Cancel'}
          </button>
        </div>
      </div>
    </div>
  );
}

function ThoughtAccordion({ text, isZh }: { text: string; isZh: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="rounded-xl bg-violet-50/60 dark:bg-violet-950/20">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[11px] font-medium text-violet-700 dark:text-violet-300"
      >
        <Brain className="h-3.5 w-3.5 shrink-0" />
        <span className="flex-1 truncate">{isZh ? '思考过程' : 'Thinking'}</span>
        <ChevronDown className={`h-3.5 w-3.5 shrink-0 transition ${open ? 'rotate-180' : ''}`} />
      </button>
      {open && (
        <div className="whitespace-pre-wrap break-words border-t border-violet-200/50 px-3 py-2 text-[11px] leading-relaxed text-violet-900/90 dark:border-violet-800/40 dark:text-violet-200/90">
          {text}
        </div>
      )}
    </div>
  );
}

function PlanCard({ entries, isZh }: { entries: PlanEntry[]; isZh: boolean }) {
  if (entries.length === 0) return null;
  const doneCount = entries.filter((e) => e.status === 'completed').length;
  return (
    <div className="rounded-xl border border-slate-200/70 bg-slate-50/70 px-3 py-2.5 dark:border-slate-800 dark:bg-slate-900/60">
      <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold text-slate-700 dark:text-slate-200">
        <span className="flex items-center gap-1.5">
          <ListTodo className="h-3.5 w-3.5 text-indigo-500" />
          {isZh ? '执行计划' : 'Plan'}
        </span>
        <span className="font-mono text-[10px] text-slate-400">
          {doneCount}/{entries.length}
        </span>
      </div>
      <div className="space-y-1">
        {entries.map((entry, idx) => (
          <div key={idx} className="flex items-start gap-2 text-xs text-slate-700 dark:text-slate-300">
            {entry.status === 'completed' ? (
              <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-500" />
            ) : entry.status === 'in_progress' ? (
              <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-indigo-500" />
            ) : (
              <Circle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-slate-300 dark:text-slate-600" />
            )}
            <span className={entry.status === 'completed' ? 'line-through opacity-60' : ''}>
              {entry.content}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}

type TurnSegment =
  | { type: 'steps'; key: string; items: ParsedEventItem[]; isTrailing: boolean }
  | { type: 'item'; key: string; item: ParsedEventItem };

function isWorkStepItem(item: ParsedEventItem): boolean {
  return item.type === 'thought' || item.type === 'tool' || item.type === 'plan';
}

function groupTurnItems(items: ParsedEventItem[]): TurnSegment[] {
  const segments: TurnSegment[] = [];
  let buffer: ParsedEventItem[] = [];

  const flush = (isTrailing: boolean) => {
    if (buffer.length === 0) return;
    segments.push({
      type: 'steps',
      key: `steps-${buffer[0].key}`,
      items: buffer,
      isTrailing,
    });
    buffer = [];
  };

  for (let i = 0; i < items.length; i += 1) {
    const item = items[i];
    if (isWorkStepItem(item)) {
      buffer.push(item);
    } else {
      flush(false);
      segments.push({ type: 'item', key: item.key, item });
    }
  }
  flush(true);
  return segments;
}

const AUTO_COLLAPSE_ACTIVE_STEP_THRESHOLD = 3;

function WorkStepsGroup({
  items,
  isActive,
  isZh,
}: {
  items: ParsedEventItem[];
  isActive: boolean;
  isZh: boolean;
}) {
  const [manualOpen, setManualOpen] = useState<boolean | null>(null);

  const autoOpen = isActive && items.length <= AUTO_COLLAPSE_ACTIVE_STEP_THRESHOLD;
  const open = manualOpen ?? autoOpen;

  let thoughtCount = 0;
  let toolCount = 0;
  let planCount = 0;
  let hasFailedTool = false;
  let hasInProgressTool = false;
  let latestLabel = '';

  for (const item of items) {
    if (item.type === 'thought') {
      thoughtCount += 1;
    } else if (item.type === 'tool') {
      toolCount += 1;
      const st = (item.status || '').toLowerCase();
      if (st === 'failed' || st === 'error') hasFailedTool = true;
      if (st === 'pending' || st === 'in_progress' || st === 'running') hasInProgressTool = true;
      latestLabel = item.title || item.command || item.text || latestLabel;
    } else if (item.type === 'plan') {
      planCount += 1;
    }
  }

  const parts: string[] = [];
  if (thoughtCount > 0) {
    parts.push(
      isZh ? `${thoughtCount} 次思考` : `${thoughtCount} ${thoughtCount === 1 ? 'thought' : 'thoughts'}`,
    );
  }
  if (toolCount > 0) {
    parts.push(
      isZh ? `${toolCount} 次工具调用` : `${toolCount} ${toolCount === 1 ? 'tool call' : 'tool calls'}`,
    );
  }
  if (planCount > 0) {
    parts.push(
      isZh ? `${planCount} 次计划` : `${planCount} ${planCount === 1 ? 'plan' : 'plans'}`,
    );
  }

  const working = isActive || hasInProgressTool;
  const summaryTitle = working
    ? isZh
      ? `执行中 · ${parts.join(' · ')}`
      : `Working · ${parts.join(' · ')}`
    : isZh
      ? `执行过程 · ${parts.join(' · ')}`
      : `Work steps · ${parts.join(' · ')}`;

  return (
    <div className="overflow-hidden rounded-xl border border-slate-200/70 bg-slate-50/50 dark:border-slate-800/80 dark:bg-slate-900/50">
      <button
        type="button"
        onClick={() => setManualOpen(!open)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 px-3 py-2 text-left text-[11px] font-medium text-slate-600 transition hover:bg-slate-100/70 dark:text-slate-300 dark:hover:bg-slate-800/60"
      >
        {working ? (
          <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-indigo-500" />
        ) : hasFailedTool ? (
          <XCircle className="h-3.5 w-3.5 shrink-0 text-rose-500" />
        ) : (
          <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
        )}
        <span className="shrink-0">{summaryTitle}</span>
        {!open && latestLabel && (
          <span className="min-w-0 flex-1 truncate font-normal text-slate-400 dark:text-slate-500">
            · {latestLabel}
          </span>
        )}
        {open && <span className="flex-1" />}
        <ChevronDown
          className={`h-3.5 w-3.5 shrink-0 text-slate-400 transition-transform ${
            open ? 'rotate-180' : ''
          }`}
        />
      </button>

      {open && (
        <div className="space-y-2 border-t border-slate-200/60 px-2.5 py-2.5 dark:border-slate-800/80">
          {items.map((item) => {
            if (item.type === 'thought') {
              return <ThoughtAccordion key={item.key} text={item.text} isZh={isZh} />;
            }
            if (item.type === 'plan') {
              return <PlanCard key={item.key} entries={item.entries || []} isZh={isZh} />;
            }
            return <ToolCallCard key={item.key} item={item} isZh={isZh} />;
          })}
        </div>
      )}
    </div>
  );
}

export function ACPChatPanel({
  team,
  agent,
  dmSession,
  messages,
  runs,
  liveLogs,
  pendingPermissions,
  acpState,
  onAcpStateChange,
  onRefreshAcpState,
  onRefresh,
}: Props) {
  const { lang, sendShortcut } = usePreferences();
  const isZh = lang === 'zh';

  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [switchingMode, setSwitchingMode] = useState(false);
  const [busyPermId, setBusyPermId] = useState<string | null>(null);
  const [error, setError] = useState('');
  const [historyLogs, setHistoryLogs] = useState<Record<string, RunLogChunk[]>>({});
  const fetchedRunsRef = useRef<Set<string>>(new Set());
  const scrollRef = useRef<HTMLDivElement>(null);

  const resetCutoffMs = useMemo(() => {
    if (!dmSession?.reset_at) return 0;
    const ms = new Date(dmSession.reset_at).getTime();
    return Number.isFinite(ms) ? ms : 0;
  }, [dmSession?.reset_at]);

  const nonAcpMessageIds = useMemo(() => {
    const ids = new Set<string>();
    for (const m of messages) {
      if (m.metadata?.interaction_mode !== 'acp_direct') {
        ids.add(m.id);
      }
    }
    return ids;
  }, [messages]);

  const sessionRuns = useMemo(() => {
    const filtered = runs.filter((r) => {
      if (r.agent_id !== agent.id) return false;
      if (r.channel_type && r.channel_type !== 'dm') return false;
      if (dmSession && r.dm_session_id && r.dm_session_id !== dmSession.id) return false;
      if (resetCutoffMs > 0 && new Date(r.created_at).getTime() < resetCutoffMs) return false;
      if (r.message_id && nonAcpMessageIds.has(r.message_id)) return false;
      return true;
    });
    return [...filtered].sort(
      (a, b) => new Date(a.created_at).getTime() - new Date(b.created_at).getTime(),
    );
  }, [runs, agent.id, dmSession, resetCutoffMs, nonAcpMessageIds]);

  const activeRun = useMemo(
    () =>
      [...sessionRuns]
        .reverse()
        .find((r) => r.status === 'running' || r.status === 'queued') || null,
    [sessionRuns],
  );

  // Fetch persisted structured logs for finished runs in this DM session.
  useEffect(() => {
    const toFetch = sessionRuns.filter(
      (r) =>
        r.status !== 'running' &&
        r.status !== 'queued' &&
        !liveLogs[r.id]?.length &&
        !historyLogs[r.id] &&
        !fetchedRunsRef.current.has(r.id),
    );
    if (toFetch.length === 0) return;

    toFetch.forEach((run) => {
      fetchedRunsRef.current.add(run.id);
      api
        .getAgentRunLogs(team.id, run.id)
        .then((res) => {
          setHistoryLogs((prev) => ({ ...prev, [run.id]: res.entries || [] }));
        })
        .catch(() => {
          // Leave empty on error so UI gracefully falls back to summary.
        });
    });
  }, [sessionRuns, liveLogs, historyLogs, team.id]);

  // Build chronological conversation turns pairing human DM messages with runs.
  const turns = useMemo(() => {
    const runByMessageId = new Map<string, AgentRun>();
    for (const run of sessionRuns) {
      if (run.message_id) {
        runByMessageId.set(run.message_id, run);
      }
    }

    const humanMsgs = messages.filter((m) => {
      if (m.sender_type !== 'human') return false;
      if (m.metadata?.interaction_mode !== 'acp_direct') return false;
      if (dmSession && m.dm_session_id && m.dm_session_id !== dmSession.id) return false;
      if (resetCutoffMs > 0 && new Date(m.created_at).getTime() < resetCutoffMs) return false;
      return true;
    });

    const matchedRunIds = new Set<string>();
    const result: Array<{ id: string; userMessage?: Message; run?: AgentRun; createdAt: number }> = [];

    for (const msg of humanMsgs) {
      const run = runByMessageId.get(msg.id);
      if (run) matchedRunIds.add(run.id);
      result.push({
        id: `msg-${msg.id}`,
        userMessage: msg,
        run,
        createdAt: new Date(msg.created_at).getTime(),
      });
    }

    for (const run of sessionRuns) {
      if (!matchedRunIds.has(run.id)) {
        result.push({
          id: `run-${run.id}`,
          run,
          createdAt: new Date(run.created_at).getTime(),
        });
      }
    }

    result.sort((a, b) => a.createdAt - b.createdAt);
    return result;
  }, [messages, sessionRuns, dmSession, resetCutoffMs]);

  const activePendingPerms = useMemo(
    () =>
      pendingPermissions.filter(
        (p) =>
          p.status === 'pending' &&
          p.agent_id === agent.id &&
          (!dmSession || !p.dm_session_id || p.dm_session_id === dmSession.id) &&
          (resetCutoffMs === 0 || new Date(p.created_at).getTime() >= resetCutoffMs),
      ),
    [pendingPermissions, agent.id, dmSession, resetCutoffMs],
  );

  // Auto-scroll to bottom when new events or permissions arrive.
  const activeLogCount = activeRun ? (liveLogs[activeRun.id] || []).length : 0;
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, [turns.length, activeLogCount, activePendingPerms.length]);

  const slashSuggestions = useMemo(() => {
    const cmds = acpState?.available_commands || [];
    if (!input.startsWith('/') || input.includes(' ') || cmds.length === 0) return [];
    const q = input.slice(1).toLowerCase();
    return cmds.filter((c) => c.name.toLowerCase().includes(q)).slice(0, 8);
  }, [input, acpState]);

  const handleSend = async () => {
    const trimmed = input.trim();
    if (!trimmed || sending) return;
    setSending(true);
    setError('');
    try {
      await api.sendMessage(team.id, {
        target_type: 'agent',
        target_agent_ids: [agent.id],
        dm_session_id: dmSession?.id,
        kind: 'task',
        title: '',
        body: trimmed,
        metadata: {
          interaction_mode: 'acp_direct',
        },
      });
      setInput('');
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSending(false);
    }
  };

  const handleStop = async () => {
    if (!activeRun || stopping) return;
    setStopping(true);
    setError('');
    try {
      await api.cancelAgentRun(team.id, activeRun.id);
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setStopping(false);
    }
  };

  const handleRespondPermission = async (
    permissionId: string,
    outcome: 'selected' | 'cancelled',
    optionId?: string,
  ) => {
    if (busyPermId) return;
    setBusyPermId(permissionId);
    setError('');
    try {
      await api.respondACPPermission(team.id, permissionId, {
        outcome,
        option_id: optionId,
      });
      onRefresh();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusyPermId(null);
    }
  };

  const handleModeChange = async (modeId: string) => {
    if (!modeId || switchingMode) return;
    setSwitchingMode(true);
    setError('');
    try {
      const updated = await api.setAgentACPMode(team.id, agent.id, {
        dm_session_id: dmSession?.id,
        mode_id: modeId,
      });
      onAcpStateChange?.(updated);
      onRefreshAcpState();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSwitchingMode(false);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (sendShortcut === 'enter') {
      if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        void handleSend();
      }
    } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      void handleSend();
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-white dark:bg-slate-950">
      {/* Scrollable interactive ACP timeline */}
      <div ref={scrollRef} className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4 sm:px-6">
        {turns.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 py-16 text-center text-slate-400 dark:text-slate-500">
            <EntityAvatar
              id={agent.id}
              name={agent.name}
              role={agent.role}
              online={agent.online}
              size="md"
            />
            <div className="text-sm font-semibold text-slate-700 dark:text-slate-200">
              {agent.name}
            </div>
            <span className="rounded-full bg-indigo-50 px-2.5 py-0.5 font-mono text-[11px] font-medium text-indigo-600 dark:bg-indigo-950/60 dark:text-indigo-300">
              {acpState?.profile.label || 'Claude Code ACP'}
            </span>
          </div>
        ) : (
          turns.map((turn) => {
            const run = turn.run;
            const rawChunks = run ? liveLogs[run.id] || historyLogs[run.id] || [] : [];
            const items = buildTurnItems(rawChunks);
            const isRunning = run?.status === 'running' || run?.status === 'queued';
            const runPendingPerms = run
              ? activePendingPerms.filter((p) => p.run_id === run.id)
              : [];

            // Avoid duplicating pending permission cards already present in items.
            const itemPermIds = new Set(
              items.filter((i) => i.type === 'permission' && i.permissionId).map((i) => i.permissionId!),
            );
            const extraPendingPerms = runPendingPerms.filter((p) => !itemPermIds.has(p.id));

            return (
              <div key={turn.id} className="mx-auto max-w-3xl space-y-3">
                {turn.userMessage && (
                  <div className="flex justify-end">
                    <div className="max-w-[85%] rounded-2xl rounded-tr-sm bg-indigo-600 px-4 py-2.5 text-sm text-white shadow-xs">
                      <div className="whitespace-pre-wrap break-words">{turn.userMessage.body}</div>
                    </div>
                  </div>
                )}

                {run && (
                  <div className="flex items-start gap-2.5">
                    <EntityAvatar
                      id={agent.id}
                      name={agent.name}
                      role={agent.role}
                      online={agent.online}
                      size="xs"
                    />
                    <div className="min-w-0 flex-1 space-y-2.5">
                      {groupTurnItems(items).map((segment) => {
                        if (segment.type === 'steps') {
                          return (
                            <WorkStepsGroup
                              key={segment.key}
                              items={segment.items}
                              isActive={Boolean(isRunning && segment.isTrailing)}
                              isZh={isZh}
                            />
                          );
                        }
                        const item = segment.item;
                        if (item.type === 'permission') {
                          const liveMatch = activePendingPerms.find((p) => p.id === item.permissionId);
                          return (
                            <PermissionCard
                              key={item.key}
                              perm={{
                                id: item.permissionId || item.key,
                                title: liveMatch?.title || item.title || item.text,
                                toolKind: liveMatch?.tool_kind || item.toolKind,
                                command: liveMatch?.command || item.command,
                                locations: liveMatch?.locations || item.locations,
                                diffs: liveMatch?.diffs || item.diffs,
                                rawInput: liveMatch?.raw_input ?? item.rawInput,
                                options: liveMatch?.options || item.permissionOptions || [],
                                status: liveMatch ? 'pending' : item.status || 'resolved',
                                outcome: item.permissionOutcome,
                                selectedLabel: item.selectedLabel,
                              }}
                              isZh={isZh}
                              busyId={busyPermId}
                              onRespond={handleRespondPermission}
                            />
                          );
                        }
                        if (item.type === 'stderr') {
                          return (
                            <pre
                              key={item.key}
                              className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-xl bg-rose-50 px-3 py-2 font-mono text-[11px] text-rose-700 dark:bg-rose-950/40 dark:text-rose-300"
                            >
                              {item.text}
                            </pre>
                          );
                        }
                        return (
                          <div
                            key={item.key}
                            className="rounded-2xl rounded-tl-sm bg-slate-50/80 px-4 py-3 text-sm text-slate-800 dark:bg-slate-900 dark:text-slate-100"
                          >
                            <MarkdownBody content={item.text} />
                          </div>
                        );
                      })}

                      {extraPendingPerms.map((perm) => (
                        <PermissionCard
                          key={perm.id}
                          perm={{
                            id: perm.id,
                            title: perm.title,
                            toolKind: perm.tool_kind,
                            command: perm.command,
                            locations: perm.locations,
                            diffs: perm.diffs,
                            rawInput: perm.raw_input,
                            options: perm.options,
                            status: perm.status,
                            outcome: perm.outcome,
                            selectedLabel: perm.selected_label,
                          }}
                          isZh={isZh}
                          busyId={busyPermId}
                          onRespond={handleRespondPermission}
                        />
                      ))}

                      {items.length === 0 && !isRunning && run.summary && (
                        <div className="rounded-2xl rounded-tl-sm bg-slate-50/80 px-4 py-3 text-sm text-slate-800 dark:bg-slate-900 dark:text-slate-100">
                          <MarkdownBody content={run.summary} />
                        </div>
                      )}

                      {isRunning && (
                        <div className="flex items-center gap-2 text-xs text-slate-400 dark:text-slate-500">
                          <Loader2 className="h-3.5 w-3.5 animate-spin text-indigo-500" />
                          <span>
                            {runPendingPerms.length > 0
                              ? isZh
                                ? '等待权限审批…'
                                : 'Awaiting permission…'
                              : isZh
                                ? '正在执行…'
                                : 'Working…'}
                          </span>
                        </div>
                      )}

                      {run.status === 'failed' && run.error_message && (
                        <div className="flex items-center gap-1.5 rounded-xl bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300">
                          <XCircle className="h-3.5 w-3.5 shrink-0" />
                          <span className="break-all">{run.error_message}</span>
                        </div>
                      )}
                    </div>
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>

      {/* Bottom Composer */}
      <div className="border-t border-slate-100 bg-white px-4 py-3 sm:px-6 dark:border-slate-800/80 dark:bg-slate-900">
        <div className="mx-auto max-w-3xl">
          {error && (
            <div className="mb-2 rounded-xl bg-rose-50 px-3 py-1.5 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300">
              {error}
            </div>
          )}

          {slashSuggestions.length > 0 && (
            <div className="mb-2 overflow-hidden rounded-xl border border-slate-200/80 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900">
              {slashSuggestions.map((cmd) => (
                <button
                  key={cmd.name}
                  type="button"
                  onClick={() => setInput(`/${cmd.name} `)}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-slate-50 dark:hover:bg-slate-800"
                >
                  <span className="font-mono font-semibold text-indigo-600 dark:text-indigo-400">
                    /{cmd.name}
                  </span>
                  {cmd.description && (
                    <span className="truncate text-slate-500 dark:text-slate-400">
                      {cmd.description}
                    </span>
                  )}
                </button>
              ))}
            </div>
          )}

          <div className="flex flex-col gap-2 rounded-2xl border border-slate-200/90 bg-slate-50/85 px-3.5 pb-2.5 pt-3 shadow-[0_2px_12px_-6px_rgba(0,0,0,0.08)] transition focus-within:border-indigo-400/80 focus-within:bg-white focus-within:ring-2 focus-within:ring-indigo-400/20 dark:border-slate-700/80 dark:bg-slate-800/70 dark:shadow-none dark:focus-within:border-indigo-400/70 dark:focus-within:bg-slate-800">
            <textarea
              rows={2}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder={
                isZh
                  ? `直接与 ${agent.name} 交互（支持工具调用、文件 Diff 与权限审批）…`
                  : `Chat directly with ${agent.name} (tools, diffs & permissions)…`
              }
              className="composer-plain max-h-40 min-h-[44px] w-full resize-none rounded-lg px-0.5 text-[13.5px] leading-6 text-slate-800 placeholder:text-slate-400 [-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden dark:text-slate-100 dark:placeholder:text-slate-500"
            />

            <div className="flex items-center justify-between gap-2 pt-0.5">
              <div className="flex min-w-0 items-center gap-2">
                {acpState?.available_modes && acpState.available_modes.length > 0 && (() => {
                  const currentMode = acpState.current_mode_id || acpState.available_modes[0].id;
                  const formatModeLabel = (id: string, fallback: string) => {
                    if (!isZh) return fallback || id;
                    switch (id) {
                      case 'default':
                        return '默认（询问）';
                      case 'acceptEdits':
                        return '自动编辑';
                      case 'plan':
                        return '计划模式';
                      case 'dontAsk':
                        return '不询问';
                      case 'bypassPermissions':
                        return '跳过权限';
                      default:
                        return fallback || id;
                    }
                  };
                  const formatModeTooltip = (id: string, fallbackName: string, fallbackDesc?: string) => {
                    const label = formatModeLabel(id, fallbackName);
                    if (isZh) {
                      switch (id) {
                        case 'default':
                          return `${label}：执行文件编辑、命令或工具调用前逐项询问审批`;
                        case 'acceptEdits':
                          return `${label}：自动允许文件修改，命令及其他工具调用仍需审批`;
                        case 'plan':
                          return `${label}：只读分析与规划，不修改文件或执行写操作`;
                        case 'dontAsk':
                          return `${label}：不弹窗询问，直接拒绝未预先授权的工具调用`;
                        case 'bypassPermissions':
                          return `${label}：自动放行所有工具与命令调用（请谨慎使用）`;
                        default:
                          return fallbackDesc ? `${label}：${fallbackDesc}` : label;
                      }
                    }
                    switch (id) {
                      case 'default':
                        return `${label}: Ask for approval before edits, commands, and tool calls`;
                      case 'acceptEdits':
                        return `${label}: Auto-approve file edits; commands and other tools still ask`;
                      case 'plan':
                        return `${label}: Read-only analysis and planning without modifying files`;
                      case 'dontAsk':
                        return `${label}: Deny unapproved tool calls without prompting`;
                      case 'bypassPermissions':
                        return `${label}: Auto-approve all tool calls and commands`;
                      default:
                        return fallbackDesc ? `${label}: ${fallbackDesc}` : label;
                    }
                  };
                  const activeModeObj = acpState.available_modes.find((m) => m.id === currentMode);
                  const activeModeTooltip = formatModeTooltip(
                    currentMode,
                    activeModeObj?.name || currentMode,
                    activeModeObj?.description,
                  );
                  const toneCls =
                    currentMode === 'bypassPermissions'
                      ? 'bg-amber-50 text-amber-700 hover:bg-amber-100 dark:bg-amber-950/50 dark:text-amber-300 dark:hover:bg-amber-900/50'
                      : currentMode === 'plan'
                        ? 'bg-sky-50 text-sky-700 hover:bg-sky-100 dark:bg-sky-950/50 dark:text-sky-300 dark:hover:bg-sky-900/50'
                        : 'bg-white/90 text-slate-600 hover:bg-slate-100 dark:bg-slate-900/80 dark:text-slate-300 dark:hover:bg-slate-700';
                  return (
                    <div className="inline-flex items-center gap-1" title={activeModeTooltip}>
                      <ShieldCheck
                        className={`h-3.5 w-3.5 shrink-0 ${
                          currentMode === 'bypassPermissions'
                            ? 'text-amber-500'
                            : currentMode === 'plan'
                              ? 'text-sky-500'
                              : 'text-slate-400'
                        }`}
                      />
                      <PopupSelect
                        value={currentMode}
                        options={acpState.available_modes.map((m) => ({
                          value: m.id,
                          label: formatModeLabel(m.id, m.name),
                          title: formatModeTooltip(m.id, m.name, m.description),
                        }))}
                        onChange={(next) => void handleModeChange(next)}
                        ariaLabel={isZh ? '权限模式' : 'Permission mode'}
                        title={activeModeTooltip}
                        placement="up"
                        className={`rounded-lg px-2 py-1 text-[11px] font-medium transition ${toneCls}`}
                      />
                    </div>
                  );
                })()}
              </div>

              <div className="flex items-center gap-1.5">
                {activeRun && (
                  <button
                    type="button"
                    disabled={stopping}
                    onClick={() => void handleStop()}
                    title={isZh ? '停止生成' : 'Stop'}
                    className="inline-flex h-8 items-center gap-1 rounded-xl bg-rose-50 px-3 text-xs font-medium text-rose-600 transition hover:bg-rose-100 disabled:opacity-50 dark:bg-rose-950/50 dark:text-rose-300 dark:hover:bg-rose-950"
                  >
                    {stopping ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Square className="h-3 w-3 fill-current" />
                    )}
                    {isZh ? '停止' : 'Stop'}
                  </button>
                )}
                <button
                  type="button"
                  disabled={!input.trim() || sending}
                  onClick={() => void handleSend()}
                  className="inline-flex h-8 items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 text-xs font-medium text-white transition hover:bg-indigo-700 disabled:opacity-45"
                >
                  {sending ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Send className="h-3.5 w-3.5" />
                  )}
                  {isZh ? '发送' : 'Send'}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
