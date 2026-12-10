import type { SxProps, Theme } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Tooltip from '@mui/material/Tooltip';

export interface BarSegment {
  key: string;
  kind: string;
  value: number;
  color: string;
  tooltip: string;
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

export function SegmentedBar({
  segments,
  total,
  height = 8,
  bordered = false,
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

  const baseSx: SxProps<Theme> = {
    display: 'flex',
    height,
    borderRadius: 99,
    overflow: 'hidden',
    bgcolor: 'action.hover',
    ...(bordered && { border: 1, borderColor: 'divider' }),
  };

  let containerSx: SxProps<Theme> = baseSx;
  if (sx) {
    const extra = Array.isArray(sx) ? sx : [sx];
    containerSx = [baseSx, ...extra] as SxProps<Theme>;
  }

  return (
    <Box data-testid={testId} sx={containerSx}>
      {computed.map((seg) => (
        <Tooltip key={seg.key} title={seg.tooltip}>
          <Box
            data-segment-kind={seg.kind}
            sx={{
              width: `${seg.widthPct}%`,
              minWidth: seg.value > 0 ? minSegmentWidth : 0,
              bgcolor: seg.color,
              transition: 'width 200ms ease',
            }}
          />
        </Tooltip>
      ))}
    </Box>
  );
}
