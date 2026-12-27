import { useCallback, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import Box from '@mui/material/Box';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import { api } from '../api/client';
import type { TaskStatus, TaskType } from '../api/types';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { compareTasksOldestFirst, errorMessage, isActiveTaskStatus } from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';
import { useTaskDownload } from '../utils/useTaskDownload';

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
  const { downloadError, clearDownloadError, downloadTask } = useTaskDownload();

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
  const error = actionError ?? downloadError ?? pollError;

  const filteredTasks = (tasks ?? []).filter((tk) =>
    view === 'history' ? !isActiveTaskStatus(tk.status) : isActiveTaskStatus(tk.status),
  );
  const visibleTasks =
    view === 'active' ? filteredTasks.sort(compareTasksOldestFirst) : filteredTasks;

  const handleCancel = async (taskId: string) => {
    try {
      await api.cancelTask(taskId);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  return (
    <Box>
      <PageHeader
        title={t('tasks.title')}
        subtitle={t('tasks.subtitle')}
        actions={<RefreshButton onClick={reload} disabled={loading} />}
      />

      <FeedbackAlert
        error={error}
        onClearError={() => {
          setActionError(null);
          clearDownloadError();
          clearError();
        }}
      />

      <Stack
        direction={{ xs: 'column', sm: 'row' }}
        spacing={{ xs: 1.5, sm: 2 }}
        alignItems={{ xs: 'stretch', sm: 'center' }}
        sx={{ mb: 2, flexWrap: 'wrap' }}
        useFlexGap
      >
        <ToggleButtonGroup
          size="small"
          exclusive
          value={view}
          onChange={handleViewChange}
          aria-label={t('tasks.title')}
          sx={{
            alignSelf: { xs: 'flex-start', sm: 'center' },
            maxWidth: '100%',
            overflowX: 'auto',
            '& .MuiToggleButton-root': { height: 36, py: 0, whiteSpace: 'nowrap' },
          }}
        >
          <ToggleButton value="active">{t('tasks.viewActive')}</ToggleButton>
          <ToggleButton value="history">{t('tasks.viewHistory')}</ToggleButton>
        </ToggleButtonGroup>

        <Stack direction="row" spacing={1.5} sx={{ width: { xs: '100%', sm: 'auto' } }}>
          <FormControl
            size="small"
            sx={{ minWidth: { xs: 0, sm: 170 }, flex: { xs: 1, sm: '0 0 auto' } }}
          >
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

          <FormControl
            size="small"
            sx={{ minWidth: { xs: 0, sm: 170 }, flex: { xs: 1, sm: '0 0 auto' } }}
          >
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
      </Stack>

      <TasksTable
        loading={tasks === null && loading}
        refreshing={tasks !== null && loading}
        tasks={visibleTasks}
        emptyMessage={view === 'history' ? t('tasks.emptyHistory') : t('tasks.empty')}
        onDownload={downloadTask}
        onCancel={view === 'active' ? (taskId) => void handleCancel(taskId) : undefined}
      />
    </Box>
  );
}
