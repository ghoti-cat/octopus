import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import LinearProgress from '@mui/material/LinearProgress';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CancelOutlinedIcon from '@mui/icons-material/CancelOutlined';
import CloseIcon from '@mui/icons-material/Close';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import { api, triggerTaskDownload } from '../api/client';
import type { TaskStatus } from '../api/types';
import { useI18n } from '../i18n/context';
import { useTaskTracker, type TrackedTaskItem } from '../tasks/context';
import { formatBytes, formatPercent, formatSpeed } from '../utils/format';
import { formatStageLabel } from '../utils/labels';
import { TaskStatusChip, TaskTypeChip } from './StatusChip';

function borderColorForStatus(status: TaskStatus): string {
  switch (status) {
    case 'succeeded':
      return 'success.main';
    case 'failed':
      return 'error.main';
    case 'cancelled':
      return 'warning.main';
    case 'running':
      return 'info.main';
    default:
      return 'divider';
  }
}

function TaskToastCard({
  item,
  onDismiss,
  onCancel,
  onDownload,
}: {
  item: TrackedTaskItem;
  onDismiss: () => void;
  onCancel: () => void;
  onDownload: () => void;
}) {
  const { t } = useI18n();
  const { task } = item;
  const active = task.status === 'queued' || task.status === 'running';
  const hasBytes = task.total_bytes > 0;
  const pct =
    task.status === 'succeeded' ? 100 : formatPercent(task.progress_bytes, task.total_bytes);

  return (
    <Paper
      elevation={6}
      sx={{
        p: 1.5,
        border: 1,
        borderColor: borderColorForStatus(task.status),
        borderLeftWidth: 4,
        borderRadius: 1.5,
      }}
    >
      <Stack spacing={1}>
        <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
          <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0 }}>
            <TaskTypeChip type={task.type} />
            <TaskStatusChip status={task.status} />
          </Stack>
          <Tooltip title={t('tracker.dismiss')}>
            <IconButton
              size="small"
              aria-label={t('tracker.dismiss')}
              onClick={onDismiss}
              sx={{ p: 0.25 }}
            >
              <CloseIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>

        <Typography variant="body2" fontWeight={600} noWrap title={item.label}>
          {item.label}
        </Typography>

        {active && (
          <Box>
            <LinearProgress
              variant={hasBytes ? 'determinate' : 'indeterminate'}
              value={hasBytes ? pct : undefined}
              sx={{ height: 5, borderRadius: 99, mb: 0.5 }}
            />
            <Stack direction="row" justifyContent="space-between" alignItems="center">
              <Typography variant="caption" color="text.secondary">
                {formatStageLabel(t, task.stage || task.status)}
              </Typography>
              {hasBytes && (
                <Typography variant="caption" color="text.secondary">
                  {formatBytes(task.progress_bytes)} / {formatBytes(task.total_bytes)} ·{' '}
                  {formatSpeed(task.speed_bps)}
                </Typography>
              )}
            </Stack>
          </Box>
        )}

        {task.error_message && (
          <Typography
            variant="caption"
            color="error.main"
            sx={{ wordBreak: 'break-word', lineHeight: 1.35 }}
          >
            {task.error_message}
          </Typography>
        )}

        <Stack direction="row" justifyContent="flex-end" spacing={0.75}>
          {task.download_ready && (
            <Button
              size="small"
              variant="contained"
              startIcon={<DownloadOutlinedIcon fontSize="small" />}
              onClick={onDownload}
            >
              {t('tasks.download')}
            </Button>
          )}
          {active && (
            <Button
              size="small"
              color="warning"
              variant="outlined"
              startIcon={<CancelOutlinedIcon fontSize="small" />}
              onClick={onCancel}
            >
              {t('tasks.cancel')}
            </Button>
          )}
          <Button size="small" component={RouterLink} to="/tasks">
            {t('tracker.viewQueue')}
          </Button>
        </Stack>
      </Stack>
    </Paper>
  );
}

export function TaskToastStack() {
  const { t } = useI18n();
  const { items, dismissTask, clearCompleted, trackTask } = useTaskTracker();

  if (items.length === 0) {
    return null;
  }

  const hasFinished = items.some(
    (item) => item.task.status !== 'queued' && item.task.status !== 'running',
  );

  const handleCancel = async (item: TrackedTaskItem) => {
    try {
      const updated = await api.cancelTask(item.id);
      trackTask(updated, item.label);
    } catch {
      // Polling will reconcile final status if already finished.
    }
  };

  return (
    <Box
      aria-label="tracked-tasks-dock"
      sx={{
        position: 'fixed',
        right: { xs: 12, sm: 20 },
        bottom: { xs: 12, sm: 20 },
        zIndex: 1300,
        width: 340,
        maxWidth: 'calc(100vw - 24px)',
        maxHeight: '70vh',
        overflowY: 'auto',
        pointerEvents: 'none',
      }}
    >
      <Stack spacing={1.25} sx={{ pointerEvents: 'auto' }}>
        {items.length > 1 && hasFinished && (
          <Stack direction="row" justifyContent="flex-end">
            <Button
              size="small"
              variant="contained"
              color="inherit"
              onClick={clearCompleted}
              sx={{ boxShadow: 2 }}
            >
              {t('tracker.clearCompleted')}
            </Button>
          </Stack>
        )}
        {items.map((item) => (
          <TaskToastCard
            key={item.id}
            item={item}
            onDismiss={() => dismissTask(item.id)}
            onCancel={() => void handleCancel(item)}
            onDownload={() => void triggerTaskDownload(item.id)}
          />
        ))}
      </Stack>
    </Box>
  );
}
