import type { ReactNode } from 'react';
import { alpha, keyframes, type SxProps, type Theme } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import HourglassTopOutlinedIcon from '@mui/icons-material/HourglassTopOutlined';
import WarningAmberOutlinedIcon from '@mui/icons-material/WarningAmberOutlined';
import type { FileRecord, Pool, TapeStatus, TaskStatus, TaskType } from '../api/types';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY, accessibleToneColor, getOctopusSurfaces } from '../theme/palette';
import { formatStageLabel, statusTone, type StatusTone } from '../utils/labels';

const statusPulse = keyframes`
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.45; transform: scale(0.86); }
`;

interface StatusPillProps {
  label: ReactNode;
  tone?: StatusTone;
  dot?: boolean;
  pulse?: boolean;
  icon?: ReactNode;
  sx?: SxProps<Theme>;
}

export function StatusPill({
  label,
  tone = 'neutral',
  dot = true,
  pulse = false,
  icon,
  sx,
}: StatusPillProps) {
  const baseSx: SxProps<Theme> = (theme) => {
    const isDark = theme.palette.mode === 'dark';
    const surfaces = getOctopusSurfaces(theme);
    const isNeutral = tone === 'neutral';
    const mainColor = isNeutral ? theme.palette.secondary.main : theme.palette[tone].main;
    const fgColor = isNeutral ? theme.palette.text.secondary : accessibleToneColor(theme, tone);
    const borderAlpha = isDark ? 0.32 : 0.25;
    const bgAlpha = isDark ? 0.13 : 0.08;

    return {
      display: 'inline-flex',
      alignItems: 'center',
      gap: 0.625,
      height: 22,
      px: 0.875,
      borderRadius: '6px',
      border: '1px solid',
      borderColor: isNeutral ? surfaces.borderStrong : alpha(mainColor, borderAlpha),
      bgcolor: isNeutral ? surfaces.recessed : alpha(mainColor, bgAlpha),
      color: fgColor,
      fontSize: '0.72rem',
      fontWeight: 600,
      letterSpacing: '0.01em',
      lineHeight: 1,
      whiteSpace: 'nowrap',
      userSelect: 'none',
    };
  };

  const mergedSx: SxProps<Theme> = sx
    ? ([baseSx, ...(Array.isArray(sx) ? sx : [sx])] as SxProps<Theme>)
    : baseSx;

  return (
    <Box component="span" sx={mergedSx}>
      {icon ? (
        <Box component="span" sx={{ display: 'inline-flex', alignItems: 'center', flexShrink: 0 }}>
          {icon}
        </Box>
      ) : (
        dot && (
          <Box
            component="span"
            aria-hidden="true"
            sx={(theme) => ({
              width: 6,
              height: 6,
              borderRadius: '50%',
              flexShrink: 0,
              bgcolor: tone === 'neutral' ? theme.palette.text.disabled : theme.palette[tone].main,
              ...(pulse && {
                animation: `${statusPulse} 1.6s ease-in-out infinite`,
              }),
            })}
          />
        )
      )}
      <span>{label}</span>
    </Box>
  );
}

const TAPE_TONES: Record<TapeStatus, StatusTone> = {
  blank: 'neutral',
  writable: 'success',
  full: 'info',
  damaged: 'error',
  offline: 'warning',
};

export function PoolPolicyChips({ pool }: { pool: Pool }) {
  const { t } = useI18n();
  return (
    <>
      {pool.compression && (
        <StatusPill tone="primary" dot={false} label={t('pools.policy.compression')} />
      )}
      {pool.auto_evict_oldest && (
        <StatusPill tone="warning" dot={false} label={t('pools.policy.autoEvict')} />
      )}
    </>
  );
}

export function DriveStatusChip({ busy, sx }: { busy: boolean; sx?: SxProps<Theme> }) {
  const { t } = useI18n();
  return (
    <StatusPill
      tone={busy ? 'info' : 'neutral'}
      pulse={busy}
      label={busy ? t('overview.driveBusy') : t('overview.driveIdle')}
      sx={sx}
    />
  );
}

