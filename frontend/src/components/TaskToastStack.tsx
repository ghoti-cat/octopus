import { useEffect, useState, type FocusEvent } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import LinearProgress from '@mui/material/LinearProgress';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CancelOutlinedIcon from '@mui/icons-material/CancelOutlined';
import CheckCircleOutlineIcon from '@mui/icons-material/CheckCircleOutline';
import CloseIcon from '@mui/icons-material/Close';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import ErrorOutlineIcon from '@mui/icons-material/ErrorOutline';
import ExpandLessIcon from '@mui/icons-material/ExpandLess';
import ExpandMoreIcon from '@mui/icons-material/ExpandMore';
import ScheduleOutlinedIcon from '@mui/icons-material/ScheduleOutlined';
import SyncIcon from '@mui/icons-material/Sync';
import { api, triggerTaskDownload } from '../api/client';
import type { TaskStatus } from '../api/types';
import { useAuth } from '../auth/context';
import { useI18n } from '../i18n/context';
import { useTaskTracker, type TrackedTaskItem } from '../tasks/context';
import { errorMessage, formatBytes, formatPercent, formatSpeed } from '../utils/format';
import { formatStageLabel } from '../utils/labels';
import { TaskTypeChip } from './StatusChip';

const DARK_TOAST_SURFACE = '#211b33';

function TaskStatusIcon({ status }: { status: TaskStatus }) {
  const { t } = useI18n();
  const label = t(`status.task.${status}`);

  const icon = (() => {
    switch (status) {
      case 'running':
        return <SyncIcon sx={{ fontSize: 18, color: 'info.main', display: 'block' }} />;
      case 'succeeded':
        return (
          <CheckCircleOutlineIcon sx={{ fontSize: 18, color: 'success.main', display: 'block' }} />
        );
      case 'failed':
        return <ErrorOutlineIcon sx={{ fontSize: 18, color: 'error.main', display: 'block' }} />;
      case 'cancelled':
        return (
          <CancelOutlinedIcon sx={{ fontSize: 18, color: 'warning.main', display: 'block' }} />
        );
      default:
        return (
          <ScheduleOutlinedIcon sx={{ fontSize: 18, color: 'text.secondary', display: 'block' }} />
        );
    }
  })();

  return (
    <Tooltip title={label}>
      <Box
        component="span"
        role="img"
        aria-label={label}
        sx={{ display: 'inline-flex', alignItems: 'center', flexShrink: 0 }}
      >
        {icon}
      </Box>
    </Tooltip>
  );
}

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
  isFullAccess,
  onDismiss,
  onCancel,
  onDownload,
}: {
  item: TrackedTaskItem;
  isFullAccess: boolean;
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

  const isFinishedNonDownload = !active && !task.download_ready;
  let linkTo = '/tasks';
  let linkLabel = t('tracker.viewQueue');
  if (isFinishedNonDownload) {
    linkTo = isFullAccess ? '/logs' : '/tasks?view=history';
    linkLabel = isFullAccess ? t('tracker.viewLogs') : t('tracker.viewHistory');
  }

  return (
    <Paper
      elevation={0}
      sx={(theme) => ({
        p: 1.5,
        border: 1,
        borderColor: borderColorForStatus(task.status),
        borderLeftWidth: 4,
        borderRadius: 1.5,
        bgcolor:
          theme.palette.mode === 'dark' ? DARK_TOAST_SURFACE : theme.palette.background.paper,
      })}
    >
      <Stack spacing={1}>
        <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
          <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0 }}>
            <TaskStatusIcon status={task.status} />
            <TaskTypeChip type={task.type} />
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
            <Stack
              direction="row"
              justifyContent="space-between"
              alignItems="center"
              flexWrap="wrap"
              useFlexGap
              spacing={0.5}
            >
              <Typography variant="caption" color="text.secondary">
                {formatStageLabel(t, task.stage || task.status)}
              </Typography>
              {hasBytes && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontVariantNumeric: 'tabular-nums' }}
                >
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
          <Button size="small" component={RouterLink} to={linkTo}>
            {linkLabel}
          </Button>
        </Stack>
      </Stack>
    </Paper>
  );
}

