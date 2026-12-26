import type { SxProps, Theme } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Tooltip from '@mui/material/Tooltip';
import { getOctopusSurfaces } from '../theme/palette';

export interface BarSegment {
  key: string;
  kind: string;
  value: number;
  color: string;
  tooltip: string;
  hatched?: boolean;
}

interface SegmentedBarProps {
  segments: BarSegment[];
  total: number;
  height?: number;
  bordered?: boolean;
  minSegmentWidth?: number;
  testId?: string;
  sx?: SxProps<Theme>;
}

const HATCH_OVERLAY_DARK =
  'repeating-linear-gradient(-45deg, rgba(10, 13, 18, 0.36) 0px, rgba(10, 13, 18, 0.36) 2px, transparent 2px, transparent 5px)';
const HATCH_OVERLAY_LIGHT =
  'repeating-linear-gradient(-45deg, rgba(255, 255, 255, 0.42) 0px, rgba(255, 255, 255, 0.42) 2px, transparent 2px, transparent 5px)';

export function SegmentedBar({
  segments,
  total,
  height = 5,
  bordered = true,
  minSegmentWidth = 0,
  testId,
  sx,
}: SegmentedBarProps) {
  let remainingPct = 100;
  const computed =
    total > 0
      ? segments
          .filter((seg) => seg.value > 0)
          .map((seg) => {
            const rawPct = (seg.value / total) * 100;
            const widthPct = Math.min(remainingPct, Math.max(0, rawPct));
            remainingPct = Math.max(0, remainingPct - widthPct);
            return { ...seg, widthPct };
          })
      : [];

  const baseSx: SxProps<Theme> = (theme) => {
    const isDark = theme.palette.mode === 'dark';
    const surfaces = getOctopusSurfaces(theme);
    return {
      display: 'flex',
      height,
      borderRadius: '3px',
      overflow: 'hidden',
      bgcolor: isDark ? 'rgba(148, 163, 184, 0.14)' : 'rgba(15, 23, 42, 0.065)',
      ...(bordered && {
        border: '1px solid',
        borderColor: isDark ? surfaces.borderStrong : 'rgba(15, 23, 42, 0.13)',
      }),
    };
  };

  let containerSx: SxProps<Theme> = baseSx;
  if (sx) {
    const extra = Array.isArray(sx) ? sx : [sx];
    containerSx = [baseSx, ...extra] as SxProps<Theme>;
  }

  return (
    <Box data-testid={testId} sx={containerSx}>
      {computed.map((seg, idx) => (
        <Tooltip key={seg.key} title={seg.tooltip}>
          <Box
            data-segment-kind={seg.kind}
            sx={(theme) => {
              const hatchOverlay =
                theme.palette.mode === 'dark' ? HATCH_OVERLAY_DARK : HATCH_OVERLAY_LIGHT;
              return {
                width: `${seg.widthPct}%`,
                minWidth: seg.value > 0 ? minSegmentWidth : 0,
                bgcolor: seg.color,
                backgroundImage: seg.hatched ? hatchOverlay : 'none',
                ...(idx < computed.length - 1 && {
                  borderRight: '1px solid',
                  borderRightColor: getOctopusSurfaces(theme).paper,
                }),
                transition: 'width 200ms ease',
              };
            }}
          />
        </Tooltip>
      ))}
    </Box>
  );
}
