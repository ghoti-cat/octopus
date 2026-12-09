import Chip, { type ChipProps } from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import HourglassTopOutlinedIcon from '@mui/icons-material/HourglassTopOutlined';
import WarningAmberIcon from '@mui/icons-material/WarningAmber';
import type { FileRecord, FileStatus, TapeStatus, TaskStatus, TaskType } from '../api/types';
import { useI18n } from '../i18n/context';
import { formatStageLabel } from '../utils/labels';

const TAPE_COLORS: Record<TapeStatus, ChipProps['color']> = {
  blank: 'default',
  writable: 'success',
  full: 'info',
  damaged: 'error',
  offline: 'warning',
};

const TASK_STATUS_COLORS: Record<TaskStatus, ChipProps['color']> = {
  queued: 'default',
  running: 'info',
  succeeded: 'success',
  failed: 'error',
  cancelled: 'warning',
};

const FILE_STATUS_COLORS: Record<FileStatus, ChipProps['color']> = {
  staging: 'info',
  archiving: 'info',
  stored: 'success',
  deleted: 'default',
  evicted: 'warning',
  failed: 'error',
};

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
  return (
    <Chip
      size="small"
      color={TASK_STATUS_COLORS[status] ?? 'default'}
      label={t(`status.task.${status}`)}
    />
  );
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

export function FileStatusChip({ status }: { status: FileStatus }) {
  const { t } = useI18n();
  return (
    <Chip
      size="small"
      color={FILE_STATUS_COLORS[status] ?? 'default'}
      variant="outlined"
      label={t(`status.file.${status}`)}
    />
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
  if (file.available) {
    return <Chip size="small" color="success" variant="outlined" label={t('files.available')} />;
  }
  if (file.status === 'staging' || file.status === 'archiving') {
    return (
      <Tooltip title={t('files.pendingArchiveTooltip')}>
        <Chip
          size="small"
          color="info"
          variant="outlined"
          icon={<HourglassTopOutlinedIcon />}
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
          icon={<WarningAmberIcon />}
          label={t('files.archiveFailed')}
        />
      </Tooltip>
    );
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
          icon={<WarningAmberIcon />}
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
