import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { formatBytes, formatPercent } from '../utils/format';
import { useI18n } from '../i18n/context';

interface CapacityBarProps {
  liveBytes: number;
  usedBytes: number;
  totalBytes: number;
  compact?: boolean;
}

export function CapacityBar({
  liveBytes,
  usedBytes,
  totalBytes,
  compact = false,
}: CapacityBarProps) {
  const { t } = useI18n();
  const deadBytes = Math.max(0, usedBytes - liveBytes);
  const livePct = formatPercent(liveBytes, totalBytes);
  const deadPct = Math.min(100 - livePct, formatPercent(deadBytes, totalBytes));

  return (
    <Box sx={{ minWidth: compact ? 150 : 200 }}>
      <Box
        sx={{
          display: 'flex',
          height: compact ? 8 : 10,
          borderRadius: 99,
          overflow: 'hidden',
          bgcolor: 'action.hover',
        }}
      >
        {livePct > 0 && (
          <Box
            sx={{
              width: `${livePct}%`,
              bgcolor: 'primary.main',
              transition: 'width 200ms ease',
            }}
          />
        )}
        {deadPct > 0 && (
          <Box
            sx={{
              width: `${deadPct}%`,
              bgcolor: 'warning.main',
              transition: 'width 200ms ease',
            }}
          />
        )}
      </Box>
      <Stack
        direction="row"
        spacing={1.25}
        sx={{ mt: 0.5, flexWrap: 'wrap', alignItems: 'center' }}
      >
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {t('poolDetail.stat.live', { value: formatBytes(liveBytes) })}
        </Typography>
        {deadBytes > 0 && (
          <Typography
            variant="caption"
            color="warning.main"
            sx={{ fontWeight: 600, fontVariantNumeric: 'tabular-nums' }}
          >
            {t('poolDetail.stat.dead', { value: formatBytes(deadBytes) })}
          </Typography>
        )}
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          / {formatBytes(totalBytes)}
        </Typography>
      </Stack>
    </Box>
  );
}
