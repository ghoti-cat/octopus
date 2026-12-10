import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { TapeSegment } from '../api/types';
import { useI18n } from '../i18n/context';
import { accessibleToneColor } from '../theme/palette';
import { formatBytes, isEffectivelyCompressed } from '../utils/format';
import { SegmentedBar, type BarSegment } from './SegmentedBar';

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
  const effectiveCompressed =
    logicalLiveBytes !== undefined && isEffectivelyCompressed(logicalLiveBytes, liveBytes);

  const barSegments: BarSegment[] = buildDisplaySegments(liveBytes, deadBytes, segments).map(
    (seg, idx) => ({
      key: `${seg.kind}-${idx}`,
      kind: seg.kind,
      value: seg.bytes,
      color: seg.kind === 'live' ? 'primary.main' : 'warning.main',
      tooltip:
        seg.kind === 'live'
          ? t('poolDetail.stat.live', { value: formatBytes(seg.bytes) })
          : t('poolDetail.stat.dead', { value: formatBytes(seg.bytes) }),
    }),
  );

  const renderLiveLabel = () => {
    if (!effectiveCompressed || logicalLiveBytes === undefined) {
      return t('poolDetail.stat.live', { value: formatBytes(liveBytes) });
    }
    return t('poolDetail.stat.liveCompressed', {
      used: formatBytes(liveBytes),
      original: formatBytes(logicalLiveBytes),
      ratio: (logicalLiveBytes / liveBytes).toFixed(2),
    });
  };

  const track = (
    <SegmentedBar
      testId="capacity-bar-track"
      segments={barSegments}
      total={totalBytes}
      height={compact ? 8 : 10}
      bordered
      minSegmentWidth={2}
      sx={{
        width: inline ? { xs: '100%', sm: 160 } : '100%',
        flexShrink: 0,
      }}
    />
  );

  const legend = (
    <Stack
      direction="row"
      spacing={1.25}
      sx={{ flexWrap: 'wrap', alignItems: 'center' }}
      useFlexGap
    >
      <Stack direction="row" spacing={0.5} alignItems="center">
        <LegendDot color="primary.main" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}
        >
          {renderLiveLabel()}
        </Typography>
      </Stack>

      <Stack direction="row" spacing={0.5} alignItems="center">
        <LegendDot color="text.disabled" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums', lineHeight: 1.2 }}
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
              color: accessibleToneColor(theme, 'warning'),
              fontWeight: 600,
              fontVariantNumeric: 'tabular-nums',
              lineHeight: 1.2,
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
    <Box
      sx={{
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'center',
        gap: 0.625,
        pt: compact ? '2px' : 0,
        minWidth: compact ? 160 : 200,
        width: '100%',
      }}
    >
      {track}
      {legend}
    </Box>
  );
}
