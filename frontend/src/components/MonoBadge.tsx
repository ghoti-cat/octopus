import { useEffect, useRef, useState } from 'react';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import ContentCopyIcon from '@mui/icons-material/ContentCopy';
import CheckIcon from '@mui/icons-material/Check';
import { MONO_FONT_FAMILY } from '../theme/palette';
import { useI18n } from '../i18n/context';

interface MonoBadgeProps {
  value: string;
  display?: string;
  prefix?: string;
  copyable?: boolean;
  tone?: 'neutral' | 'primary' | 'warning' | 'error';
}

export function InlineCode({ value, padded = false }: { value: string; padded?: boolean }) {
  return (
    <Box
      component="code"
      sx={{
        fontFamily: MONO_FONT_FAMILY,
        fontSize: padded ? '0.88em' : '0.8125rem',
        ...(padded && {
          px: 0.5,
          py: 0.125,
          mx: 0.25,
          borderRadius: 0.75,
          bgcolor: 'action.hover',
        }),
        overflowWrap: 'anywhere',
        wordBreak: 'break-word',
      }}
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
  const { t } = useI18n();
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

  const handleCopy = () => {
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

  return (
    <Box
      component="span"
      sx={(theme) => {
        const isNeutral = tone === 'neutral';
        const paletteTone = isNeutral ? null : theme.palette[tone];
        let fg = theme.palette.text.primary;
        if (paletteTone) {
          fg = theme.palette.mode === 'light' ? paletteTone.dark : paletteTone.main;
        }
        return {
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.5,
          maxWidth: '100%',
          px: 0.9,
          py: 0.25,
          borderRadius: 1,
          border: 1,
          borderColor: paletteTone ? alpha(paletteTone.main, 0.35) : theme.palette.divider,
          bgcolor: paletteTone ? alpha(paletteTone.main, 0.12) : theme.palette.action.hover,
          color: fg,
          fontFamily: MONO_FONT_FAMILY,
          fontSize: '0.78rem',
          fontWeight: 600,
          lineHeight: 1.4,
          overflowWrap: 'anywhere',
          wordBreak: 'break-all',
        };
      }}
    >
      {prefix && (
        <Box component="span" sx={{ fontWeight: 700, flexShrink: 0 }}>
          {prefix}
        </Box>
      )}
      <span style={{ minWidth: 0 }}>{display ?? value}</span>
      {copyable && (
        <Tooltip title={copied ? t('common.copied') : t('common.copy')}>
          <IconButton
            size="small"
            onClick={handleCopy}
            aria-label={t('common.copy')}
            sx={{ p: 0.2, ml: 0.25, flexShrink: 0 }}
          >
            {copied ? (
              <CheckIcon sx={{ fontSize: 13 }} color="success" />
            ) : (
              <ContentCopyIcon sx={{ fontSize: 13 }} />
            )}
          </IconButton>
        </Tooltip>
      )}
    </Box>
  );
}
