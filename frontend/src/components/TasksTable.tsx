import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CancelOutlinedIcon from '@mui/icons-material/CancelOutlined';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import type { Task } from '../api/types';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY } from '../theme/palette';
import {
  formatBytes,
  formatDateTime,
  formatPercent,
  formatSpeed,
  isActiveTaskStatus,
} from '../utils/format';
import { DataTableCard } from './DataTableCard';
import { InlineCode, MonoBadge, VolumeTagBadge } from './MonoBadge';
import { TaskStageChip, TaskStatusChip, TaskTypeChip } from './StatusChip';

interface TasksTableProps {
  tasks: Task[];
  emptyMessage: string;
  loading?: boolean;
  refreshing?: boolean;
  compact?: boolean;
  onDownload: (taskId: string) => void;
  onCancel?: (taskId: string) => void;
}

export function TasksTable({
  tasks,
  emptyMessage,
  loading = false,
  refreshing = false,
  compact = false,
  onDownload,
  onCancel,
}: TasksTableProps) {
  const { locale, t } = useI18n();

  return (
    <DataTableCard
      embedded={compact}
      loading={loading}
      refreshing={refreshing}
      empty={tasks.length === 0}
      emptyMessage={emptyMessage}
      head={
        <>
          <TableCell>{t('tasks.col.type')}</TableCell>
          <TableCell sx={{ minWidth: 180 }}>{t('tasks.col.target')}</TableCell>
          <TableCell sx={{ minWidth: 120 }}>{t('common.status')}</TableCell>
          <TableCell>{t('tasks.col.stage')}</TableCell>
          <TableCell>{t('tasks.col.progress')}</TableCell>
          <TableCell align="right">{t('tasks.col.speed')}</TableCell>
          {!compact && <TableCell>{t('tasks.col.device')}</TableCell>}
          {!compact && <TableCell>{t('common.createdAt')}</TableCell>}
          <TableCell align="right">{t('common.actions')}</TableCell>
        </>
      }
    >
      {tasks.map((task) => {
        const pct =
          task.status === 'succeeded' ? 100 : formatPercent(task.progress_bytes, task.total_bytes);
        const active = isActiveTaskStatus(task.status);
        return (
          <TableRow key={task.id} hover>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <TaskTypeChip type={task.type} />
            </TableCell>
            <TableCell sx={{ minWidth: 180, maxWidth: 260 }}>
              <Stack spacing={0.5} alignItems="flex-start" sx={{ minWidth: 0 }}>
                {!task.object_key && task.target_volume_tag ? (
                  <VolumeTagBadge prefix="SN:" value={task.target_volume_tag} />
                ) : (
                  <InlineCode
                    value={task.object_key || task.pool_name || task.drive_id || task.id}
                  />
                )}
                {!compact && task.pool_name && task.object_key && (
                  <Typography variant="caption" color="text.secondary">
                    {task.pool_name}
                  </Typography>
                )}
              </Stack>
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap', minWidth: 120 }}>
              <Stack spacing={0.5} alignItems="flex-start" sx={{ minWidth: 0, maxWidth: 220 }}>
                <TaskStatusChip status={task.status} />
                {!compact && task.error_message && (
                  <Tooltip title={task.error_message}>
                    <Typography
                      variant="caption"
                      color="error"
                      noWrap
                      sx={{ maxWidth: '100%', display: 'block' }}
                    >
                      {task.error_message}
                    </Typography>
                  </Tooltip>
                )}
              </Stack>
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <TaskStageChip stage={task.stage} />
            </TableCell>
            <TableCell sx={{ minWidth: 112 }}>
              {active && task.total_bytes === 0 ? (
                <LinearProgress
                  variant="indeterminate"
                  color="info"
                  sx={{ height: 5, borderRadius: '3px', mb: compact ? 0 : 0.5 }}
                />
              ) : (
                <LinearProgress
                  variant="determinate"
                  color={task.status === 'failed' ? 'error' : 'info'}
                  value={pct}
                  sx={{ height: 5, borderRadius: '3px', mb: compact ? 0 : 0.5 }}
                />
              )}
              {!compact && task.total_bytes > 0 && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{
                    whiteSpace: 'nowrap',
                    fontFamily: MONO_FONT_FAMILY,
                    fontVariantNumeric: 'tabular-nums',
                    fontSize: '0.7rem',
                  }}
                >
                  {formatBytes(task.progress_bytes)} / {formatBytes(task.total_bytes)} · {pct}%
                </Typography>
              )}
            </TableCell>
            <TableCell
              align="right"
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
                fontSize: '0.75rem',
                color:
                  task.total_bytes > 0 && task.speed_bps > 0 ? 'text.primary' : 'text.secondary',
              }}
            >
              {task.total_bytes > 0 ? formatSpeed(task.speed_bps) : '—'}
            </TableCell>
            {!compact && (
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                  {task.drive_id && <MonoBadge value={task.drive_id} tone="primary" />}
                  {task.volume_tag && <VolumeTagBadge prefix="SN:" value={task.volume_tag} />}
                  {!task.drive_id && !task.volume_tag && (
                    <Typography component="span" variant="caption" color="text.disabled">
                      —
                    </Typography>
                  )}
                </Stack>
              </TableCell>
            )}
            {!compact && (
              <TableCell
                sx={{
                  whiteSpace: 'nowrap',
                  fontFamily: MONO_FONT_FAMILY,
                  fontVariantNumeric: 'tabular-nums',
                  fontSize: '0.75rem',
                  color: 'text.secondary',
                }}
              >
                {formatDateTime(task.created_at, locale)}
              </TableCell>
            )}
            <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
              <Stack direction="row" spacing={0.75} justifyContent="flex-end">
                {task.download_ready && (
                  <Button
                    size="small"
                    variant={compact ? 'outlined' : 'contained'}
                    startIcon={<DownloadOutlinedIcon fontSize="small" />}
                    onClick={() => onDownload(task.id)}
                    sx={{ height: 26, fontSize: '0.73rem' }}
                  >
                    {t('tasks.download')}
                  </Button>
                )}
                {!compact && onCancel && active && (
                  <Button
                    size="small"
                    color="warning"
                    variant="outlined"
                    startIcon={<CancelOutlinedIcon fontSize="small" />}
                    onClick={() => onCancel(task.id)}
                    sx={{ height: 26, fontSize: '0.73rem' }}
                  >
                    {t('tasks.cancel')}
                  </Button>
                )}
              </Stack>
            </TableCell>
          </TableRow>
        );
      })}
    </DataTableCard>
  );
}
