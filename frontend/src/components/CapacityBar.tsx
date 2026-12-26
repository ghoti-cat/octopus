import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { TapeSegment } from '../api/types';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY, accessibleToneColor } from '../theme/palette';
import { formatBytes, formatPercent, isEffectivelyCompressed } from '../utils/format';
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
  showSummaryHeader?: boolean;
}

function LegendSwatch({ color, hatched = false }: { color: string; hatched?: boolean }) {
  return (
    <Box
      component="span"
      aria-hidden="true"
      sx={(theme) => {
        const darkHatch =
          'repeating-linear-gradient(-45deg, rgba(10,13,18,0.45) 0px, rgba(10,13,18,0.45) 1.5px, transparent 1.5px, transparent 3.5px)';
        const lightHatch =
          'repeating-linear-gradient(-45deg, rgba(255,255,255,0.5) 0px, rgba(255,255,255,0.5) 1.5px, transparent 1.5px, transparent 3.5px)';
        const hatchOverlay = theme.palette.mode === 'dark' ? darkHatch : lightHatch;
        return {
          display: 'inline-block',
          width: 7,
          height: 7,
          borderRadius: '2px',
          bgcolor: color,
          backgroundImage: hatched ? hatchOverlay : 'none',
          flexShrink: 0,
        };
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
  showSummaryHeader = true,
}: CapacityBarProps) {
  const { t } = useI18n();
  const deadBytes = deadBytesProp ?? Math.max(0, usedBytes - liveBytes);
  const freeBytes = Math.max(0, totalBytes - usedBytes);
  const pct = formatPercent(usedBytes, totalBytes);
  const effectiveCompressed =
    logicalLiveBytes !== undefined && isEffectivelyCompressed(logicalLiveBytes, liveBytes);

  const barSegments: BarSegment[] = buildDisplaySegments(liveBytes, deadBytes, segments).map(
    (seg, idx) => ({
      key: `${seg.kind}-${idx}`,
      kind: seg.kind,
      value: seg.bytes,
      color: seg.kind === 'live' ? 'info.main' : 'warning.main',
      hatched: seg.kind === 'reclaimable',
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
      height={compact ? 5 : 6}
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
      sx={{ flexWrap: 'wrap', alignItems: 'center', columnGap: 1.25, rowGap: 0.375 }}
    >
      <Stack direction="row" spacing={0.5} alignItems="center" sx={{ whiteSpace: 'nowrap' }}>
        <LegendSwatch color="info.main" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums', fontSize: '0.72rem', lineHeight: 1.2 }}
        >
          {renderLiveLabel()}
        </Typography>
      </Stack>

      <Stack direction="row" spacing={0.5} alignItems="center" sx={{ whiteSpace: 'nowrap' }}>
        <LegendSwatch color="text.disabled" />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums', fontSize: '0.72rem', lineHeight: 1.2 }}
        >
          {t('poolDetail.stat.free', { value: formatBytes(freeBytes) })}
        </Typography>
      </Stack>

      {deadBytes > 0 && (
        <Stack direction="row" spacing={0.5} alignItems="center" sx={{ whiteSpace: 'nowrap' }}>
          <LegendSwatch color="warning.main" hatched />
          <Typography
            variant="caption"
            sx={(theme) => ({
              color: accessibleToneColor(theme, 'warning'),
              fontWeight: 600,
              fontVariantNumeric: 'tabular-nums',
              fontSize: '0.72rem',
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
        gap: 0.5,
        minWidth: compact ? 180 : 210,
        width: '100%',
      }}
    >
      {showSummaryHeader && totalBytes > 0 && (
        <Stack
          direction="row"
          justifyContent="space-between"
          alignItems="baseline"
          spacing={1}
          sx={{ lineHeight: 1.15 }}
        >
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{
              fontFamily: MONO_FONT_FAMILY,
              fontVariantNumeric: 'tabular-nums',
              fontSize: '0.7rem',
              whiteSpace: 'nowrap',
            }}
          >
            {formatBytes(usedBytes)} / {formatBytes(totalBytes)}
          </Typography>
          <Typography
            variant="caption"
            color="text.primary"
            sx={{
              fontFamily: MONO_FONT_FAMILY,
              fontVariantNumeric: 'tabular-nums',
              fontWeight: 700,
              fontSize: '0.7rem',
              whiteSpace: 'nowrap',
            }}
          >
            {pct}%
          </Typography>
        </Stack>
      )}
      {track}
      {legend}
    </Box>
  );
}
