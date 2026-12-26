import {
  alpha,
  createTheme,
  type PaletteMode,
  type Theme,
  type ThemeOptions,
} from '@mui/material/styles';

const UI_FONT_FAMILY =
  "'Inter', 'SF Pro Text', -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Noto Sans SC', 'Microsoft YaHei', sans-serif";

export const MONO_FONT_FAMILY =
  "'JetBrains Mono', 'SF Mono', 'Cascadia Mono', 'Fira Code', 'Noto Sans Mono', ui-monospace, monospace";

interface OctopusSurfaces {
  canvas: string;
  chrome: string;
  paper: string;
  elevated: string;
  recessed: string;
  tableHead: string;
  overlay: string;
  border: string;
  borderStrong: string;
  floatingShadow: string;
}

const DARK_SURFACES: OctopusSurfaces = {
  canvas: '#0a0d12',
  chrome: '#0e1219',
  paper: '#121721',
  elevated: '#171d29',
  recessed: '#0c1017',
  tableHead: '#161c28',
  overlay: '#1a2130',
  border: 'rgba(148, 163, 184, 0.14)',
  borderStrong: 'rgba(148, 163, 184, 0.24)',
  floatingShadow:
    '0 20px 44px -10px rgba(0, 0, 0, 0.68), 0 8px 18px -6px rgba(0, 0, 0, 0.48), 0 0 0 1px rgba(148, 163, 184, 0.14)',
};

const LIGHT_SURFACES: OctopusSurfaces = {
  canvas: '#f4f6f9',
  chrome: '#ffffff',
  paper: '#ffffff',
  elevated: '#f8fafc',
  recessed: '#f1f5f9',
  tableHead: '#f8fafc',
  overlay: '#ffffff',
  border: 'rgba(15, 23, 42, 0.09)',
  borderStrong: 'rgba(15, 23, 42, 0.18)',
  floatingShadow:
    '0 18px 38px -10px rgba(15, 23, 42, 0.14), 0 6px 14px -4px rgba(15, 23, 42, 0.08), 0 0 0 1px rgba(15, 23, 42, 0.06)',
};

export function getOctopusSurfaces(modeOrTheme: PaletteMode | Theme): OctopusSurfaces {
  const mode = typeof modeOrTheme === 'string' ? modeOrTheme : modeOrTheme.palette.mode;
  return mode === 'dark' ? DARK_SURFACES : LIGHT_SURFACES;
}

export type AccessibleTone = 'primary' | 'secondary' | 'info' | 'success' | 'warning' | 'error';

export function accessibleToneColor(theme: Theme, tone: AccessibleTone): string {
  const paletteTone = theme.palette[tone];
  return theme.palette.mode === 'light' ? paletteTone.dark : paletteTone.main;
}

const DARK_PALETTE_COLORS = {
  primary: { main: '#a78bfa', light: '#c4b5fd', dark: '#8b5cf6', contrastText: '#0a0d12' },
  secondary: { main: '#94a3b8', light: '#cbd5e1', dark: '#94a3b8' },
  info: { main: '#38bdf8', light: '#7dd3fc', dark: '#0284c7' },
  success: { main: '#34d399', light: '#6ee7b7', dark: '#10b981' },
  warning: { main: '#fbbf24', light: '#fcd34d', dark: '#f59e0b' },
  error: { main: '#f87171', light: '#fca5a5', dark: '#ef4444' },
  text: { primary: '#f1f5f9', secondary: '#94a3b8', disabled: '#64748b' },
  action: { hover: 'rgba(148, 163, 184, 0.06)', selected: 'rgba(148, 163, 184, 0.11)' },
} as const;

const LIGHT_PALETTE_COLORS = {
  primary: { main: '#7c3aed', light: '#8b5cf6', dark: '#6d28d9', contrastText: '#ffffff' },
  secondary: { main: '#64748b', light: '#94a3b8', dark: '#475569' },
  info: { main: '#0284c7', light: '#0ea5e9', dark: '#0369a1' },
  success: { main: '#059669', light: '#10b981', dark: '#047857' },
  warning: { main: '#d97706', light: '#f59e0b', dark: '#b45309' },
  error: { main: '#dc2626', light: '#ef4444', dark: '#b91c1c' },
  text: { primary: '#0f172a', secondary: '#475569', disabled: '#94a3b8' },
  action: { hover: 'rgba(15, 23, 42, 0.035)', selected: 'rgba(15, 23, 42, 0.06)' },
} as const;

