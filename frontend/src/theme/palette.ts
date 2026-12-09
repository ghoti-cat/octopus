import { createTheme, type PaletteMode, type Theme } from '@mui/material/styles';

export const MONO_FONT_FAMILY =
  "'JetBrains Mono', 'Fira Code', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

export function createOctopusTheme(mode: PaletteMode): Theme {
  const isDark = mode === 'dark';

  return createTheme({
    palette: {
      mode,
      primary: {
        main: isDark ? '#38bdf8' : '#0f766e',
        light: isDark ? '#7dd3fc' : '#14b8a6',
        dark: isDark ? '#0284c7' : '#115e59',
      },
      secondary: {
        main: isDark ? '#a78bfa' : '#4f46e5',
      },
      warning: {
        main: isDark ? '#fbbf24' : '#d97706',
      },
      error: {
        main: isDark ? '#f87171' : '#dc2626',
      },
      success: {
        main: isDark ? '#34d399' : '#059669',
      },
      background: {
        default: isDark ? '#0b1120' : '#f4f6f8',
        paper: isDark ? '#111827' : '#ffffff',
      },
      divider: isDark ? 'rgba(148, 163, 184, 0.16)' : 'rgba(15, 23, 42, 0.10)',
    },
    shape: {
      borderRadius: 10,
    },
    typography: {
      fontFamily: "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif",
      h4: { fontWeight: 700, letterSpacing: '-0.02em' },
      h5: { fontWeight: 700, letterSpacing: '-0.015em' },
      h6: { fontWeight: 600, letterSpacing: '-0.01em' },
      subtitle1: { fontWeight: 600 },
      button: { textTransform: 'none', fontWeight: 600 },
    },
    components: {
      MuiPaper: {
        defaultProps: { elevation: 0 },
        styleOverrides: {
          root: {
            backgroundImage: 'none',
          },
          outlined: {
            borderColor: isDark ? 'rgba(148, 163, 184, 0.18)' : 'rgba(15, 23, 42, 0.10)',
          },
        },
      },
      MuiCard: {
        defaultProps: { variant: 'outlined' },
      },
      MuiTableCell: {
        styleOverrides: {
          head: {
            fontWeight: 600,
            fontSize: '0.75rem',
            textTransform: 'uppercase',
            letterSpacing: '0.04em',
            whiteSpace: 'nowrap',
            color: isDark ? '#94a3b8' : '#475569',
            backgroundColor: isDark ? 'rgba(15, 23, 42, 0.65)' : '#f8fafc',
          },
          body: {
            verticalAlign: 'middle',
          },
        },
      },
      MuiButton: {
        styleOverrides: {
          root: { whiteSpace: 'nowrap' },
        },
      },
      MuiChip: {
        styleOverrides: {
          root: { fontWeight: 500, whiteSpace: 'nowrap' },
        },
      },
      MuiDialogTitle: {
        styleOverrides: {
          root: { overflowWrap: 'anywhere', wordBreak: 'break-word' },
        },
      },
      MuiDialogContent: {
        styleOverrides: {
          root: { overflowWrap: 'anywhere', wordBreak: 'break-word' },
        },
      },
    },
  });
}
