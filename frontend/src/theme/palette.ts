import { enUS, zhCN } from '@mui/material/locale';
import {
  alpha,
  createTheme,
  type PaletteMode,
  type Theme,
  type ThemeOptions,
} from '@mui/material/styles';
import type { Locale } from '../i18n/context';

const UI_FONT_FAMILY =
  "'Inter', 'SF Pro Text', -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Noto Sans SC', 'Noto Sans', 'Microsoft YaHei', sans-serif";

export const MONO_FONT_FAMILY =
  "'JetBrains Mono', 'SF Mono', 'Cascadia Mono', 'Fira Code', 'Noto Sans Mono', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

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

function buildChipToneStyle(isDark: boolean, main: string, text: string) {
  return {
    backgroundColor: alpha(main, isDark ? 0.13 : 0.08),
    borderColor: alpha(main, isDark ? 0.32 : 0.25),
    color: text,
    '& .MuiChip-icon': { color: 'inherit' },
    '&.MuiChip-clickable:hover': {
      backgroundColor: alpha(main, isDark ? 0.2 : 0.14),
    },
  };
}

function buildChipOverrides(
  isDark: boolean,
  surfaces: OctopusSurfaces,
  primaryMain: string,
): NonNullable<ThemeOptions['components']>['MuiChip'] {
  const tones = isDark
    ? {
        primary: [primaryMain, '#a78bfa'],
        secondary: ['#94a3b8', '#cbd5e1'],
        info: ['#38bdf8', '#38bdf8'],
        success: ['#34d399', '#34d399'],
        warning: ['#fbbf24', '#fbbf24'],
        error: ['#f87171', '#f87171'],
      }
    : {
        primary: [primaryMain, '#6d28d9'],
        secondary: ['#64748b', '#475569'],
        info: ['#0284c7', '#0369a1'],
        success: ['#059669', '#047857'],
        warning: ['#d97706', '#b45309'],
        error: ['#dc2626', '#b91c1c'],
      };

  return {
    styleOverrides: {
      root: {
        fontWeight: 600,
        whiteSpace: 'nowrap',
        borderRadius: 6,
        border: '1px solid transparent',
      },
      sizeSmall: { height: 22, fontSize: '0.72rem' },
      iconSmall: { marginLeft: '6px', marginRight: '-3px' },
      colorDefault: {
        backgroundColor: surfaces.recessed,
        borderColor: surfaces.borderStrong,
        color: isDark ? '#94a3b8' : '#475569',
        '& .MuiChip-icon': { color: 'inherit' },
      },
      colorPrimary: buildChipToneStyle(isDark, tones.primary[0]!, tones.primary[1]!),
      colorSecondary: buildChipToneStyle(isDark, tones.secondary[0]!, tones.secondary[1]!),
      colorInfo: buildChipToneStyle(isDark, tones.info[0]!, tones.info[1]!),
      colorSuccess: buildChipToneStyle(isDark, tones.success[0]!, tones.success[1]!),
      colorWarning: buildChipToneStyle(isDark, tones.warning[0]!, tones.warning[1]!),
      colorError: buildChipToneStyle(isDark, tones.error[0]!, tones.error[1]!),
    },
  };
}

function buildAlertOverrides(
  isDark: boolean,
  surfaces: OctopusSurfaces,
): NonNullable<ThemeOptions['components']>['MuiAlert'] {
  const tones = isDark
    ? {
        info: {
          backgroundColor: 'rgba(14, 116, 144, 0.13)',
          borderColor: 'rgba(56, 189, 248, 0.26)',
        },
        success: {
          backgroundColor: 'rgba(16, 185, 129, 0.12)',
          borderColor: 'rgba(52, 211, 153, 0.26)',
        },
        warning: {
          backgroundColor: 'rgba(245, 158, 11, 0.12)',
          borderColor: 'rgba(251, 191, 36, 0.28)',
        },
        error: {
          backgroundColor: 'rgba(239, 68, 68, 0.13)',
          borderColor: 'rgba(248, 113, 113, 0.28)',
        },
      }
    : {
        info: { borderColor: 'rgba(2, 132, 199, 0.22)' },
        success: { borderColor: 'rgba(5, 150, 105, 0.22)' },
        warning: { borderColor: 'rgba(217, 119, 6, 0.24)' },
        error: { borderColor: 'rgba(220, 38, 38, 0.24)' },
      };

  return {
    styleOverrides: {
      root: {
        borderRadius: 6,
        alignItems: 'flex-start',
        border: `1px solid ${surfaces.border}`,
      },
      standardInfo: tones.info,
      standardSuccess: tones.success,
      standardWarning: tones.warning,
      standardError: tones.error,
    },
  };
}

