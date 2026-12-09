import { createTheme, type PaletteMode, type Theme } from '@mui/material/styles';

export const MONO_FONT_FAMILY =
  "'JetBrains Mono', 'Fira Code', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

export function createOctopusTheme(mode: PaletteMode): Theme {
  const isDark = mode === 'dark';

  return createTheme({
    palette: {
      mode,
      primary: {
        main: isDark ? '#c084fc' : '#7e3aa3',
        light: isDark ? '#d8b4fe' : '#9b59b6',
        dark: isDark ? '#9b59b6' : '#632a82',
      },
      secondary: {
        main: isDark ? '#818cf8' : '#6366f1',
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
        default: isDark ? '#0e0b16' : '#f7f5fa',
        paper: isDark ? '#161124' : '#ffffff',
      },
      divider: isDark ? 'rgba(196, 181, 253, 0.16)' : 'rgba(46, 26, 71, 0.10)',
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
            borderColor: isDark ? 'rgba(196, 181, 253, 0.18)' : 'rgba(46, 26, 71, 0.10)',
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
            color: isDark ? '#a89ec0' : '#524466',
            backgroundColor: isDark ? 'rgba(22, 17, 36, 0.72)' : '#f5f2f9',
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
