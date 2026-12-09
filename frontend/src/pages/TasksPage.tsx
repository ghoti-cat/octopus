import { useCallback, useState } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api, triggerTaskDownload } from '../api/client';
import type { TaskStatus, TaskType } from '../api/types';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';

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

export function TasksPage() {
  const { t } = useI18n();
  const [typeFilter, setTypeFilter] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [actionError, setActionError] = useState<string | null>(null);

  const fetchTasks = useCallback(
    (signal: AbortSignal) =>
      api.listTasks(
        {
          type: typeFilter || undefined,
          status: statusFilter || undefined,
        },
        signal,
      ),
    [typeFilter, statusFilter],
  );
  const {
    data: tasks,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchTasks, 3000);
  const error = actionError ?? pollError;

  const activeTasks = (tasks ?? []).filter(
    (tk) => tk.status === 'queued' || tk.status === 'running',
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

      <Stack direction="row" spacing={2} sx={{ mb: 2, flexWrap: 'wrap' }} useFlexGap>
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
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <MenuItem value="">{t('common.all')}</MenuItem>
            {ACTIVE_STATUSES.map((st) => (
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
            <Stack alignItems="center" sx={{ py: 5 }}>
              <CircularProgress size={24} />
            </Stack>
          ) : (
            <TasksTable
              tasks={activeTasks}
              emptyMessage={t('tasks.empty')}
              onDownload={(taskId) => void handleDownload(taskId)}
              onCancel={(taskId) => void handleCancel(taskId)}
            />
          )}
        </Card>

        {!statusFilter && readyDownloads.length > 0 && (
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
