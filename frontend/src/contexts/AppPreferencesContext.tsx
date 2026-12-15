import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { translations, type Lang, type TranslationKey } from '../i18n/translations';
import { getActorName, setActorNameStorage } from '../api/client';

export type Theme = 'light' | 'dark';
export type SendShortcut = 'enter' | 'ctrl_enter';

interface PreferencesContextValue {
  lang: Lang;
  setLang: (lang: Lang) => void;
  toggleLang: () => void;
  theme: Theme;
  setTheme: (theme: Theme) => void;
  toggleTheme: () => void;
  sendShortcut: SendShortcut;
  setSendShortcut: (shortcut: SendShortcut) => void;
  messagePageSize: number;
  setMessagePageSize: (size: number) => void;
  actorName: string;
  setActorName: (name: string) => void;
  disabledSidebarPanels: string[];
  setSidebarPanelEnabled: (panelId: string, enabled: boolean) => void;
  showAllSidebarPanels: () => void;
  t: (key: TranslationKey, vars?: Record<string, string | number>) => string;
}

const PreferencesContext = createContext<PreferencesContextValue | null>(null);

function detectInitialLang(): Lang {
  const saved = localStorage.getItem('arbor_lang');
  if (saved === 'zh' || saved === 'en') return saved;
  return navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en';
}

function detectInitialTheme(): Theme {
  const saved = localStorage.getItem('arbor_theme');
  if (saved === 'light' || saved === 'dark') return saved;
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

function detectInitialSendShortcut(): SendShortcut {
  const saved = localStorage.getItem('arbor_send_shortcut');
  if (saved === 'enter' || saved === 'ctrl_enter') return saved;
  return 'enter';
}

function detectInitialPageSize(): number {
  const saved = Number(localStorage.getItem('arbor_page_size'));
  if ([20, 30, 50, 80].includes(saved)) return saved;
  return 30;
}

const SIDEBAR_PANELS_STORAGE_KEY = 'arbor.sidebarDisabledPanels';

function detectInitialDisabledSidebarPanels(): string[] {
  try {
    const raw = localStorage.getItem(SIDEBAR_PANELS_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((id): id is string => typeof id === 'string');
  } catch {
    return [];
  }
}

export function AppPreferencesProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(detectInitialLang);
  const [theme, setThemeState] = useState<Theme>(detectInitialTheme);
  const [sendShortcut, setSendShortcutState] = useState<SendShortcut>(detectInitialSendShortcut);
  const [messagePageSize, setMessagePageSizeState] = useState<number>(detectInitialPageSize);
  const [actorName, setActorNameState] = useState<string>(() => getActorName());
  const [disabledSidebarPanels, setDisabledSidebarPanels] = useState<string[]>(
    detectInitialDisabledSidebarPanels,
  );

  useEffect(() => {
    localStorage.setItem('arbor_lang', lang);
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
    document.title = translations[lang].appTitle;
  }, [lang]);

  useEffect(() => {
    localStorage.setItem('arbor_theme', theme);
    const root = document.documentElement;
    if (theme === 'dark') {
      root.classList.add('dark');
      root.style.colorScheme = 'dark';
    } else {
      root.classList.remove('dark');
      root.style.colorScheme = 'light';
    }
  }, [theme]);

  useEffect(() => {
    localStorage.setItem('arbor_send_shortcut', sendShortcut);
  }, [sendShortcut]);

  useEffect(() => {
    localStorage.setItem('arbor_page_size', String(messagePageSize));
  }, [messagePageSize]);

  useEffect(() => {
    setActorNameStorage(actorName);
  }, [actorName]);

  useEffect(() => {
    localStorage.setItem(SIDEBAR_PANELS_STORAGE_KEY, JSON.stringify(disabledSidebarPanels));
  }, [disabledSidebarPanels]);

  const setLang = (next: Lang) => setLangState(next);
  const toggleLang = () => setLangState((prev) => (prev === 'zh' ? 'en' : 'zh'));
  const setTheme = (next: Theme) => setThemeState(next);
  const toggleTheme = () => setThemeState((prev) => (prev === 'light' ? 'dark' : 'light'));
  const setSendShortcut = (next: SendShortcut) => setSendShortcutState(next);
  const setMessagePageSize = (next: number) => setMessagePageSizeState(next);
  const setActorName = (next: string) => setActorNameState(next);
  const setSidebarPanelEnabled = (panelId: string, enabled: boolean) => {
    setDisabledSidebarPanels((prev) => {
      if (enabled) return prev.filter((id) => id !== panelId);
      return prev.includes(panelId) ? prev : [...prev, panelId];
    });
  };
  const showAllSidebarPanels = () => setDisabledSidebarPanels([]);

  const t = (key: TranslationKey, vars?: Record<string, string | number>): string => {
    let str: string = translations[lang][key] ?? translations.zh[key] ?? key;
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        str = str.replaceAll(`{${k}}`, String(v));
      }
    }
    return str;
  };

  return (
    <PreferencesContext.Provider
      value={{
        lang,
        setLang,
        toggleLang,
        theme,
        setTheme,
        toggleTheme,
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
      }}
    >
      {children}
    </PreferencesContext.Provider>
  );
}

export function usePreferences() {
  const ctx = useContext(PreferencesContext);
  if (!ctx) {
    throw new Error('usePreferences must be used within AppPreferencesProvider');
  }
  return ctx;
}
