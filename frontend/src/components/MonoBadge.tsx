import { useEffect, useRef, useState } from 'react';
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

  const colorMap = {
    neutral: { bg: 'action.hover', fg: 'text.primary', border: 'divider' },
    primary: { bg: 'primary.main', fg: 'primary.contrastText', border: 'primary.main' },
    warning: { bg: 'warning.light', fg: 'warning.contrastText', border: 'warning.main' },
    error: { bg: 'error.light', fg: 'error.contrastText', border: 'error.main' },
  } as const;

  const colors = colorMap[tone];

  return (
    <Box
      component="span"
      sx={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 0.5,
        maxWidth: '100%',
        px: 0.9,
        py: 0.25,
        borderRadius: 1,
        border: 1,
        borderColor: colors.border,
        bgcolor: tone === 'neutral' ? colors.bg : undefined,
        color: tone === 'neutral' ? colors.fg : `${tone}.main`,
        fontFamily: MONO_FONT_FAMILY,
        fontSize: '0.78rem',
        fontWeight: 600,
        lineHeight: 1.4,
        overflowWrap: 'anywhere',
        wordBreak: 'break-all',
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
