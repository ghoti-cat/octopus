import { useEffect, useState, type FocusEvent } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import { alpha, keyframes } from '@mui/material/styles';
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
import { api } from '../api/client';
import type { TaskStatus } from '../api/types';
import { useAuth } from '../auth/context';
import { useI18n } from '../i18n/context';
import { useTaskTracker, type TrackedTaskItem } from '../tasks/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';
import {
  compareTasksOldestFirst,
  formatBytes,
  formatPercent,
  formatSpeed,
  isActiveTaskStatus,
} from '../utils/format';
import { formatStageLabel, statusPaletteColor } from '../utils/labels';
import { useTaskDownload } from '../utils/useTaskDownload';
import { TaskTypeChip } from './StatusChip';

const syncSpin = keyframes`
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
`;

function TaskStatusIcon({ status }: { status: TaskStatus }) {
  const { t } = useI18n();
  const label = t(`status.task.${status}`);

  const icon = (() => {
    switch (status) {
      case 'running':
        return (
          <SyncIcon
            sx={{
              fontSize: 17,
              color: 'info.main',
              display: 'block',
              animation: `${syncSpin} 1.4s linear infinite`,
            }}
          />
        );
      case 'succeeded':
        return (
          <CheckCircleOutlineIcon sx={{ fontSize: 17, color: 'success.main', display: 'block' }} />
        );
      case 'failed':
        return <ErrorOutlineIcon sx={{ fontSize: 17, color: 'error.main', display: 'block' }} />;
      case 'cancelled':
        return (
          <CancelOutlinedIcon sx={{ fontSize: 17, color: 'warning.main', display: 'block' }} />
        );
      default:
        return (
          <ScheduleOutlinedIcon sx={{ fontSize: 17, color: 'text.secondary', display: 'block' }} />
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
  const active = isActiveTaskStatus(task.status);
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
      sx={(theme) => {
        const surfaces = getOctopusSurfaces(theme);
        const isDark = theme.palette.mode === 'dark';
        return {
          position: 'relative',
          overflow: 'hidden',
          p: 1.5,
          pl: 1.875,
          border: '1px solid',
          borderColor: surfaces.border,
          borderRadius: '8px',
          bgcolor: alpha(surfaces.overlay, isDark ? 0.94 : 0.96),
          backdropFilter: 'blur(12px)',
          boxShadow: surfaces.floatingShadow,
          '&::before': {
            content: '""',
            position: 'absolute',
            left: 0,
            top: 0,
            bottom: 0,
            width: 3,
            bgcolor: statusPaletteColor(task.status),
          },
        };
      }}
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
              <CloseIcon sx={{ fontSize: 16 }} />
            </IconButton>
          </Tooltip>
        </Stack>

        <Typography
          variant="body2"
          fontWeight={600}
          noWrap
          title={item.label}
          sx={{ fontFamily: MONO_FONT_FAMILY, fontSize: '0.78rem' }}
        >
          {item.label}
        </Typography>

        {active && (
          <Box>
            <LinearProgress
              variant={hasBytes ? 'determinate' : 'indeterminate'}
              value={hasBytes ? pct : undefined}
              color="info"
              sx={{ height: 4, borderRadius: '2px', mb: 0.625 }}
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
                  sx={{ fontFamily: MONO_FONT_FAMILY, fontVariantNumeric: 'tabular-nums' }}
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

        <Stack direction="row" justifyContent="flex-end" spacing={0.75} flexWrap="wrap" useFlexGap>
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
  const { downloadError, clearDownloadError, downloadTask } = useTaskDownload();

  useEffect(() => {
    if (items.length === 0) {
      setCollapsed(false);
      setAutoDismissPaused(false);
    }
  }, [items.length, setAutoDismissPaused]);

  if (items.length === 0) {
    return null;
  }

  const activeItems = items
    .filter((item) => isActiveTaskStatus(item.task.status))
    .sort((a, b) => compareTasksOldestFirst(a.task, b.task));
  const finishedItems = items.filter((item) => !isActiveTaskStatus(item.task.status));

  const handleCancel = async (item: TrackedTaskItem) => {
    try {
      const updated = await api.cancelTask(item.id);
      trackTask(updated, item.label);
    } catch {
      // Polling will reconcile final status if already finished.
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
      sx={(theme) => ({
        position: 'fixed',
        right: { xs: 12, sm: 20 },
        bottom: { xs: 'calc(12px + env(safe-area-inset-bottom, 0px))', sm: 20 },
        zIndex: theme.zIndex.modal,
        width: 348,
        maxWidth: 'calc(100vw - 24px)',
        maxHeight: '72dvh',
        display: 'flex',
        flexDirection: 'column',
        gap: 1,
        pointerEvents: 'none',
      })}
    >
      <Paper
        elevation={0}
        sx={(theme) => {
          const surfaces = getOctopusSurfaces(theme);
          const isDark = theme.palette.mode === 'dark';
          return {
            px: 1.5,
            py: 0.75,
            border: '1px solid',
            borderColor: surfaces.border,
            borderRadius: '8px',
            flexShrink: 0,
            pointerEvents: 'auto',
            bgcolor: alpha(surfaces.overlay, isDark ? 0.94 : 0.96),
            backdropFilter: 'blur(12px)',
            boxShadow: surfaces.floatingShadow,
          };
        }}
      >
        <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
          <Typography
            variant="caption"
            fontWeight={700}
            color="text.secondary"
            sx={{ fontVariantNumeric: 'tabular-nums', letterSpacing: '0.02em' }}
          >
            {t('tracker.dockTitle', { count: items.length })}
          </Typography>
          <Stack direction="row" spacing={0.5} alignItems="center">
            {finishedItems.length > 0 && (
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
        <Stack
          spacing={1}
          sx={{
            overflowY: 'auto',
            minHeight: 0,
            pb: 0.5,
            px: 0.25,
            mx: -0.25,
            pointerEvents: 'auto',
          }}
        >
          {downloadError && (
            <Alert severity="error" onClose={clearDownloadError} sx={{ py: 0.5 }}>
              {downloadError}
            </Alert>
          )}
          {[...activeItems, ...finishedItems].map((item) => (
            <TaskToastCard
              key={item.id}
              item={item}
              isFullAccess={isFullAccess}
              onDismiss={() => dismissTask(item.id)}
              onCancel={() => void handleCancel(item)}
              onDownload={() => downloadTask(item.id)}
            />
          ))}
        </Stack>
      )}
    </Box>
  );
}
