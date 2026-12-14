import Chip, { type ChipProps } from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import HourglassTopOutlinedIcon from '@mui/icons-material/HourglassTopOutlined';
import WarningAmberOutlinedIcon from '@mui/icons-material/WarningAmberOutlined';
import type { FileRecord, Pool, TapeStatus, TaskStatus, TaskType } from '../api/types';
import { useI18n } from '../i18n/context';
import { formatStageLabel, statusChipColor } from '../utils/labels';

const TAPE_COLORS: Record<TapeStatus, ChipProps['color']> = {
  blank: 'default',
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
        <Chip size="small" color="primary" label={t('pools.policy.compression')} />
      )}
      {pool.auto_evict_oldest && (
        <Chip size="small" color="warning" label={t('pools.policy.autoEvict')} />
      )}
    </>
  );
}

export function DriveStatusChip({ busy, sx }: { busy: boolean; sx?: ChipProps['sx'] }) {
  const { t } = useI18n();
  return (
    <Chip
      size="small"
      color={busy ? 'info' : 'default'}
      label={busy ? t('overview.driveBusy') : t('overview.driveIdle')}
      sx={sx}
    />
  );
}

export function TapeStatusChip({ status }: { status: TapeStatus }) {
  const { t } = useI18n();
  return (
    <Chip
      size="small"
      color={TAPE_COLORS[status] ?? 'default'}
      variant={status === 'blank' ? 'outlined' : 'filled'}
      label={t(`status.tape.${status}`)}
    />
  );
}

export function TaskStatusChip({ status }: { status: TaskStatus }) {
  const { t } = useI18n();
  return <Chip size="small" color={statusChipColor(status)} label={t(`status.task.${status}`)} />;
}

export function TaskTypeChip({ type }: { type: TaskType }) {
  const { t } = useI18n();
  return <Chip size="small" variant="outlined" label={t(`taskType.${type}`)} />;
}

export function TaskStageChip({ stage }: { stage: string }) {
  const { t } = useI18n();
  if (!stage) {
    return <>—</>;
  }
  return <Chip size="small" variant="outlined" label={formatStageLabel(t, stage)} />;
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
    return <Chip size="small" color="default" variant="outlined" label={t('files.deleted')} />;
  }
  if (file.status === 'evicted') {
    return (
      <Tooltip title={t('files.evictedTooltip')}>
        <Chip size="small" color="warning" variant="outlined" label={t('files.evicted')} />
      </Tooltip>
    );
  }
  if (file.status === 'staging' || file.status === 'archiving') {
    return (
      <Tooltip title={t('files.pendingArchiveTooltip')}>
        <Chip
          size="small"
          color="info"
          variant="outlined"
          icon={<HourglassTopOutlinedIcon sx={{ fontSize: 15 }} />}
          label={t('files.pendingArchive')}
        />
      </Tooltip>
    );
  }
  if (file.status === 'failed') {
    return (
      <Tooltip title={t('files.archiveFailedTooltip')}>
        <Chip
          size="small"
          color="error"
          variant="outlined"
          icon={<WarningAmberOutlinedIcon sx={{ fontSize: 15 }} />}
          label={t('files.archiveFailed')}
        />
      </Tooltip>
    );
  }
  if (file.available) {
    return <Chip size="small" color="success" variant="outlined" label={t('files.available')} />;
  }
  const missingList = file.missing_volumes.join(', ');
  const tooltip =
    file.unavailable_reason === 'missing_fragments'
      ? t('files.incompleteTooltip')
      : t('files.unavailableTooltip', { volumes: missingList || '—' });
  return (
    <Tooltip title={tooltip}>
      <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap">
        <Chip
          size="small"
          color="error"
          icon={<WarningAmberOutlinedIcon sx={{ fontSize: 15 }} />}
          label={t('files.unavailable')}
        />
        {showMissingVolumes && missingList && (
          <Typography variant="caption" color="error.main">
            {missingList}
          </Typography>
        )}
      </Stack>
    </Tooltip>
  );
}
