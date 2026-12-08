import { App as AntApp, theme as antdTheme, ConfigProvider } from 'antd';
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from 'react';

export type ThemeMode = 'light' | 'dark';

/** 与 config/config.ts 中预渲染脚本使用的 key 保持一致。 */
export const THEME_STORAGE_KEY = 'axivow.theme';

function systemTheme(): ThemeMode {
  if (typeof window === 'undefined' || !window.matchMedia) return 'light';
  return window.matchMedia('(prefers-color-scheme: dark)').matches
    ? 'dark'
    : 'light';
}

function readStoredTheme(): ThemeMode | null {
  try {
    const value = window.localStorage.getItem(THEME_STORAGE_KEY);
    return value === 'light' || value === 'dark' ? value : null;
  } catch {
    return null;
  }
}

type ThemeContextValue = {
  mode: ThemeMode;
  setMode: (mode: ThemeMode) => void;
  toggle: () => void;
};

const ThemeContext = createContext<ThemeContextValue>({
  mode: 'light',
  setMode: () => {},
  toggle: () => {},
});

export function useThemeMode(): ThemeContextValue {
  return useContext(ThemeContext);
}

function ThemeModeProvider({ children }: { children: ReactNode }) {
  // 未手动选择过时跟随系统；选择后以本地存储为准。
  const [stored, setStored] = useState<ThemeMode | null>(readStoredTheme);
  const [system, setSystem] = useState<ThemeMode>(systemTheme);
  const mode = stored ?? system;

  useEffect(() => {
    const query = window.matchMedia?.('(prefers-color-scheme: dark)');
    if (!query) return;
    const onChange = (event: MediaQueryListEvent) => {
      setSystem(event.matches ? 'dark' : 'light');
    };
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);

  useEffect(() => {
    const root = document.documentElement;
    root.setAttribute('data-theme', mode);
    root.style.colorScheme = mode;
  }, [mode]);

  const setMode = useCallback((next: ThemeMode) => {
    setStored(next);
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // 隐私模式等场景写入失败时，本次会话内仍按选择渲染。
    }
  }, []);

  const value = useMemo<ThemeContextValue>(
    () => ({
      mode,
      setMode,
      toggle: () => setMode(mode === 'dark' ? 'light' : 'dark'),
    }),
    [mode, setMode],
  );

  return (
    <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
  );
}

function ThemeConfig({ children }: { children: ReactNode }) {
  const { mode } = useThemeMode();
  const algorithm =
    mode === 'dark' ? antdTheme.darkAlgorithm : antdTheme.defaultAlgorithm;

  return (
    <ConfigProvider
      theme={{ algorithm, token: { fontFamily: 'AlibabaSans, sans-serif' } }}
      variant="filled"
    >
      <AntApp>{children}</AntApp>
    </ConfigProvider>
  );
}

/**
 * 应用根主题：向全站提供浅色/深色算法、data-theme 与 antd App 上下文。
 */
export function ThemeRoot({ children }: { children: ReactNode }) {
  return (
    <ThemeModeProvider>
      <ThemeConfig>{children}</ThemeConfig>
    </ThemeModeProvider>
  );
}
