import { useEffect, useRef, useState } from 'react';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import ContentCopyIcon from '@mui/icons-material/ContentCopy';
import CheckIcon from '@mui/icons-material/Check';
import { useI18n } from '../i18n/context';
import {
  MONO_FONT_FAMILY,
  accessibleToneColor,
  getOctopusSurfaces,
  type AccessibleTone,
} from '../theme/palette';

type BadgeTone = 'neutral' | AccessibleTone;

interface MonoBadgeProps {
  value: string;
  display?: string;
  prefix?: string;
  copyable?: boolean;
  tone?: BadgeTone;
}

interface VolumeTagBadgeProps {
  value: string;
  prefix?: string;
  copyable?: boolean;
  tone?: 'neutral' | 'warning' | 'error';
  cleaning?: boolean;
}

function useCopyFeedback(value: string) {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    },
    [],
  );

  const copy = () => {
    const promise = navigator.clipboard?.writeText(value);
    if (promise) {
      promise.catch(() => undefined);
    }
    setCopied(true);
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      setCopied(false);
    }, 1500);
  };

  return { copied, copy };
}

function CopyAdornmentButton({ copied, onCopy }: { copied: boolean; onCopy: () => void }) {
  const { t } = useI18n();
  return (
    <Tooltip title={copied ? t('common.copied') : t('common.copy')}>
      <IconButton
        size="small"
        onClick={onCopy}
        aria-label={t('common.copy')}
        sx={{ p: 0.2, ml: 0.25, flexShrink: 0 }}
      >
        {copied ? (
          <CheckIcon sx={{ fontSize: 12.5 }} color="success" />
        ) : (
          <ContentCopyIcon sx={{ fontSize: 12.5 }} />
        )}
      </IconButton>
    </Tooltip>
  );
}

export function InlineCode({ value, padded = false }: { value: string; padded?: boolean }) {
  return (
    <Box
      component="code"
      sx={(theme) => ({
        fontFamily: MONO_FONT_FAMILY,
        fontSize: padded ? '0.86em' : '0.78125rem',
        fontVariantNumeric: 'tabular-nums',
        ...(padded && {
          px: 0.5,
          py: 0.125,
          mx: 0.25,
          borderRadius: '4px',
          border: '1px solid',
          borderColor: getOctopusSurfaces(theme).border,
          bgcolor: getOctopusSurfaces(theme).recessed,
        }),
        overflowWrap: 'anywhere',
        wordBreak: 'break-word',
      })}
    >
      {value}
    </Box>
  );
}

export function MonoBadge({
  value,
  display,
  prefix,
  copyable = false,
  tone = 'neutral',
}: MonoBadgeProps) {
  const { copied, copy } = useCopyFeedback(value);

  return (
    <Box
      component="span"
      sx={(theme) => {
        const surfaces = getOctopusSurfaces(theme);
        const isNeutral = tone === 'neutral';
        const paletteTone = isNeutral ? null : theme.palette[tone];
        const fg = isNeutral ? theme.palette.text.primary : accessibleToneColor(theme, tone);
        return {
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.5,
          maxWidth: '100%',
          px: 0.75,
          py: 0.2,
          borderRadius: '5px',
          border: '1px solid',
          borderColor: paletteTone ? alpha(paletteTone.main, 0.32) : surfaces.borderStrong,
          bgcolor: paletteTone ? alpha(paletteTone.main, 0.1) : surfaces.recessed,
          color: fg,
          fontFamily: MONO_FONT_FAMILY,
          fontVariantNumeric: 'tabular-nums',
          fontSize: '0.75rem',
          fontWeight: 600,
          lineHeight: 1.4,
          overflowWrap: 'anywhere',
          wordBreak: 'break-all',
        };
      }}
    >
      {prefix && (
        <Box component="span" sx={{ color: 'text.secondary', fontWeight: 600, flexShrink: 0 }}>
          {prefix}
        </Box>
      )}
      <span style={{ minWidth: 0 }}>{display ?? value}</span>
      {copyable && <CopyAdornmentButton copied={copied} onCopy={copy} />}
    </Box>
  );
}

/**
 * Physical LTO cartridge barcode VOLSER label badge with vertical Tri-Optic
 * barcode stripes and diagonal amber hazard band for `CLN*` cleaning media.
 */
export function VolumeTagBadge({
  value,
  prefix,
  copyable = false,
  tone = 'neutral',
  cleaning,
}: VolumeTagBadgeProps) {
  const { copied, copy } = useCopyFeedback(value);
  const isCleaning = cleaning ?? /^CLN/i.test(value.trim());
  const effectiveTone = isCleaning && tone === 'neutral' ? 'warning' : tone;

  return (
    <Box
      component="span"
      sx={(theme) => {
        const isDark = theme.palette.mode === 'dark';
        const surfaces = getOctopusSurfaces(theme);
        const isNeutral = effectiveTone === 'neutral';
        const accent = isNeutral ? theme.palette.text.secondary : theme.palette[effectiveTone].main;
        const fg = isNeutral
          ? theme.palette.text.primary
          : accessibleToneColor(theme, effectiveTone);
        const neutralBg = isDark ? '#151b26' : '#f8fafc';
        const toneBorderAlpha = isDark ? 0.42 : 0.34;
        const toneBgAlpha = isDark ? 0.13 : 0.08;

        return {
          position: 'relative',
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.625,
          maxWidth: '100%',
          height: 23,
          pl: 0.75,
          pr: isCleaning ? 1.35 : 0.85,
          borderRadius: '5px',
          border: '1px solid',
          borderColor: isNeutral ? surfaces.borderStrong : alpha(accent, toneBorderAlpha),
          bgcolor: isNeutral ? neutralBg : alpha(accent, toneBgAlpha),
          color: fg,
          fontFamily: MONO_FONT_FAMILY,
          fontVariantNumeric: 'tabular-nums',
          fontSize: '0.75rem',
          fontWeight: 700,
          letterSpacing: '0.03em',
          lineHeight: 1,
          whiteSpace: 'nowrap',
          overflow: 'hidden',
          ...(isCleaning && {
            '&::after': {
              content: '""',
              position: 'absolute',
              top: 0,
              right: 0,
              bottom: 0,
              width: 6,
              backgroundImage: `repeating-linear-gradient(-45deg, ${alpha(
                theme.palette.warning.main,
                0.75,
              )} 0px, ${alpha(theme.palette.warning.main, 0.75)} 2px, transparent 2px, transparent 4px)`,
              borderLeft: `1px solid ${alpha(theme.palette.warning.main, 0.35)}`,
            },
          }),
        };
      }}
    >
      <Box
        component="span"
        aria-hidden="true"
        sx={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: '1.5px',
          height: 11,
          opacity: 0.65,
          flexShrink: 0,
        }}
      >
        <Box component="span" sx={{ width: '1.5px', height: '100%', bgcolor: 'currentColor' }} />
        <Box component="span" sx={{ width: '1px', height: '100%', bgcolor: 'currentColor' }} />
        <Box component="span" sx={{ width: '2px', height: '100%', bgcolor: 'currentColor' }} />
        <Box component="span" sx={{ width: '1px', height: '100%', bgcolor: 'currentColor' }} />
      </Box>
      {prefix && (
        <Box
          component="span"
          sx={{
            color: 'text.secondary',
            fontWeight: 600,
            fontSize: '0.68rem',
            letterSpacing: '0.01em',
            flexShrink: 0,
          }}
        >
          {prefix}
        </Box>
      )}
      <span>{value}</span>
      {copyable && <CopyAdornmentButton copied={copied} onCopy={copy} />}
    </Box>
  );
}