export function TapeStatusChip({ status }: { status: TapeStatus }) {
  const { t } = useI18n();
  return <StatusPill tone={TAPE_TONES[status] ?? 'neutral'} label={t(`status.tape.${status}`)} />;
}

export function TaskStatusChip({ status }: { status: TaskStatus }) {
  const { t } = useI18n();
  return (
    <StatusPill
      tone={statusTone(status)}
      pulse={status === 'running'}
      label={t(`status.task.${status}`)}
    />
  );
}

export function TaskTypeChip({ type }: { type: TaskType }) {
  const { t } = useI18n();
  return (
    <Box
      component="span"
      sx={(theme) => ({
        display: 'inline-flex',
        alignItems: 'center',
        height: 21,
        px: 0.75,
        borderRadius: '5px',
        border: '1px solid',
        borderColor: getOctopusSurfaces(theme).border,
        color: 'text.primary',
        fontSize: '0.72rem',
        fontWeight: 600,
        whiteSpace: 'nowrap',
      })}
    >
      {t(`taskType.${type}`)}
    </Box>
  );
}

export function TaskStageChip({ stage }: { stage: string }) {
  const { t } = useI18n();
  if (!stage) {
    return <>—</>;
  }
  return (
    <Typography
      component="span"
      variant="caption"
      sx={{ color: 'text.secondary', fontWeight: 500, whiteSpace: 'nowrap' }}
    >
      {formatStageLabel(t, stage)}
    </Typography>
  );
}

export function AvailabilityBadge({
  file,
  showMissingVolumes = true,
}: {
  file: FileRecord;
  showMissingVolumes?: boolean;
}) {
  const { t } = useI18n();
  if (file.status === 'deleted') {
    return <StatusPill tone="neutral" label={t('files.deleted')} />;
  }
  if (file.status === 'evicted') {
    return (
      <Tooltip title={t('files.evictedTooltip')}>
        <span>
          <StatusPill tone="warning" label={t('files.evicted')} />
        </span>
      </Tooltip>
    );
  }
  if (file.status === 'staging' || file.status === 'archiving') {
    return (
      <Tooltip title={t('files.pendingArchiveTooltip')}>
        <span>
          <StatusPill
            tone="info"
            pulse
            icon={<HourglassTopOutlinedIcon sx={{ fontSize: 13 }} />}
            label={t('files.pendingArchive')}
          />
        </span>
      </Tooltip>
    );
  }
  if (file.status === 'failed') {
    return (
      <Tooltip title={t('files.archiveFailedTooltip')}>
        <span>
          <StatusPill
            tone="error"
            icon={<WarningAmberOutlinedIcon sx={{ fontSize: 13 }} />}
            label={t('files.archiveFailed')}
          />
        </span>
      </Tooltip>
    );
  }
  if (file.available) {
    return <StatusPill tone="success" label={t('files.available')} />;
  }
  const missingList = file.missing_volumes.join(', ');
  const tooltip =
    file.unavailable_reason === 'missing_fragments'
      ? t('files.incompleteTooltip')
      : t('files.unavailableTooltip', { volumes: missingList || '—' });
  return (
    <Tooltip title={tooltip}>
      <Stack direction="row" spacing={0.625} alignItems="center" flexWrap="wrap">
        <StatusPill
          tone="error"
          icon={<WarningAmberOutlinedIcon sx={{ fontSize: 13 }} />}
          label={t('files.unavailable')}
        />
        {showMissingVolumes && missingList && (
          <Typography
            variant="caption"
            color="error.main"
            sx={{ fontFamily: MONO_FONT_FAMILY, fontWeight: 600 }}
          >
            {missingList}
          </Typography>
        )}
      </Stack>
    </Tooltip>
  );
}