function buildPaletteOptions(
  mode: PaletteMode,
  surfaces: OctopusSurfaces,
): NonNullable<ThemeOptions['palette']> {
  const tokens = mode === 'dark' ? DARK_PALETTE_COLORS : LIGHT_PALETTE_COLORS;
  return {
    mode,
    ...tokens,
    background: {
      default: surfaces.canvas,
      paper: surfaces.paper,
    },
    divider: surfaces.border,
  };
}

function buildComponentOverrides(
  isDark: boolean,
  surfaces: OctopusSurfaces,
  primaryMain: string,
): NonNullable<ThemeOptions['components']> {
  const floatingPaperStyle = {
    backgroundColor: surfaces.overlay,
    border: `1px solid ${surfaces.border}`,
    boxShadow: surfaces.floatingShadow,
  };

  return {
    MuiCssBaseline: {
      styleOverrides: {
        'html, body, #root': { height: '100%' },
        'html, body': { textAutospace: 'normal' },
        body: {
          fontFeatureSettings: "'cv02', 'cv03', 'cv04', 'cv11'",
          WebkitFontSmoothing: 'antialiased',
          MozOsxFontSmoothing: 'grayscale',
        },
      },
    },
    MuiPaper: {
      defaultProps: { elevation: 0 },
      styleOverrides: {
        root: { backgroundImage: 'none' },
        outlined: { borderColor: surfaces.border },
      },
    },
    MuiCard: {
      defaultProps: { variant: 'outlined' },
      styleOverrides: {
        root: { borderRadius: 8, borderColor: surfaces.border },
      },
    },
    MuiCardContent: {
      styleOverrides: {
        root: {
          padding: 16,
          '&:last-child': { paddingBottom: 16 },
        },
      },
    },
    MuiDialog: {
      styleOverrides: {
        paper: { ...floatingPaperStyle, borderRadius: 8 },
      },
    },
    MuiPopover: {
      styleOverrides: {
        paper: { ...floatingPaperStyle, borderRadius: 6 },
      },
    },
    MuiDrawer: {
      styleOverrides: {
        paper: {
          backgroundColor: surfaces.overlay,
          borderLeft: `1px solid ${surfaces.border}`,
          boxShadow: surfaces.floatingShadow,
        },
      },
    },
    MuiTableCell: {
      styleOverrides: {
        sizeSmall: {
          paddingLeft: 10,
          paddingRight: 10,
        },
        head: {
          fontWeight: 600,
          fontSize: '0.6875rem',
          textTransform: 'uppercase',
          letterSpacing: '0.05em',
          whiteSpace: 'nowrap',
          paddingTop: 9,
          paddingBottom: 9,
          color: isDark ? '#94a3b8' : '#475569',
          backgroundColor: surfaces.tableHead,
          borderBottom: `1px solid ${surfaces.border}`,
        },
        body: {
          verticalAlign: 'middle',
          fontSize: '0.8125rem',
          borderBottomColor: surfaces.border,
        },
      },
    },
    MuiTableRow: {
      styleOverrides: {
        root: {
          '&.MuiTableRow-hover:hover': {
            backgroundColor: isDark ? 'rgba(148, 163, 184, 0.045)' : 'rgba(15, 23, 42, 0.024)',
          },
          '&.Mui-selected': {
            backgroundColor: alpha(primaryMain, isDark ? 0.11 : 0.06),
            '&:hover': {
              backgroundColor: alpha(primaryMain, isDark ? 0.15 : 0.09),
            },
          },
        },
      },
    },
    MuiButton: {
      defaultProps: { disableElevation: true },
      styleOverrides: {
        root: { whiteSpace: 'nowrap', borderRadius: 6 },
        outlined: {
          borderColor: surfaces.borderStrong,
          '&:hover': {
            borderColor: isDark ? 'rgba(148, 163, 184, 0.38)' : 'rgba(15, 23, 42, 0.28)',
          },
        },
        sizeSmall: { fontSize: '0.78125rem', paddingTop: 3, paddingBottom: 3 },
        startIcon: {
          marginRight: 5,
          marginLeft: -2,
          '&.MuiButton-iconSizeSmall': { marginRight: 4 },
        },
        endIcon: { marginLeft: 5, marginRight: -2 },
        iconSizeSmall: { '& > *:first-of-type': { fontSize: 16 } },
      },
    },
    MuiToggleButtonGroup: {
      styleOverrides: {
        root: { backgroundColor: surfaces.recessed, borderRadius: 6 },
        grouped: { borderColor: surfaces.border },
      },
    },
    MuiToggleButton: {
      styleOverrides: {
        root: {
          textTransform: 'none',
          fontWeight: 600,
          fontSize: '0.78125rem',
          color: isDark ? '#94a3b8' : '#475569',
          '&.Mui-selected': {
            color: isDark ? '#f8fafc' : '#0f172a',
            backgroundColor: isDark ? surfaces.elevated : surfaces.paper,
            '&:hover': { backgroundColor: isDark ? '#1e2636' : '#f8fafc' },
          },
        },
      },
    },
    MuiLinearProgress: {
      styleOverrides: {
        root: {
          backgroundColor: isDark ? 'rgba(148, 163, 184, 0.16)' : 'rgba(15, 23, 42, 0.08)',
          borderRadius: 3,
        },
        bar: { borderRadius: 3 },
      },
    },
    MuiTab: {
      styleOverrides: {
        root: {
          minHeight: 42,
          fontWeight: 600,
          fontSize: '0.84375rem',
          '& .MuiTab-iconWrapper': { marginRight: 4 },
        },
      },
    },
    MuiTabs: {
      styleOverrides: {
        root: { minHeight: 42 },
        indicator: { height: 2 },
      },
    },
    MuiChip: {
      styleOverrides: {
        root: { fontWeight: 600, whiteSpace: 'nowrap', borderRadius: 6 },
        sizeSmall: { height: 22, fontSize: '0.72rem' },
        outlined: { borderColor: surfaces.borderStrong },
        iconSmall: { marginLeft: '6px', marginRight: '-3px' },
      },
    },
    MuiAlert: {
      styleOverrides: {
        root: { borderRadius: 6, border: `1px solid ${surfaces.border}` },
      },
    },
    MuiDialogTitle: {
      styleOverrides: {
        root: {
          overflowWrap: 'anywhere',
          wordBreak: 'break-word',
          fontSize: '1.05rem',
          fontWeight: 600,
        },
      },
    },
    MuiDialogContent: {
      styleOverrides: {
        root: { overflowWrap: 'anywhere', wordBreak: 'break-word' },
      },
    },
  };
}

export function createOctopusTheme(mode: PaletteMode): Theme {
  const isDark = mode === 'dark';
  const surfaces = getOctopusSurfaces(mode);
  const primaryMain = isDark ? '#a78bfa' : '#7c3aed';

  return createTheme({
    palette: buildPaletteOptions(mode, surfaces),
    shape: { borderRadius: 6 },
    typography: {
      fontFamily: UI_FONT_FAMILY,
      h4: { fontWeight: 700, letterSpacing: '-0.025em', lineHeight: 1.2 },
      h5: { fontWeight: 700, letterSpacing: '-0.02em', lineHeight: 1.25 },
      h6: { fontWeight: 600, letterSpacing: '-0.015em', lineHeight: 1.3 },
      subtitle1: { fontWeight: 600, letterSpacing: '-0.01em' },
      subtitle2: { fontWeight: 600, letterSpacing: '-0.005em' },
      body2: { fontSize: '0.84375rem', lineHeight: 1.48 },
      caption: { fontSize: '0.75rem', lineHeight: 1.4 },
      button: { textTransform: 'none', fontWeight: 600, letterSpacing: '-0.005em' },
    },
    components: buildComponentOverrides(isDark, surfaces, primaryMain),
  });
}