interface ModeStyleTokens {
  mutedText: string;
  strongText: string;
  hoverBorder: string;
  inputBg: string;
  inputFocusBg: string;
  inputFocusRing: string;
  tableRowHover: string;
  tableRowSelected: string;
  tableRowSelectedHover: string;
  outlinedHoverBg: string;
  toggleSelectedBg: string;
  toggleSelectedHoverBg: string;
  progressTrack: string;
}

function getModeStyleTokens(
  isDark: boolean,
  surfaces: OctopusSurfaces,
  primaryMain: string,
): ModeStyleTokens {
  return isDark
    ? {
        mutedText: '#94a3b8',
        strongText: '#f1f5f9',
        hoverBorder: 'rgba(148, 163, 184, 0.38)',
        inputBg: surfaces.recessed,
        inputFocusBg: surfaces.paper,
        inputFocusRing: `0 0 0 3px ${alpha(primaryMain, 0.18)}`,
        tableRowHover: 'rgba(148, 163, 184, 0.045)',
        tableRowSelected: alpha(primaryMain, 0.11),
        tableRowSelectedHover: alpha(primaryMain, 0.15),
        outlinedHoverBg: 'rgba(148, 163, 184, 0.06)',
        toggleSelectedBg: surfaces.elevated,
        toggleSelectedHoverBg: '#1e2636',
        progressTrack: 'rgba(148, 163, 184, 0.16)',
      }
    : {
        mutedText: '#475569',
        strongText: '#0f172a',
        hoverBorder: 'rgba(15, 23, 42, 0.28)',
        inputBg: surfaces.paper,
        inputFocusBg: '#ffffff',
        inputFocusRing: `0 0 0 3px ${alpha(primaryMain, 0.12)}`,
        tableRowHover: 'rgba(15, 23, 42, 0.024)',
        tableRowSelected: alpha(primaryMain, 0.06),
        tableRowSelectedHover: alpha(primaryMain, 0.09),
        outlinedHoverBg: 'rgba(15, 23, 42, 0.035)',
        toggleSelectedBg: surfaces.paper,
        toggleSelectedHoverBg: '#f8fafc',
        progressTrack: 'rgba(15, 23, 42, 0.08)',
      };
}

