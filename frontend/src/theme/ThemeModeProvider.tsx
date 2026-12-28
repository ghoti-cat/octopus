import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import CssBaseline from '@mui/material/CssBaseline';
import { ThemeProvider, type PaletteMode } from '@mui/material/styles';
import { useI18n } from '../i18n/context';
import { writeStorage } from '../utils/storage';
import {
  THEME_STORAGE_KEY,
  ThemeModeContext,
  getSystemColorScheme,
  loadInitialThemeMode,
  type ThemeMode,
} from './context';
import { createOctopusTheme, getOctopusSurfaces } from './palette';

export function ThemeModeProvider({ children }: { children: ReactNode }) {
  const { locale } = useI18n();
  const [mode, setModeState] = useState<ThemeMode>(() => loadInitialThemeMode());
  const [systemMode, setSystemMode] = useState<PaletteMode>(() => getSystemColorScheme());

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return undefined;
    }
    const media = window.matchMedia('(prefers-color-scheme: dark)');
    const handleChange = (event: MediaQueryListEvent) => {
      setSystemMode(event.matches ? 'dark' : 'light');
    };
    media.addEventListener('change', handleChange);
    return () => media.removeEventListener('change', handleChange);
  }, []);

  const setMode = useCallback((next: ThemeMode) => {
    setModeState(next);
    writeStorage(THEME_STORAGE_KEY, next);
  }, []);

  const resolvedMode: PaletteMode = mode === 'system' ? systemMode : mode;

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const color = getOctopusSurfaces(resolvedMode).chrome;
    const existing = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]');
    if (existing.length === 0) {
      const meta = document.createElement('meta');
      meta.name = 'theme-color';
      meta.content = color;
      document.head.appendChild(meta);
      return;
    }
    existing.forEach((meta) => {
      meta.content = color;
    });
  }, [resolvedMode]);

  const theme = useMemo(() => createOctopusTheme(resolvedMode, locale), [resolvedMode, locale]);
  const value = useMemo(() => ({ mode, resolvedMode, setMode }), [mode, resolvedMode, setMode]);

  return (
    <ThemeModeContext.Provider value={value}>
      <ThemeProvider theme={theme}>
        <CssBaseline enableColorScheme />
        {children}
      </ThemeProvider>
    </ThemeModeContext.Provider>
  );
}
