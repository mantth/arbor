import { useEffect, useState } from 'react';
import {
  Check,
  CheckCircle2,
  Copy,
  Cpu,
  Globe,
  HardDrive,
  Keyboard,
  Languages,
  Loader2,
  Moon,
  Pencil,
  Plug,
  Plus,
  Puzzle,
  RefreshCw,
  Server,
  Sun,
  Trash2,
  User,
  Wifi,
  WifiOff,
  XCircle,
} from 'lucide-react';
import {
  api,
  getActiveProfileId,
  getDesktopInfo,
  getServerProfiles,
  getStoredToken,
  LOCAL_PROFILE_ID,
  saveServerProfiles,
  setActiveProfileId,
  setStoredToken,
  testServerConnection,
  type ServerProfile,
} from '../api/client';
import type { DetectedRuntime, HealthInfo, IDEClientInfo, MCPSettings } from '../types';
import { sidebarPanels } from '../sidebar/registry';
import { usePreferences, type SendShortcut } from '../contexts/AppPreferencesContext';
import { useConfirm } from '../contexts/ConfirmContext';
import { PopupSelect } from './PopupSelect';

interface Props {
  health: HealthInfo | null;
  wsConnected: boolean;
  onConnectionChanged: () => void;
}

export function SettingsPanel({ health, wsConnected, onConnectionChanged }: Props) {
  const {
    lang,
    setLang,
    theme,
    setTheme,
    sendShortcut,
    setSendShortcut,
    messagePageSize,
    setMessagePageSize,
    actorName,
    setActorName,
    disabledSidebarPanels,
    setSidebarPanelEnabled,
    showAllSidebarPanels,
    t,
  } = usePreferences();
  const confirmDialog = useConfirm();
  const isZh = lang === 'zh';
  const desktop = getDesktopInfo();
  const enabledPanelCount = sidebarPanels.filter(
    (panel) => !disabledSidebarPanels.includes(panel.id),
  ).length;

  const [profiles, setProfiles] = useState<ServerProfile[]>(() => getServerProfiles());
  const [activeId, setActiveId] = useState<string>(() => getActiveProfileId());
  const [localWebToken, setLocalWebToken] = useState<string>(() =>
    localStorage.getItem('arbor_token') || 'arbor-commander-dev',
  );
  const [copiedKey, setCopiedKey] = useState('');

  // Add / Edit Remote Profile form
  const [showForm, setShowForm] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [formName, setFormName] = useState('');
  const [formUrl, setFormUrl] = useState('');
  const [formToken, setFormToken] = useState('');
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{
    ok: boolean;
    message: string;
  } | null>(null);

  // Runtime & IDE scan + MCP settings
  const [runtimes, setRuntimes] = useState<DetectedRuntime[]>([]);
  const [ideClients, setIdeClients] = useState<IDEClientInfo[]>([]);
  const [scanning, setScanning] = useState(false);

  const [mcpSettings, setMcpSettings] = useState<MCPSettings | null>(null);
  const [mcpMode, setMcpMode] = useState<'random' | 'fixed'>('random');
  const [mcpPortInput, setMcpPortInput] = useState('18080');
  const [mcpSaving, setMcpSaving] = useState(false);
  const [mcpError, setMcpError] = useState('');
  const [mcpSaved, setMcpSaved] = useState(false);

  const scanLocalEnv = async () => {
    setScanning(true);
    try {
      const [rts, ides, mcp] = await Promise.all([
        api.listLocalRuntimes().catch(() => []),
        api.listIDEClients().catch(() => []),
        api.getMCPSettings().catch(() => null),
      ]);
      setRuntimes(rts);
      setIdeClients(ides);
      if (mcp) {
        setMcpSettings(mcp);
        setMcpMode(mcp.port > 0 ? 'fixed' : 'random');
        if (mcp.port > 0) {
          setMcpPortInput(String(mcp.port));
        }
      }
    } finally {
      setScanning(false);
    }
  };

  useEffect(() => {
    scanLocalEnv();
  }, [activeId]);

  const handleSaveMCPPort = async (e: React.FormEvent) => {
    e.preventDefault();
    if (mcpSaving) return;
    let targetPort = 0;
    if (mcpMode === 'fixed') {
      const parsed = Number.parseInt(mcpPortInput.trim(), 10);
      if (!Number.isInteger(parsed) || parsed < 1024 || parsed > 65535) {
        setMcpError(
          isZh ? '端口范围需在 1024 到 65535 之间' : 'Port must be between 1024 and 65535',
        );
        return;
      }
      targetPort = parsed;
    }
    setMcpSaving(true);
    setMcpError('');
    setMcpSaved(false);
    try {
      const updated = await api.updateMCPSettings(targetPort);
      setMcpSettings(updated);
      setMcpMode(updated.port > 0 ? 'fixed' : 'random');
      if (updated.port > 0) {
        setMcpPortInput(String(updated.port));
      }
      setMcpSaved(true);
      setTimeout(() => setMcpSaved(false), 1800);
    } catch (err) {
      setMcpError((err as Error).message);
    } finally {
      setMcpSaving(false);
    }
  };

  const handleSelectProfile = (id: string) => {
    setActiveProfileId(id);
    setActiveId(id);
    onConnectionChanged();
  };

  const handleSaveLocalToken = () => {
    const trimmed = localWebToken.trim();
    if (!trimmed) return;
    localStorage.setItem('arbor_token', trimmed);
    if (activeId === LOCAL_PROFILE_ID) {
      setStoredToken(trimmed);
      onConnectionChanged();
    }
  };

  const openAddForm = () => {
    setEditingId(null);
    setFormName('');
    setFormUrl('');
    setFormToken('');
    setTestResult(null);
    setShowForm(true);
  };

  const openEditForm = (p: ServerProfile) => {
    setEditingId(p.id);
    setFormName(p.name);
    setFormUrl(p.baseUrl);
    setFormToken(p.token);
    setTestResult(null);
    setShowForm(true);
  };

  const handleTestForm = async () => {
    if (!formUrl.trim()) return;
    setTesting(true);
    setTestResult(null);
    const res = await testServerConnection(formUrl, formToken);
    setTesting(false);
    if (res.ok) {
      setTestResult({
        ok: true,
        message: [
          isZh ? '连接成功' : 'Connected',
          res.health?.db_driver || '-',
          res.health?.broker_backend || '-',
          res.actorName || 'Commander',
        ].join(' · '),
      });
    } else {
      setTestResult({ ok: false, message: res.error || 'Connection failed' });
    }
  };

  const handleSaveProfile = (e: React.FormEvent) => {
    e.preventDefault();
    const cleanName = formName.trim();
    const cleanUrl = formUrl.trim().replace(/\/+$/, '');
    const cleanToken = formToken.trim();
    if (!cleanName || !cleanUrl) return;

    let next: ServerProfile[];
    let targetId = editingId;
    if (editingId) {
      next = profiles.map((p) =>
        p.id === editingId ? { ...p, name: cleanName, baseUrl: cleanUrl, token: cleanToken } : p,
      );
    } else {
      targetId = `srv_${Date.now().toString(36)}`;
      next = [...profiles, { id: targetId, name: cleanName, baseUrl: cleanUrl, token: cleanToken }];
    }
    saveServerProfiles(next);
    setProfiles(next);
    setShowForm(false);
    setEditingId(null);
    setTestResult(null);

    if (targetId && activeId === targetId) {
      onConnectionChanged();
    }
  };

  const handleDeleteProfile = async (p: ServerProfile) => {
    const confirmed = await confirmDialog({
      title: isZh ? '移除后端配置' : 'Remove Server Profile',
      description: isZh
        ? `确定移除远程后端配置「${p.name}」吗？`
        : `Remove remote server profile "${p.name}"?`,
      confirmLabel: isZh ? '移除' : 'Remove',
      tone: 'danger',
    });
    if (!confirmed) return;
    const next = profiles.filter((x) => x.id !== p.id);
    saveServerProfiles(next);
    setProfiles(next);
    if (activeId === p.id) {
      handleSelectProfile(LOCAL_PROFILE_ID);
    }
  };

  const copyText = async (key: string, text: string) => {
    await navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(''), 1500);
  };

  return (
    <div className="space-y-6 pb-8">
      {/* 1. Backend Server Profiles */}
      <section className="rounded-2xl border border-transparent bg-white p-4 sm:p-5 dark:border-transparent dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
              <Server className="h-4 w-4 text-slate-400" />
              {isZh ? '后端连接' : 'Server Connections'}
            </h2>
          </div>
          <button
            type="button"
            onClick={openAddForm}
            className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-xl bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
          >
            <Plus className="h-3.5 w-3.5" />
            <span className="sm:hidden">{isZh ? '添加' : 'Add'}</span>
            <span className="hidden sm:inline">{isZh ? '添加远程后端' : 'Add Remote Server'}</span>
          </button>
        </div>

        <div className="space-y-2.5">
          {/* Built-in Local Profile */}
          <div
            className={`rounded-xl border p-3.5 transition ${
              activeId === LOCAL_PROFILE_ID
                ? 'border-transparent bg-indigo-50/40 dark:border-transparent dark:bg-indigo-950/30'
                : 'border-transparent bg-slate-50/50 dark:border-transparent dark:bg-slate-800/30'
            }`}
          >
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:gap-2">
              <div className="flex min-w-0 items-center gap-2.5">
                <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-emerald-100 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-400">
                  <HardDrive className="h-4 w-4" />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-slate-100">
                    <span>
                      {desktop?.is_desktop
                        ? isZh
                          ? '本地内嵌引擎'
                          : 'Local Embedded Engine'
                        : isZh
                          ? '当前站点默认后端'
                          : 'Default Current-Origin Server'}
                    </span>
                    {activeId === LOCAL_PROFILE_ID && (
                      <span className="rounded-full bg-emerald-100 px-2 py-0.2 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-950/70 dark:text-emerald-300">
                        {isZh ? '当前使用' : 'Active'}
                      </span>
                    )}
                  </div>
                  <div className="mt-0.5 truncate font-mono text-[11px] text-slate-500 dark:text-slate-400">
                    {desktop?.is_desktop ? desktop.base_url : window.location.origin}
                  </div>
                </div>
              </div>

              <div className="flex w-full items-center gap-2 sm:w-auto">
                {(mcpSettings?.mcp_url || desktop?.mcp_url) && (
                  <button
                    type="button"
                    onClick={() => copyText('mcp', mcpSettings?.mcp_url || desktop?.mcp_url || '')}
                    className="inline-flex flex-1 items-center justify-center gap-1 whitespace-nowrap rounded-lg border border-transparent bg-white px-2.5 py-1 text-[11px] text-slate-600 hover:bg-slate-50 sm:flex-none dark:border-transparent dark:bg-slate-900 dark:text-slate-300"
                  >
                    {copiedKey === 'mcp' ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
                    {isZh ? '复制 MCP 地址' : 'Copy MCP URL'}
                  </button>
                )}
                {activeId !== LOCAL_PROFILE_ID && (
                  <button
                    type="button"
                    onClick={() => handleSelectProfile(LOCAL_PROFILE_ID)}
                    className="flex-1 whitespace-nowrap rounded-lg bg-indigo-600 px-3 py-1 text-xs font-medium text-white hover:bg-indigo-700 sm:flex-none"
                  >
                    {isZh ? '切回本地' : 'Switch to Local'}
                  </button>
                )}
              </div>
            </div>

            {!desktop?.is_desktop && (
              <div className="mt-3 border-t border-transparent pt-2.5 dark:border-transparent">
                <span className="mb-1.5 block text-[11px] text-slate-500 dark:text-slate-400">
                  {isZh ? '默认后端 Token：' : 'Local Token:'}
                </span>
                <div className="flex items-center gap-2">
                  <input
                    type="password"
                    value={localWebToken}
                    onChange={(e) => setLocalWebToken(e.target.value)}
                    className="min-w-0 flex-1 rounded-lg border border-transparent bg-white px-2.5 py-1 font-mono text-xs dark:border-transparent dark:bg-slate-800"
                  />
                  <button
                    type="button"
                    onClick={handleSaveLocalToken}
                    className="shrink-0 whitespace-nowrap rounded-lg border border-transparent bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-transparent dark:bg-slate-900 dark:text-slate-200"
                  >
                    {isZh ? '更新 Token' : 'Update Token'}
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Saved Remote Profiles */}
          {profiles.map((p) => {
            const isActive = activeId === p.id;
            return (
              <div
                key={p.id}
                className={`flex flex-col gap-3 rounded-xl border p-3.5 transition sm:flex-row sm:items-center sm:justify-between sm:gap-2 ${
                  isActive
                    ? 'border-transparent bg-indigo-50/40 dark:border-transparent dark:bg-indigo-950/30'
                    : 'border-transparent bg-white dark:border-transparent dark:bg-slate-900'
                }`}
              >
                <div className="flex items-center gap-2.5 min-w-0">
                  <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-indigo-100 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-400">
                    <Globe className="h-4 w-4" />
                  </div>
                  <div className="min-w-0">
                    <div className="flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-slate-100">
                      <span className="truncate">{p.name}</span>
                      {isActive && (
                        <span className="rounded-full bg-indigo-100 px-2 py-0.2 text-[10px] font-semibold text-indigo-700 dark:bg-indigo-950/80 dark:text-indigo-300">
                          {isZh ? '已连接' : 'Active'}
                        </span>
                      )}
                    </div>
                    <div className="mt-0.5 truncate font-mono text-[11px] text-slate-500 dark:text-slate-400">
                      {p.baseUrl}
                    </div>
                  </div>
                </div>

                <div className="flex w-full items-center justify-end gap-1.5 sm:w-auto">
                  {!isActive && (
                    <button
                      type="button"
                      onClick={() => handleSelectProfile(p.id)}
                      className="rounded-lg bg-indigo-600 px-3 py-1 text-xs font-medium text-white hover:bg-indigo-700"
                    >
                      {isZh ? '连接' : 'Connect'}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => openEditForm(p)}
                    className="rounded-lg border border-transparent p-1.5 text-slate-500 hover:bg-slate-50 hover:text-slate-700 dark:border-transparent dark:text-slate-400 dark:hover:bg-slate-800"
                    title={isZh ? '编辑' : 'Edit'}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => handleDeleteProfile(p)}
                    className="rounded-lg border border-transparent p-1.5 text-slate-500 hover:border-transparent hover:bg-rose-50 hover:text-rose-600 dark:border-transparent dark:text-slate-400 dark:hover:bg-rose-950/50 dark:hover:text-rose-400"
                    title={isZh ? '删除' : 'Delete'}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            );
          })}
        </div>

        {/* Add / Edit Remote Server Form */}
        {showForm && (
          <form
            onSubmit={handleSaveProfile}
            className="mt-4 space-y-3 rounded-xl border border-transparent bg-slate-50/70 p-4 dark:border-transparent dark:bg-slate-800/40"
          >
            <div className="text-xs font-bold text-slate-800 dark:text-slate-100">
              {editingId
                ? isZh
                  ? '编辑远程后端配置'
                  : 'Edit Remote Backend'
                : isZh
                  ? '新增远程 Arbor 后端'
                  : 'Add Remote Arbor Backend'}
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-[11px] font-medium text-slate-600 dark:text-slate-300">
                  {isZh ? '节点名称' : 'Profile Name'}
                </label>
                <input
                  type="text"
                  required
                  value={formName}
                  onChange={(e) => setFormName(e.target.value)}
                  placeholder={isZh ? '例如：生产集群 / 公司内网服务器' : 'e.g. Prod Cluster / Staging'}
                  className="w-full rounded-xl border border-transparent bg-white px-3 py-2 text-xs dark:border-transparent dark:bg-slate-900"
                />
              </div>
              <div>
                <label className="mb-1 block text-[11px] font-medium text-slate-600 dark:text-slate-300">
                  {isZh ? '服务地址' : 'Server URL'}
                </label>
                <input
                  type="url"
                  required
                  value={formUrl}
                  onChange={(e) => setFormUrl(e.target.value)}
                  placeholder="https://arbor.example.com or http://192.168.1.10:8080"
                  className="w-full rounded-xl border border-transparent bg-white px-3 py-2 font-mono text-xs dark:border-transparent dark:bg-slate-900"
                />
              </div>
            </div>
            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-600 dark:text-slate-300">
                {isZh ? '访问 Token' : 'Access Token'}
              </label>
              <input
                type="password"
                required
                value={formToken}
                onChange={(e) => setFormToken(e.target.value)}
                placeholder="arbor-commander-dev"
                className="w-full rounded-xl border border-transparent bg-white px-3 py-2 font-mono text-xs dark:border-transparent dark:bg-slate-900"
              />
            </div>

            {testResult && (
              <div
                className={`flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs ${
                  testResult.ok
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
                    : 'bg-rose-50 text-rose-700 dark:bg-rose-950/50 dark:text-rose-300'
                }`}
              >
                {testResult.ok ? (
                  <CheckCircle2 className="h-4 w-4 shrink-0" />
                ) : (
                  <XCircle className="h-4 w-4 shrink-0" />
                )}
                <span>{testResult.message}</span>
              </div>
            )}

            <div className="flex flex-col gap-3 pt-1 sm:flex-row sm:items-center sm:justify-between sm:gap-2">
              <button
                type="button"
                disabled={testing || !formUrl.trim()}
                onClick={handleTestForm}
                className="inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-xl border border-transparent bg-white px-3 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-transparent dark:bg-slate-900 dark:text-slate-200"
              >
                {testing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Wifi className="h-3.5 w-3.5" />}
                {isZh ? '测试连接' : 'Test Connection'}
              </button>

              <div className="grid grid-cols-2 items-center gap-2 sm:flex sm:w-auto">
                <button
                  type="button"
                  onClick={() => setShowForm(false)}
                  className="rounded-xl border border-transparent px-3 py-1.5 text-xs text-slate-600 hover:bg-slate-100 dark:border-transparent dark:text-slate-300 dark:hover:bg-slate-800"
                >
                  {isZh ? '取消' : 'Cancel'}
                </button>
                <button
                  type="submit"
                  className="rounded-xl bg-indigo-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
                >
                  {isZh ? '保存节点' : 'Save Profile'}
                </button>
              </div>
            </div>
          </form>
        )}
      </section>

      {/* 2. MCP Settings */}
      <section className="rounded-2xl border border-transparent bg-white p-5 dark:border-transparent dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between gap-3">
          <h2 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
            <Plug className="h-4 w-4 text-slate-400" />
            {isZh ? 'MCP 设置' : 'MCP Settings'}
          </h2>
          {mcpSettings && (
            <span
              className={`rounded-full px-2.5 py-0.5 font-mono text-[11px] font-medium ${
                mcpSettings.fixed
                  ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300'
                  : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
              }`}
            >
              {mcpSettings.fixed
                ? isZh
                  ? `固定端口 :${mcpSettings.active_port}`
                  : `Fixed :${mcpSettings.active_port}`
                : isZh
                  ? `随机端口${mcpSettings.active_port ? ` :${mcpSettings.active_port}` : ''}`
                  : `Random${mcpSettings.active_port ? ` :${mcpSettings.active_port}` : ''}`}
            </span>
          )}
        </div>

        <form onSubmit={handleSaveMCPPort} className="space-y-3.5">
          {mcpSettings?.mcp_url && (
            <div className="flex items-center justify-between gap-2 rounded-xl bg-slate-50/70 px-3.5 py-2.5 dark:bg-slate-800/40">
              <span className="truncate font-mono text-xs text-slate-700 dark:text-slate-200">
                {mcpSettings.mcp_url}
              </span>
              <button
                type="button"
                onClick={() => copyText('mcp_section', mcpSettings.mcp_url)}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-white px-2.5 py-1 text-[11px] text-slate-600 transition hover:bg-slate-100 dark:bg-slate-900 dark:text-slate-300 dark:hover:bg-slate-800"
              >
                {copiedKey === 'mcp_section' ? (
                  <Check className="h-3 w-3 text-emerald-500" />
                ) : (
                  <Copy className="h-3 w-3" />
                )}
                {isZh ? '复制' : 'Copy'}
              </button>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <div className="mb-1.5 text-xs font-medium text-slate-700 dark:text-slate-300">
                {isZh ? '端口模式' : 'Port Mode'}
              </div>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => {
                    setMcpMode('random');
                    setMcpError('');
                  }}
                  className={`rounded-xl border px-3 py-2 text-xs font-medium transition ${
                    mcpMode === 'random'
                      ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                      : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300'
                  }`}
                >
                  {isZh ? '随机端口' : 'Random'}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setMcpMode('fixed');
                    setMcpError('');
                    if (!mcpPortInput.trim() || mcpPortInput === '0') {
                      setMcpPortInput(
                        mcpSettings?.active_port && mcpSettings.active_port >= 1024
                          ? String(mcpSettings.active_port)
                          : '18080',
                      );
                    }
                  }}
                  className={`rounded-xl border px-3 py-2 text-xs font-medium transition ${
                    mcpMode === 'fixed'
                      ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                      : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:bg-slate-800 dark:text-slate-300'
                  }`}
                >
                  {isZh ? '固定端口' : 'Fixed Port'}
                </button>
              </div>
            </div>

            <div>
              <label className="mb-1.5 block text-xs font-medium text-slate-700 dark:text-slate-300">
                {isZh ? '端口号' : 'Port Number'}
              </label>
              <div className="flex items-center gap-2">
                <input
                  type="number"
                  min={1024}
                  max={65535}
                  disabled={mcpMode !== 'fixed' || mcpSaving}
                  value={mcpMode === 'fixed' ? mcpPortInput : ''}
                  onChange={(e) => setMcpPortInput(e.target.value)}
                  placeholder={
                    mcpMode === 'fixed'
                      ? '1024 - 65535'
                      : isZh
                        ? '自动分配'
                        : 'Auto-assigned'
                  }
                  className="min-w-0 flex-1 rounded-xl border border-transparent bg-slate-50 px-3 py-2 font-mono text-xs text-slate-800 outline-none disabled:cursor-not-allowed disabled:opacity-55 dark:bg-slate-800 dark:text-slate-100"
                />
                <button
                  type="submit"
                  disabled={mcpSaving}
                  className="inline-flex shrink-0 items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-medium text-white transition hover:bg-indigo-700 disabled:opacity-50"
                >
                  {mcpSaving ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : mcpSaved ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : null}
                  {mcpSaved ? (isZh ? '已应用' : 'Applied') : isZh ? '保存' : 'Save'}
                </button>
              </div>
            </div>
          </div>

          {(mcpError || mcpSettings?.fallback_error) && (
            <div className="flex items-center gap-1.5 rounded-xl bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/50 dark:text-rose-300">
              <XCircle className="h-4 w-4 shrink-0" />
              <span className="break-all">{mcpError || mcpSettings?.fallback_error}</span>
            </div>
          )}
        </form>
      </section>

      {/* 3. Appearance & Language */}
      <section className="rounded-2xl border border-transparent bg-white p-5 dark:border-transparent dark:bg-slate-900">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
          <Sun className="h-4 w-4 text-slate-400" />
          {isZh ? '外观与语言' : 'Appearance & Language'}
        </h2>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <div className="mb-2 text-xs font-medium text-slate-700 dark:text-slate-300">
              {isZh ? '主题模式' : 'Theme'}
            </div>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => setTheme('light')}
                className={`flex items-center justify-center gap-2 rounded-xl border px-3 py-2.5 text-xs font-medium transition ${
                  theme === 'light'
                    ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                    : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-300'
                }`}
              >
                <Sun className="h-4 w-4" />
                {isZh ? '浅色模式' : 'Light'}
              </button>
              <button
                type="button"
                onClick={() => setTheme('dark')}
                className={`flex items-center justify-center gap-2 rounded-xl border px-3 py-2.5 text-xs font-medium transition ${
                  theme === 'dark'
                    ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                    : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-300'
                }`}
              >
                <Moon className="h-4 w-4" />
                {isZh ? '深色' : 'Dark'}
              </button>
            </div>
          </div>

          <div>
            <div className="mb-2 flex items-center gap-1.5 text-xs font-medium text-slate-700 dark:text-slate-300">
              <Languages className="h-3.5 w-3.5 text-slate-400" />
              {isZh ? '界面语言' : 'Interface Language'}
            </div>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => setLang('zh')}
                className={`rounded-xl border px-3 py-2.5 text-xs font-medium transition ${
                  lang === 'zh'
                    ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                    : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-300'
                }`}
              >
                简体中文
              </button>
              <button
                type="button"
                onClick={() => setLang('en')}
                className={`rounded-xl border px-3 py-2.5 text-xs font-medium transition ${
                  lang === 'en'
                    ? 'border-transparent bg-indigo-50 text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
                    : 'border-transparent bg-slate-50 text-slate-600 hover:bg-slate-100 dark:border-transparent dark:bg-slate-800 dark:text-slate-300'
                }`}
              >
                English
              </button>
            </div>
          </div>
        </div>
      </section>

      {/* 3. Right Sidebar Plugins */}
      <section className="rounded-2xl border border-transparent bg-white p-5 dark:border-transparent dark:bg-slate-900">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
            <Puzzle className="h-4 w-4 text-slate-400" />
            {t('pluginsTitle')}
          </h2>
          <button
            type="button"
            onClick={showAllSidebarPanels}
            disabled={disabledSidebarPanels.length === 0}
            className="inline-flex items-center gap-1 rounded-lg border border-transparent px-2.5 py-1 text-[11px] font-medium text-indigo-600 transition hover:bg-indigo-50 disabled:cursor-not-allowed disabled:opacity-40 dark:text-indigo-400 dark:hover:bg-indigo-950/50"
          >
            <CheckCircle2 className="h-3.5 w-3.5" />
            {t('pluginsEnableAll')}
          </button>
        </div>
        <div className="space-y-2.5">
          {sidebarPanels.map((panel) => {
            const enabled = !disabledSidebarPanels.includes(panel.id);
            const isLastEnabled = enabled && enabledPanelCount === 1;
            return (
              <div
                key={panel.id}
                className={`flex items-center justify-between gap-3 rounded-xl border p-3.5 transition ${
                  enabled
                    ? 'border-transparent bg-slate-50/70 dark:border-transparent dark:bg-slate-800/40'
                    : 'border-transparent bg-slate-50/35 opacity-70 dark:border-transparent dark:bg-slate-800/20'
                }`}
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <div
                    className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${
                      enabled
                        ? 'bg-indigo-100 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
                        : 'bg-slate-200 text-slate-500 dark:bg-slate-700 dark:text-slate-400'
                    }`}
                  >
                    <panel.icon className="h-4 w-4" />
                  </div>
                  <div className="min-w-0 text-xs font-bold text-slate-900 dark:text-slate-100">
                    {t(panel.titleKey)}
                  </div>
                </div>

                <button
                  type="button"
                  role="switch"
                  aria-checked={enabled}
                  aria-label={t(panel.titleKey)}
                  disabled={isLastEnabled}
                  title={isLastEnabled ? t('pluginsKeepOne') : enabled ? t('pluginsDisable') : t('pluginsEnable')}
                  onClick={() => setSidebarPanelEnabled(panel.id, !enabled)}
                  className={`relative h-5 w-9 shrink-0 rounded-full transition ${
                    enabled ? 'bg-indigo-600' : 'bg-slate-300 dark:bg-slate-600'
                  } disabled:cursor-not-allowed disabled:opacity-60`}
                >
                  <span
                    className={`absolute top-0.5 h-4 w-4 rounded-full bg-white shadow-sm transition-all ${
                      enabled ? 'left-[18px]' : 'left-0.5'
                    }`}
                  />
                </button>
              </div>
            );
          })}
        </div>

      </section>

      {/* 4. Chatroom & Collaboration Preferences */}
      <section className="rounded-2xl border border-transparent bg-white p-5 dark:border-transparent dark:bg-slate-900">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
          <Keyboard className="h-4 w-4 text-slate-400" />
          {isZh ? '协作偏好' : 'Collaboration'}
        </h2>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <div>
            <label className="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-700 dark:text-slate-300">
              <User className="h-3.5 w-3.5 text-slate-400" />
              {isZh ? '显示名称' : 'Display Name'}
            </label>
            <input
              type="text"
              value={actorName}
              onChange={(e) => setActorName(e.target.value)}
              placeholder="Human Commander"
              className="w-full rounded-xl border border-transparent bg-slate-50 px-3 py-2 text-xs text-slate-800 outline-none focus:border-transparent dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
            />
          </div>

          <div>
            <label className="mb-1.5 block text-xs font-medium text-slate-700 dark:text-slate-300">
              {isZh ? '消息发送快捷键' : 'Send Message Shortcut'}
            </label>
            <PopupSelect
              value={sendShortcut}
              options={[
                {
                  value: 'enter',
                  label: isZh
                    ? 'Enter 发送 / Shift+Enter 换行'
                    : 'Enter to send / Shift+Enter newline',
                },
                {
                  value: 'ctrl_enter',
                  label: isZh
                    ? 'Ctrl/Cmd + Enter 发送 / Enter 换行'
                    : 'Ctrl/Cmd+Enter to send / Enter newline',
                },
              ]}
              onChange={(value) => setSendShortcut(value as SendShortcut)}
              ariaLabel={isZh ? '消息发送快捷键' : 'Send message shortcut'}
              className="w-full rounded-xl border border-transparent bg-slate-50 px-3 py-2 text-xs text-slate-800 dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
            />
          </div>

          <div>
            <label className="mb-1.5 block text-xs font-medium text-slate-700 dark:text-slate-300">
              {isZh ? '渐进加载每页消息数' : 'Messages Per Page'}
            </label>
            <PopupSelect
              value={String(messagePageSize)}
              options={[20, 30, 50, 80].map((n) => ({
                value: String(n),
                label: `${n} ${isZh ? '条 / 页' : 'msgs / page'}`,
              }))}
              onChange={(value) => setMessagePageSize(Number(value))}
              ariaLabel={isZh ? '渐进加载每页消息数' : 'Messages per page'}
              className="w-full rounded-xl border border-transparent bg-slate-50 px-3 py-2 text-xs text-slate-800 dark:border-transparent dark:bg-slate-800 dark:text-slate-100"
            />
          </div>
        </div>
      </section>

      {/* 5. System Status & Detected Local Runtimes */}
      <section className="rounded-2xl border border-transparent bg-white p-5 dark:border-transparent dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between">
          <h2 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
            <Cpu className="h-4 w-4 text-slate-400" />
            {isZh ? '系统状态' : 'System Status'}
          </h2>
          <button
            type="button"
            disabled={scanning}
            onClick={scanLocalEnv}
            className="inline-flex items-center gap-1 rounded-lg border border-transparent px-2.5 py-1 text-xs text-slate-600 hover:bg-slate-50 dark:border-transparent dark:text-slate-300 dark:hover:bg-slate-800"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${scanning ? 'animate-spin' : ''}`} />
            {isZh ? '重新扫描' : 'Rescan'}
          </button>
        </div>

        <div className="mb-4 grid grid-cols-2 gap-2.5 sm:grid-cols-4 text-xs">
          <div className="rounded-xl border border-transparent bg-slate-50/70 p-3 dark:border-transparent dark:bg-slate-800/40">
            <div className="text-[11px] text-slate-500 dark:text-slate-400">WebSocket</div>
            <div className="mt-1 flex items-center gap-1.5 font-semibold">
              {wsConnected ? (
                <>
                  <Wifi className="h-3.5 w-3.5 text-emerald-500" />
                  <span className="text-emerald-600 dark:text-emerald-400">{isZh ? '已连接' : 'Live'}</span>
                </>
              ) : (
                <>
                  <WifiOff className="h-3.5 w-3.5 text-slate-400" />
                  <span className="text-slate-500">{isZh ? '离线' : 'Offline'}</span>
                </>
              )}
            </div>
          </div>
          <div className="rounded-xl border border-transparent bg-slate-50/70 p-3 dark:border-transparent dark:bg-slate-800/40">
            <div className="text-[11px] text-slate-500 dark:text-slate-400">Database</div>
            <div className="mt-1 font-mono font-semibold text-slate-800 dark:text-slate-200">
              {health?.db_driver || '-'}
            </div>
          </div>
          <div className="rounded-xl border border-transparent bg-slate-50/70 p-3 dark:border-transparent dark:bg-slate-800/40">
            <div className="text-[11px] text-slate-500 dark:text-slate-400">Event Bus</div>
            <div className="mt-1 font-mono font-semibold text-slate-800 dark:text-slate-200">
              {health?.broker_backend || '-'}
            </div>
          </div>
          <div className="rounded-xl border border-transparent bg-slate-50/70 p-3 dark:border-transparent dark:bg-slate-800/40">
            <div className="text-[11px] text-slate-500 dark:text-slate-400">Token</div>
            <div className="mt-1 truncate font-mono text-[11px] text-slate-700 dark:text-slate-300">
              {getStoredToken() ? `${getStoredToken().slice(0, 10)}...` : '-'}
            </div>
          </div>
        </div>

        {runtimes.length > 0 && (
          <div className="mb-3 grid grid-cols-1 gap-2 sm:grid-cols-3">
            {runtimes.map((rt) => (
              <div
                key={rt.type}
                className="rounded-xl border border-transparent bg-slate-50/60 p-3 text-xs dark:border-transparent dark:bg-slate-800/40"
              >
                <div className="flex items-center justify-between">
                  <span className="font-semibold text-slate-800 dark:text-slate-100">{rt.label}</span>
                  {rt.available ? (
                    <CheckCircle2 className="h-3.5 w-3.5 text-emerald-500" />
                  ) : (
                    <XCircle className="h-3.5 w-3.5 text-slate-400" />
                  )}
                </div>
                <div className="mt-1 truncate font-mono text-[11px] text-slate-500 dark:text-slate-400">
                  {rt.available ? rt.version || rt.binary_path || 'ready' : isZh ? '未安装' : 'Not found'}
                </div>
              </div>
            ))}
          </div>
        )}

        {ideClients.length > 0 && (
          <div className="flex flex-wrap gap-2 text-[11px]">
            {ideClients.map((c) => (
              <span
                key={c.type}
                title={c.config_path}
                className="inline-flex items-center gap-1.5 rounded-lg border border-transparent bg-slate-50 px-2.5 py-1 text-slate-600 dark:border-transparent dark:bg-slate-800 dark:text-slate-300"
              >
                <span className={`h-1.5 w-1.5 rounded-full ${c.detected ? 'bg-emerald-500' : 'bg-slate-400'}`} />
                <span>{c.label}</span>
                <span className="font-mono text-[10px] opacity-65">
                  {c.exists ? (isZh ? '已配置' : 'configured') : c.detected ? (isZh ? '已检测' : 'detected') : (isZh ? '未检测' : 'not found')}
                </span>
              </span>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