function buildComponentOverrides(
  isDark: boolean,
  surfaces: OctopusSurfaces,
  primaryMain: string,
  locale: Locale,
): NonNullable<ThemeOptions['components']> {
  const modeTokens = getModeStyleTokens(isDark, surfaces, primaryMain);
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
    MuiBackdrop: {
      styleOverrides: {
        root: {
          '&:not(.MuiBackdrop-invisible)': {
            backgroundColor: 'rgba(6, 10, 16, 0.58)',
            backdropFilter: 'blur(3px)',
          },
        },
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
        paperFullScreen: { borderRadius: 0, border: 'none' },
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
          borderColor: surfaces.border,
          boxShadow: surfaces.floatingShadow,
        },
      },
    },
    MuiOutlinedInput: {
      styleOverrides: {
        root: {
          borderRadius: 6,
          backgroundColor: modeTokens.inputBg,
          transition: 'background-color 150ms ease, box-shadow 150ms ease',
          '& .MuiOutlinedInput-notchedOutline': {
            borderColor: surfaces.borderStrong,
          },
          '&:hover .MuiOutlinedInput-notchedOutline': {
            borderColor: modeTokens.hoverBorder,
          },
          '&.Mui-focused': {
            backgroundColor: modeTokens.inputFocusBg,
            boxShadow: modeTokens.inputFocusRing,
          },
        },
      },
    },
    MuiFormHelperText: {
      styleOverrides: {
        root: {
          marginLeft: 2,
          marginRight: 2,
          marginTop: 5,
          lineHeight: 1.45,
        },
      },
    },
    MuiTableCell: {
      styleOverrides: {
        sizeSmall: {
          paddingLeft: 12,
          paddingRight: 12,
        },
        head: {
          fontWeight: 600,
          fontSize: '0.6875rem',
          textTransform: 'uppercase',
          letterSpacing: locale === 'zh' ? '0.02em' : '0.05em',
          whiteSpace: 'nowrap',
          paddingTop: 9,
          paddingBottom: 9,
          color: modeTokens.mutedText,
          backgroundColor: surfaces.tableHead,
          borderBottom: `1px solid ${surfaces.border}`,
        },
        body: {
          verticalAlign: 'middle',
          fontSize: '0.8125rem',
          paddingTop: 11,
          paddingBottom: 11,
          borderBottomColor: surfaces.border,
        },
      },
    },
    MuiTableRow: {
      styleOverrides: {
        root: {
          '&.MuiTableRow-hover:hover': {
            backgroundColor: modeTokens.tableRowHover,
          },
          '&.Mui-selected': {
            backgroundColor: modeTokens.tableRowSelected,
            '&:hover': {
              backgroundColor: modeTokens.tableRowSelectedHover,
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
            borderColor: modeTokens.hoverBorder,
          },
        },
        outlinedPrimary: {
          color: modeTokens.strongText,
          borderColor: surfaces.borderStrong,
          '&:hover': {
            borderColor: modeTokens.hoverBorder,
            backgroundColor: modeTokens.outlinedHoverBg,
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
          color: modeTokens.mutedText,
          '&.Mui-selected': {
            color: modeTokens.strongText,
            backgroundColor: modeTokens.toggleSelectedBg,
            '&:hover': { backgroundColor: modeTokens.toggleSelectedHoverBg },
          },
        },
      },
    },
    MuiLinearProgress: {
      styleOverrides: {
        root: {
          backgroundColor: modeTokens.progressTrack,
          borderRadius: 3,
        },
        bar: { borderRadius: 3 },
      },
    },
    MuiTab: {
      styleOverrides: {
        root: {
          minHeight: 42,
          textTransform: 'none',
          fontWeight: 600,
          fontSize: '0.84375rem',
          '& .MuiTab-iconWrapper': { marginRight: 5 },
        },
      },
    },
    MuiTabs: {
      styleOverrides: {
        root: { minHeight: 42 },
        indicator: { height: 2 },
      },
    },
    MuiChip: buildChipOverrides(isDark, surfaces, primaryMain),
    MuiAlert: buildAlertOverrides(isDark, surfaces),
    MuiDialogTitle: {
      styleOverrides: {
        root: {
          padding: '16px 22px',
          overflowWrap: 'anywhere',
          wordBreak: 'break-word',
          fontSize: '1.05rem',
          fontWeight: 600,
        },
      },
    },
    MuiDialogContent: {
      styleOverrides: {
        root: {
          padding: '18px 22px',
          overflowWrap: 'anywhere',
          wordBreak: 'break-word',
        },
      },
    },
    MuiDialogActions: {
      styleOverrides: {
        root: {
          padding: '12px 22px',
          gap: 4,
        },
      },
    },
  };
}

export function createOctopusTheme(mode: PaletteMode, locale: Locale = 'en'): Theme {
  const isDark = mode === 'dark';
  const surfaces = getOctopusSurfaces(mode);
  const primaryMain = isDark ? '#a78bfa' : '#7c3aed';

  return createTheme(
    {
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
      components: buildComponentOverrides(isDark, surfaces, primaryMain, locale),
    },
    locale === 'zh' ? zhCN : enUS,
  );
}
