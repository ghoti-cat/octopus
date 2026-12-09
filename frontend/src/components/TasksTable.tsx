import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CancelOutlinedIcon from '@mui/icons-material/CancelOutlined';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import type { Task } from '../api/types';
import { useI18n } from '../i18n/context';
import { formatBytes, formatDateTime, formatPercent, formatSpeed } from '../utils/format';
import { EmptyState } from './FeedbackAlert';
import { MonoBadge } from './MonoBadge';
import { TaskStageChip, TaskStatusChip, TaskTypeChip } from './StatusChip';

interface TasksTableProps {
  tasks: Task[];
  emptyMessage: string;
  compact?: boolean;
  onDownload: (taskId: string) => void;
  onCancel?: (taskId: string) => void;
}

export function TasksTable({
  tasks,
  emptyMessage,
  compact = false,
  onDownload,
  onCancel,
}: TasksTableProps) {
  const { locale, t } = useI18n();

  if (tasks.length === 0) {
    return <EmptyState message={emptyMessage} />;
  }

  return (
    <TableContainer sx={{ overflowX: 'auto' }}>
      <Table size="small">
        <TableHead>
          <TableRow>
            <TableCell>{t('tasks.col.type')}</TableCell>
            <TableCell>{t('tasks.col.target')}</TableCell>
            <TableCell>{t('common.status')}</TableCell>
            <TableCell>{t('tasks.col.stage')}</TableCell>
            <TableCell>{t('tasks.col.progress')}</TableCell>
            <TableCell>{t('tasks.col.speed')}</TableCell>
            {!compact && <TableCell>{t('tasks.col.device')}</TableCell>}
            {!compact && <TableCell>{t('common.createdAt')}</TableCell>}
            <TableCell align="right">{t('common.actions')}</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {tasks.map((task) => {
            const pct =
              task.status === 'succeeded'
                ? 100
                : formatPercent(task.progress_bytes, task.total_bytes);
            const active = task.status === 'queued' || task.status === 'running';
            return (
              <TableRow key={task.id} hover>
                <TableCell sx={{ whiteSpace: 'nowrap' }}>
                  <TaskTypeChip type={task.type} />
                </TableCell>
                <TableCell>
                  <Stack spacing={0.5} alignItems="flex-start">
                    {!task.object_key && task.target_volume_tag ? (
                      <MonoBadge prefix="SN:" value={task.target_volume_tag} />
                    ) : (
                      <Typography
                        variant="body2"
                        sx={{ overflowWrap: 'anywhere', wordBreak: 'break-word' }}
                      >
                        {task.object_key || task.pool_name || task.drive_id || task.id}
                      </Typography>
                    )}
                    {!compact && task.pool_name && task.object_key && (
                      <Typography variant="caption" color="text.secondary">
                        {task.pool_name}
                      </Typography>
                    )}
                  </Stack>
                </TableCell>
                <TableCell sx={{ whiteSpace: 'nowrap' }}>
                  <Stack spacing={0.5} alignItems="flex-start">
                    <TaskStatusChip status={task.status} />
                    {!compact && task.error_message && (
                      <Tooltip title={task.error_message}>
                        <Typography variant="caption" color="error" noWrap sx={{ maxWidth: 180 }}>
                          {task.error_message}
                        </Typography>
                      </Tooltip>
                    )}
                  </Stack>
                </TableCell>
                <TableCell sx={{ whiteSpace: 'nowrap' }}>
                  <TaskStageChip stage={task.stage} />
                </TableCell>
                <TableCell sx={{ minWidth: 145 }}>
                  {active && task.total_bytes === 0 ? (
                    <LinearProgress
                      variant="indeterminate"
                      sx={{ height: 6, borderRadius: 99, mb: compact ? 0 : 0.5 }}
                    />
                  ) : (
                    <LinearProgress
                      variant="determinate"
                      value={pct}
                      sx={{ height: 6, borderRadius: 99, mb: compact ? 0 : 0.5 }}
                    />
                  )}
                  {!compact && task.total_bytes > 0 && (
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ whiteSpace: 'nowrap' }}
                    >
                      {formatBytes(task.progress_bytes)} / {formatBytes(task.total_bytes)} · {pct}%
                    </Typography>
                  )}
                </TableCell>
                <TableCell sx={{ whiteSpace: 'nowrap' }}>
                  {task.total_bytes > 0 ? formatSpeed(task.speed_bps) : '—'}
                </TableCell>
                {!compact && (
                  <TableCell sx={{ whiteSpace: 'nowrap' }}>
                    <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                      {task.drive_id && <MonoBadge value={task.drive_id} tone="primary" />}
                      {task.volume_tag && <MonoBadge prefix="SN:" value={task.volume_tag} />}
                      {!task.drive_id && !task.volume_tag && '—'}
                    </Stack>
                  </TableCell>
                )}
                {!compact && (
                  <TableCell sx={{ whiteSpace: 'nowrap' }}>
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
                      >
                        {t('tasks.cancel')}
                      </Button>
                    )}
                  </Stack>
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </TableContainer>
  );
}
