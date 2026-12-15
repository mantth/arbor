import { useState } from 'react';
import { FolderOpen, GitBranch, Loader2, MessageSquarePlus, X } from 'lucide-react';
import { getDesktopInfo, pickLocalDirectory } from '../api/client';
import type { Agent } from '../types';
import { usePreferences } from '../contexts/AppPreferencesContext';
import { EntityAvatar } from './EntityAvatar';

export interface CreateDMSessionPayload {
  title?: string;
  working_dir?: string;
  worktree_enabled?: boolean;
}

interface Props {
  agent: Agent;
  onClose: () => void;
  onCreate: (payload: CreateDMSessionPayload) => Promise<void>;
}

export function CreateDMSessionModal({ agent, onClose, onCreate }: Props) {
  const { lang, t } = usePreferences();
  const isZh = lang === 'zh';
  const isDesktop = Boolean(getDesktopInfo()?.is_desktop);

  const [title, setTitle] = useState('');
  const [workingDir, setWorkingDir] = useState(agent.working_dir || '');
  const [worktreeEnabled, setWorktreeEnabled] = useState(Boolean(agent.worktree_enabled));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const handleBrowse = async () => {
    const picked = await pickLocalDirectory(
      isZh ? '选择私聊会话工作目录' : 'Select DM Session Working Directory',
    );
    if (picked) {
      setWorkingDir(picked);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const trimmedDir = workingDir.trim();
      await onCreate({
        title: title.trim() || undefined,
        working_dir: trimmedDir || undefined,
        worktree_enabled: trimmedDir ? worktreeEnabled : false,
      });
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };

  return (
    <div
      className="mobile-sheet-overlay fixed inset-0 z-50 m-0 flex items-end justify-center bg-slate-900/60 p-0 backdrop-blur-xs sm:items-center sm:p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) onClose();
      }}
    >
      <form
        onSubmit={handleSubmit}
        className="flex max-h-[90vh] w-full max-w-md flex-col overflow-hidden rounded-t-2xl bg-white shadow-[0_16px_44px_-20px_rgba(0,0,0,0.24)] sm:rounded-2xl dark:bg-slate-900"
      >
        <div className="flex items-center justify-between gap-3 border-b border-slate-100 px-5 py-3.5 dark:border-slate-800">
          <div className="flex min-w-0 items-center gap-2.5">
            <EntityAvatar
              id={agent.id}
              name={agent.name}
              role={agent.role}
              online={agent.online}
              size="xs"
            />
            <div className="min-w-0">
              <h3 className="flex items-center gap-1.5 truncate text-sm font-semibold text-slate-900 dark:text-slate-50">
                <MessageSquarePlus className="h-4 w-4 shrink-0 text-indigo-500" />
                {isZh ? '新建私聊会话' : 'New Direct Session'}
              </h3>
            </div>
          </div>
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="rounded-lg p-1 text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 disabled:opacity-50 dark:hover:bg-slate-800 dark:hover:text-slate-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-4 overflow-y-auto px-5 py-4">
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
              {isZh ? '会话名称' : 'Session Name'}
            </label>
            <input
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={isZh ? '留空则自动编号' : 'Leave blank to auto-number'}
              className="w-full rounded-xl border border-transparent bg-slate-50 px-3.5 py-2 text-xs text-slate-800 outline-none focus:bg-white dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-800"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
              {isZh ? '工作目录' : 'Working Directory'}
            </label>
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={workingDir}
                onChange={(e) => setWorkingDir(e.target.value)}
                placeholder={
                  agent.working_dir || (isZh ? '留空则沿用成员默认目录' : "Use agent's default directory")
                }
                className="min-w-0 flex-1 rounded-xl border border-transparent bg-slate-50 px-3.5 py-2 font-mono text-xs text-slate-800 outline-none focus:bg-white dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-800"
              />
              {isDesktop && (
                <button
                  type="button"
                  onClick={() => void handleBrowse()}
                  title={isZh ? '选择目录' : 'Browse directory'}
                  className="inline-flex shrink-0 items-center gap-1 rounded-xl bg-slate-100 px-3 py-2 text-xs font-medium text-slate-700 transition hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                >
                  <FolderOpen className="h-3.5 w-3.5" />
                  {isZh ? '选择' : 'Browse'}
                </button>
              )}
            </div>
          </div>

          <label
            title={
              !workingDir.trim()
                ? isZh
                  ? '请先指定工作目录'
                  : 'Specify a working directory first'
                : isZh
                  ? '为该会话创建独立的 Git Worktree 分支与目录'
                  : 'Create an isolated Git worktree branch and directory for this session'
            }
            className={`flex items-center justify-between gap-3 rounded-xl bg-slate-50 px-3.5 py-2.5 transition dark:bg-slate-800/60 ${
              !workingDir.trim() ? 'cursor-not-allowed opacity-55' : 'cursor-pointer'
            }`}
          >
            <span className="flex items-center gap-2 text-xs font-medium text-slate-700 dark:text-slate-200">
              <GitBranch className="h-3.5 w-3.5 text-indigo-500" />
              {isZh ? 'Git Worktree 隔离' : 'Git Worktree Isolation'}
            </span>
            <input
              type="checkbox"
              disabled={!workingDir.trim()}
              checked={Boolean(workingDir.trim()) && worktreeEnabled}
              onChange={(e) => setWorktreeEnabled(e.target.checked)}
              className="h-4 w-4 rounded accent-indigo-600"
            />
          </label>

          {error && (
            <div className="rounded-xl bg-rose-50 px-3 py-2 text-[11px] text-rose-700 dark:bg-rose-950/40 dark:text-rose-300">
              {t('apiErrorPrefix')}
              {error}
            </div>
          )}
        </div>

        <div className="flex items-center justify-end gap-2 border-t border-slate-100 px-5 py-3 dark:border-slate-800">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="rounded-xl px-3.5 py-2 text-xs text-slate-500 transition hover:bg-slate-100 disabled:opacity-50 dark:text-slate-400 dark:hover:bg-slate-800"
          >
            {t('cancel')}
          </button>
          <button
            type="submit"
            disabled={busy}
            className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white transition hover:bg-indigo-700 disabled:opacity-50"
          >
            {busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {isZh ? '创建会话' : 'Create Session'}
          </button>
        </div>
      </form>
    </div>
  );
}
