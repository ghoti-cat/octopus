import { useCallback, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import Typography from '@mui/material/Typography';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api, triggerTaskDownload } from '../api/client';
import type { TaskStatus, TaskType } from '../api/types';
import { FeedbackAlert, LoadingSpinner } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';

type TasksView = 'active' | 'history';

const TASK_TYPES: TaskType[] = [
  'archive',
  'restore',
  'scan_tape',
  'reorganize_pool',
  'load_tape',
  'unload_tape',
  'sync_hardware',
];
const ACTIVE_STATUSES: TaskStatus[] = ['queued', 'running'];
const HISTORY_STATUSES: TaskStatus[] = ['succeeded', 'failed', 'cancelled'];

export function TasksPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const view: TasksView = searchParams.get('view') === 'history' ? 'history' : 'active';
  const [typeFilter, setTypeFilter] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [actionError, setActionError] = useState<string | null>(null);

  const availableStatuses = view === 'history' ? HISTORY_STATUSES : ACTIVE_STATUSES;
  const effectiveStatusFilter = availableStatuses.includes(statusFilter as TaskStatus)
    ? statusFilter
    : '';

  const handleViewChange = (_: unknown, next: TasksView | null) => {
    if (!next || next === view) return;
    setStatusFilter('');
    if (next === 'history') {
      setSearchParams({ view: 'history' }, { replace: true });
    } else {
      setSearchParams({}, { replace: true });
    }
  };

  const fetchTasks = useCallback(
    (signal: AbortSignal) =>
      api.listTasks(
        {
          type: typeFilter || undefined,
          status: effectiveStatusFilter || undefined,
        },
        signal,
      ),
    [typeFilter, effectiveStatusFilter],
  );
  const {
    data: tasks,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchTasks, 3000);
  const error = actionError ?? pollError;

  const visibleTasks = (tasks ?? []).filter((tk) =>
    view === 'history'
      ? tk.status === 'succeeded' || tk.status === 'failed' || tk.status === 'cancelled'
      : tk.status === 'queued' || tk.status === 'running',
  );
  const readyDownloads = (tasks ?? []).filter((tk) => tk.download_ready);

  const handleCancel = async (taskId: string) => {
    try {
      await api.cancelTask(taskId);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const handleDownload = async (taskId: string) => {
    try {
      await triggerTaskDownload(taskId);
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  return (
    <Box>
      <PageHeader
        title={t('tasks.title')}
        subtitle={t('tasks.subtitle')}
        actions={
          <Button
            variant="outlined"
            startIcon={<RefreshIcon />}
            onClick={reload}
            disabled={loading}
          >
            {t('common.refresh')}
          </Button>
        }
      />

      <FeedbackAlert
        error={error}
        onClearError={() => {
          setActionError(null);
          clearError();
        }}
      />

      <Stack
        direction="row"
        spacing={2}
        alignItems="center"
        sx={{ mb: 2, flexWrap: 'wrap' }}
        useFlexGap
      >
        <ToggleButtonGroup
          size="small"
          exclusive
          value={view}
          onChange={handleViewChange}
          aria-label={t('tasks.title')}
          sx={{ '& .MuiToggleButton-root': { height: 40, py: 0 } }}
        >
          <ToggleButton value="active">{t('tasks.viewActive')}</ToggleButton>
          <ToggleButton value="history">{t('tasks.viewHistory')}</ToggleButton>
        </ToggleButtonGroup>

        <FormControl size="small" sx={{ minWidth: 170 }}>
          <InputLabel>{t('tasks.filterType')}</InputLabel>
          <Select
            label={t('tasks.filterType')}
            value={typeFilter}
            onChange={(e) => setTypeFilter(e.target.value)}
          >
            <MenuItem value="">{t('common.all')}</MenuItem>
            {TASK_TYPES.map((tp) => (
              <MenuItem key={tp} value={tp}>
                {t(`taskType.${tp}`)}
              </MenuItem>
            ))}
          </Select>
        </FormControl>

        <FormControl size="small" sx={{ minWidth: 170 }}>
          <InputLabel>{t('tasks.filterStatus')}</InputLabel>
          <Select
            label={t('tasks.filterStatus')}
            value={effectiveStatusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <MenuItem value="">{t('common.all')}</MenuItem>
            {availableStatuses.map((st) => (
              <MenuItem key={st} value={st}>
                {t(`status.task.${st}`)}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      </Stack>

      <Stack spacing={3}>
        <Card>
          {tasks === null ? (
            <LoadingSpinner />
          ) : (
            <TasksTable
              tasks={visibleTasks}
              emptyMessage={view === 'history' ? t('tasks.emptyHistory') : t('tasks.empty')}
              onDownload={(taskId) => void handleDownload(taskId)}
              onCancel={view === 'active' ? (taskId) => void handleCancel(taskId) : undefined}
            />
          )}
        </Card>

        {view === 'active' && !effectiveStatusFilter && readyDownloads.length > 0 && (
          <Card>
            <CardContent>
              <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 1.5 }}>
                <Typography variant="subtitle1">{t('tasks.readyDownloadsTitle')}</Typography>
                <Chip size="small" variant="outlined" label={readyDownloads.length} />
              </Stack>
              <TasksTable
                tasks={readyDownloads}
                emptyMessage={t('tasks.empty')}
                onDownload={(taskId) => void handleDownload(taskId)}
              />
            </CardContent>
          </Card>
        )}
      </Stack>
    </Box>
  );
}
