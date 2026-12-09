import Chip, { type ChipProps } from '@mui/material/Chip';
import type { FileStatus, TapeStatus, TaskStatus, TaskType } from '../api/types';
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
