import { Suspense, useEffect, useRef, useState } from 'react';
import type { CSSProperties, PointerEvent as ReactPointerEvent } from 'react';
import { PanelRightClose, PanelRightOpen } from 'lucide-react';
import { usePreferences } from '../contexts/AppPreferencesContext';
import type { Agent, Team } from '../types';
import { sidebarPanels } from './registry';
import type { SidebarPanelParams } from './types';

const WIDTH_STORAGE_KEY = 'arbor.rightSidebarWidths';
const RESIZE_MIN = 340;
const RESIZE_MAX = 960;

function loadPanelWidths(): Record<string, number> {
  try {
    const raw = localStorage.getItem(WIDTH_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const widths: Record<string, number> = {};
    for (const [panelId, value] of Object.entries(parsed)) {
      const width = Number(value);
      if (Number.isFinite(width) && width >= RESIZE_MIN && width <= RESIZE_MAX) {
        widths[panelId] = Math.round(width);
      }
    }
    return widths;
  } catch {
    return {};
  }
}

function clampWidth(width: number): number {
  const viewportMax = Math.max(RESIZE_MIN, window.innerWidth - 640);
  return Math.round(Math.min(RESIZE_MAX, viewportMax, Math.max(RESIZE_MIN, width)));
}

interface Props {
  open: boolean;
  activePanelId: string | null;
  params: SidebarPanelParams | null;
  team: Team;
  agents: Agent[];
  onOpenPanel: (panelId: string, params?: SidebarPanelParams) => void;
  onClose: () => void;
  onExpand: () => void;
}

export function RightSidebar({
  open,
  activePanelId,
  params,
  team,
  agents,
  onOpenPanel,
  onClose,
  onExpand,
}: Props) {
  const { t, disabledSidebarPanels } = usePreferences();
  const [panelWidths, setPanelWidths] = useState<Record<string, number>>(loadPanelWidths);
  const [resizing, setResizing] = useState(false);
  const asideRef = useRef<HTMLElement | null>(null);
  const dragRef = useRef<{ startX: number; startWidth: number; panelId: string } | null>(null);

  const visiblePanels = sidebarPanels.filter(
    (panel) => !disabledSidebarPanels.includes(panel.id),
  );
  const activePanel =
    visiblePanels.find((panel) => panel.id === activePanelId) ?? visiblePanels[0] ?? null;

  useEffect(() => {
    const timer = window.setTimeout(() => {
      try {
        localStorage.setItem(WIDTH_STORAGE_KEY, JSON.stringify(panelWidths));
      } catch {
        // storage may be unavailable
      }
    }, 200);
    return () => window.clearTimeout(timer);
  }, [panelWidths]);

  useEffect(() => {
    if (!resizing) return;
    const previousCursor = document.body.style.cursor;
    const previousSelect = document.body.style.userSelect;
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
    return () => {
      document.body.style.cursor = previousCursor;
      document.body.style.userSelect = previousSelect;
    };
  }, [resizing]);

  if (!activePanel) return null;

  if (!open) {
    return (
      <div className="hidden w-10 shrink-0 flex-col items-center gap-1 rounded-2xl bg-white py-2 xl:flex dark:bg-slate-900">
        <button
          type="button"
          onClick={onExpand}
          title={t('sidebarExpand')}
          className="flex h-8 w-8 items-center justify-center rounded-lg bg-indigo-50 text-indigo-600 transition hover:bg-indigo-100 dark:bg-indigo-950/60 dark:text-indigo-300 dark:hover:bg-indigo-900/60"
        >
          <PanelRightOpen className="h-4 w-4" />
        </button>
        <div className="my-1 h-px w-6 bg-slate-200 dark:bg-slate-800" />
        {visiblePanels.map((panel) => (
          <button
            key={panel.id}
            type="button"
            onClick={() => onOpenPanel(panel.id)}
            title={t(panel.titleKey)}
            className="flex h-8 w-8 items-center justify-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-indigo-600 dark:text-slate-500 dark:hover:bg-slate-800 dark:hover:text-indigo-400"
          >
            <panel.icon className="h-4 w-4" />
          </button>
        ))}
      </div>
    );
  }

  const ActivePanel = activePanel.component;
  const defaultWidthClass = activePanel.widthClass ?? 'xl:w-[440px] 2xl:w-[500px]';
  const panelWidth = panelWidths[activePanel.id];
  const widthStyle = panelWidth
    ? ({ ['--right-sidebar-width']: `${panelWidth}px` } as CSSProperties)
    : undefined;

  const beginResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || window.innerWidth < 1280) return;
    const element = asideRef.current;
    if (!element) return;
    event.preventDefault();
    const startWidth = element.getBoundingClientRect().width;
    dragRef.current = { startX: event.clientX, startWidth, panelId: activePanel.id };
    setPanelWidths((prev) => ({ ...prev, [activePanel.id]: Math.round(startWidth) }));
    setResizing(true);
    event.currentTarget.setPointerCapture(event.pointerId);
  };

  const moveResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag) return;
    const nextWidth = clampWidth(drag.startWidth - (event.clientX - drag.startX));
    setPanelWidths((prev) =>
      prev[drag.panelId] === nextWidth ? prev : { ...prev, [drag.panelId]: nextWidth },
    );
  };

  const endResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return;
    dragRef.current = null;
    setResizing(false);
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
  };

  const resetWidth = () => {
    setPanelWidths((prev) => {
      if (!(activePanel.id in prev)) return prev;
      const next = { ...prev };
      delete next[activePanel.id];
      return next;
    });
  };

  return (
    <>
      <div
        className="fixed inset-0 z-40 bg-slate-950/40 backdrop-blur-xs xl:hidden"
        onClick={onClose}
      />
      <aside
        ref={asideRef}
        style={widthStyle}
        className={`fixed inset-y-0 right-0 z-50 flex w-[min(94vw,520px)] flex-col bg-transparent p-2 pb-[calc(0.5rem+env(safe-area-inset-bottom))] xl:relative xl:inset-auto xl:z-auto xl:shrink-0 xl:p-0 ${panelWidth ? 'xl:w-[var(--right-sidebar-width)]' : defaultWidthClass}`}
      >
        <div className="relative flex h-full min-h-0 flex-col overflow-hidden rounded-2xl bg-white shadow-2xl transition-colors dark:bg-slate-900 xl:shadow-none">
          <div className="flex shrink-0 items-center gap-2 border-b border-slate-100 p-1.5 dark:border-slate-800">
            <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
              {visiblePanels.map((panel) => {
                const isActive = panel.id === activePanel.id;
                return (
                  <button
                    key={panel.id}
                    type="button"
                    onClick={() => onOpenPanel(panel.id)}
                    title={t(panel.titleKey)}
                    className={`inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium transition ${
                      isActive
                        ? 'bg-indigo-600 text-white dark:bg-indigo-500'
                        : 'text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'
                    }`}
                  >
                    <panel.icon className="h-3.5 w-3.5" />
                    <span className="hidden sm:inline">{t(panel.titleKey)}</span>
                  </button>
                );
              })}
            </div>
            <button
              type="button"
              onClick={onClose}
              title={t('sidebarCollapse')}
              className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 dark:text-slate-500 dark:hover:bg-slate-800 dark:hover:text-slate-300"
            >
              <PanelRightClose className="h-4 w-4" />
            </button>
          </div>

          <div className="flex min-h-0 flex-1 flex-col p-2">
            <Suspense
              fallback={
                <div className="flex h-full items-center justify-center text-xs text-slate-400 dark:text-slate-500">
                  {t('sidebarLoading')}
                </div>
              }
            >
              <ActivePanel
                key={activePanel.id}
                team={team}
                agents={agents}
                params={params}
                onClose={onClose}
              />
            </Suspense>
          </div>
        </div>

        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={t('sidebarResize')}
          title={t('sidebarResize')}
          onPointerDown={beginResize}
          onPointerMove={moveResize}
          onPointerUp={endResize}
          onPointerCancel={endResize}
          onLostPointerCapture={endResize}
          onDoubleClick={resetWidth}
          className={`group absolute inset-y-0 -left-1.5 z-20 hidden w-3 cursor-col-resize touch-none items-center justify-center xl:flex ${
            resizing
              ? 'bg-indigo-100/60 dark:bg-indigo-950/60'
              : 'hover:bg-slate-100/70 dark:hover:bg-slate-800/60'
          }`}
        >
          <span
            className={`h-10 w-0.5 rounded-full transition-colors ${
              resizing
                ? 'bg-indigo-500 dark:bg-indigo-400'
                : 'bg-slate-200 group-hover:bg-indigo-400 dark:bg-slate-700 dark:group-hover:bg-indigo-500'
            }`}
          />
        </div>
      </aside>
    </>
  );
}