export function TaskToastStack() {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const { items, dismissTask, clearCompleted, trackTask, setAutoDismissPaused } = useTaskTracker();
  const [collapsed, setCollapsed] = useState(false);
  const [downloadError, setDownloadError] = useState<string | null>(null);

  useEffect(() => {
    if (items.length === 0) {
      setCollapsed(false);
      setAutoDismissPaused(false);
    }
  }, [items.length, setAutoDismissPaused]);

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

  const handleDownload = async (taskId: string) => {
    setDownloadError(null);
    try {
      await triggerTaskDownload(taskId);
    } catch (err: unknown) {
      setDownloadError(errorMessage(err));
    }
  };

  const handleBlur = (event: FocusEvent<HTMLDivElement>) => {
    const nextFocus = event.relatedTarget as Node | null;
    if (!event.currentTarget.contains(nextFocus)) {
      setAutoDismissPaused(false);
    }
  };

  return (
    <Box
      role="region"
      aria-label={t('tracker.dockAria')}
      onMouseEnter={() => setAutoDismissPaused(true)}
      onMouseLeave={() => setAutoDismissPaused(false)}
      onFocus={() => setAutoDismissPaused(true)}
      onBlur={handleBlur}
      sx={{
        position: 'fixed',
        right: { xs: 12, sm: 20 },
        bottom: { xs: 12, sm: 20 },
        zIndex: 1300,
        width: 340,
        maxWidth: 'calc(100vw - 24px)',
        maxHeight: '70vh',
        display: 'flex',
        flexDirection: 'column',
        gap: 1,
        pointerEvents: 'none',
      }}
    >
      <Paper
        elevation={0}
        sx={(theme) => ({
          px: 1.5,
          py: 0.75,
          border: 1,
          borderColor: 'divider',
          borderRadius: 1.5,
          flexShrink: 0,
          pointerEvents: 'auto',
          bgcolor:
            theme.palette.mode === 'dark' ? DARK_TOAST_SURFACE : theme.palette.background.paper,
        })}
      >
        <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
          <Typography variant="caption" fontWeight={700} color="text.secondary">
            {t('tracker.dockTitle', { count: items.length })}
          </Typography>
          <Stack direction="row" spacing={0.5} alignItems="center">
            {hasFinished && (
              <Button size="small" onClick={clearCompleted} sx={{ py: 0, minWidth: 0 }}>
                {t('tracker.clearCompleted')}
              </Button>
            )}
            <Tooltip title={collapsed ? t('tracker.expand') : t('tracker.collapse')}>
              <IconButton
                size="small"
                aria-label={collapsed ? t('tracker.expand') : t('tracker.collapse')}
                onClick={() => setCollapsed((prev) => !prev)}
                sx={{ p: 0.25 }}
              >
                {collapsed ? (
                  <ExpandLessIcon fontSize="small" />
                ) : (
                  <ExpandMoreIcon fontSize="small" />
                )}
              </IconButton>
            </Tooltip>
          </Stack>
        </Stack>
      </Paper>

      {!collapsed && (
        <Stack spacing={1} sx={{ overflowY: 'auto', minHeight: 0, pointerEvents: 'auto' }}>
          {downloadError && (
            <Alert severity="error" onClose={() => setDownloadError(null)} sx={{ py: 0.5 }}>
              {downloadError}
            </Alert>
          )}
          {items.map((item) => (
            <TaskToastCard
              key={item.id}
              item={item}
              isFullAccess={isFullAccess}
              onDismiss={() => dismissTask(item.id)}
              onCancel={() => void handleCancel(item)}
              onDownload={() => void handleDownload(item.id)}
            />
          ))}
        </Stack>
      )}
    </Box>
  );
}
