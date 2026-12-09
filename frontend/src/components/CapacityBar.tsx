import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import type { TapeSegment } from '../api/types';
import { useI18n } from '../i18n/context';
import { formatBytes } from '../utils/format';

interface CapacityBarProps {
  liveBytes: number;
  usedBytes: number;
  logicalLiveBytes?: number;
  deadBytes?: number;
  totalBytes: number;
  segments?: TapeSegment[];
  compact?: boolean;
  inline?: boolean;
}

function LegendDot({ color }: { color: string }) {
  return (
    <Box
      component="span"
      sx={{
        display: 'inline-block',
        width: 7,
        height: 7,
        borderRadius: '50%',
        bgcolor: color,
        flexShrink: 0,
      }}
    />
  );
}

function buildDisplaySegments(
  liveBytes: number,
  deadBytes: number,
  segments?: TapeSegment[],
): TapeSegment[] {
  if (segments && segments.length > 0) {
    return segments.filter((seg) => seg.bytes > 0);
  }
  const fallback: TapeSegment[] = [];
  if (liveBytes > 0) {
    fallback.push({ kind: 'live', bytes: liveBytes });
  }
  if (deadBytes > 0) {
    fallback.push({ kind: 'reclaimable', bytes: deadBytes });
  }
  return fallback;
}

export function CapacityBar({
  liveBytes,
  usedBytes,
  logicalLiveBytes,
  deadBytes: deadBytesProp,
  totalBytes,
  segments,
  compact = false,
  inline = false,
}: CapacityBarProps) {
  const { t } = useI18n();
  const deadBytes = deadBytesProp ?? Math.max(0, usedBytes - liveBytes);
  const freeBytes = Math.max(0, totalBytes - usedBytes);
  const showOriginal =
    logicalLiveBytes !== undefined && logicalLiveBytes > 0 && logicalLiveBytes !== liveBytes;
  const ratio = showOriginal && liveBytes > 0 ? logicalLiveBytes / liveBytes : 0;
  const displaySegments = buildDisplaySegments(liveBytes, deadBytes, segments);

  // Scale segment widths to totalBytes, keeping total width within 100%.
  let remainingPct = 100;
  const bars =
    totalBytes > 0
      ? displaySegments.map((seg, idx) => {
          const rawPct = (seg.bytes / totalBytes) * 100;
          const widthPct = Math.min(remainingPct, Math.max(0, rawPct));
          remainingPct = Math.max(0, remainingPct - widthPct);
          return {
            key: `${seg.kind}-${idx}`,
            kind: seg.kind,
            bytes: seg.bytes,
            widthPct,
          };
        })
      : [];

  const renderLiveLabel = () => {
    if (!showOriginal || logicalLiveBytes === undefined) {
      return t('poolDetail.stat.live', { value: formatBytes(liveBytes) });
    }
    if (ratio > 1) {
      return t('poolDetail.stat.liveCompressed', {
        used: formatBytes(liveBytes),
        original: formatBytes(logicalLiveBytes),
        ratio: ratio.toFixed(2),
      });
    }
    return t('poolDetail.stat.liveCompressedNoRatio', {
      used: formatBytes(liveBytes),
      original: formatBytes(logicalLiveBytes),
    });
  };

  const track = (
    <Box
      data-testid="capacity-bar-track"
      sx={{
        display: 'flex',
        height: compact ? 8 : 10,
        width: inline ? { xs: '100%', sm: 160 } : '100%',
        flexShrink: 0,
        borderRadius: 99,
        overflow: 'hidden',
        bgcolor: 'action.hover',
        border: 1,
        borderColor: 'divider',
      }}
    >
      {bars.map((bar) => (
        <Tooltip
          key={bar.key}
          title={
            bar.kind === 'live'
              ? t('poolDetail.stat.live', { value: formatBytes(bar.bytes) })
              : t('poolDetail.stat.dead', { value: formatBytes(bar.bytes) })
          }
        >
          <Box
            data-segment-kind={bar.kind}
            sx={{
              width: `${bar.widthPct}%`,
              minWidth: bar.bytes > 0 ? 2 : 0,
              bgcolor: bar.kind === 'live' ? 'primary.main' : 'warning.main',
              transition: 'width 200ms ease',
            }}
          />
        </Tooltip>
      ))}
    </Box>
  );

  const legend = (
    <Stack
      direction="row"
      spacing={1.25}
      sx={{ mt: inline ? 0 : 0.625, flexWrap: 'wrap', alignItems: 'center' }}
      useFlexGap
    >
      <Stack direction="row" spacing={0.5} alignItems="center">
        <LegendDot color="primary.main" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {renderLiveLabel()}
        </Typography>
      </Stack>

      <Stack direction="row" spacing={0.5} alignItems="center">
        <LegendDot color="text.disabled" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {t('poolDetail.stat.free', { value: formatBytes(freeBytes) })}
        </Typography>
      </Stack>

      {deadBytes > 0 && (
        <Stack direction="row" spacing={0.5} alignItems="center">
          <LegendDot color="warning.main" />
          <Typography
            variant="caption"
            sx={(theme) => ({
              color:
                theme.palette.mode === 'light'
                  ? theme.palette.warning.dark
                  : theme.palette.warning.main,
              fontWeight: 600,
              fontVariantNumeric: 'tabular-nums',
            })}
          >
            {t('poolDetail.stat.dead', { value: formatBytes(deadBytes) })}
          </Typography>
        </Stack>
      )}
    </Stack>
  );

  if (inline) {
    return (
      <Stack
        direction="row"
        spacing={1.5}
        alignItems="center"
        flexWrap="wrap"
        useFlexGap
        sx={{ width: { xs: '100%', sm: 'auto' }, minWidth: 0 }}
      >
        {track}
        {legend}
      </Stack>
    );
  }

  return (
    <Box sx={{ minWidth: compact ? 160 : 200, width: '100%' }}>
      {track}
      {legend}
    </Box>
  );
}
