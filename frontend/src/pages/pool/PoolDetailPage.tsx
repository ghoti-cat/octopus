import { useCallback, useState, type ReactNode } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import Typography from '@mui/material/Typography';
import AutoFixHighOutlinedIcon from '@mui/icons-material/AutoFixHighOutlined';
import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import { api } from '../../api/client';
import type { Pool, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { CapacityBar } from '../../components/CapacityBar';
import { FeedbackAlert, LoadingSpinner } from '../../components/FeedbackAlert';
import { PageHeader } from '../../components/PageHeader';
import { RefreshButton } from '../../components/RefreshButton';
import { useI18n } from '../../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import { useAsyncQuery } from '../../utils/usePollingQuery';
import { PoolFormDialog } from '../PoolFormDialog';
import { PoolFileBrowser } from './PoolFileBrowser';
import { PoolTapeSet } from './PoolTapeSet';
import { ReorganizeDialog } from './ReorganizeDialog';

interface NoticeState {
  message: ReactNode;
  showTaskLink: boolean;
}

function PoolSummaryCard({
  pool,
  isFullAccess,
  onOpenReorg,
}: {
  pool: Pool;
  isFullAccess: boolean;
  onOpenReorg: () => void;
}) {
  const { t } = useI18n();
  return (
    <Card sx={{ mb: 3 }}>
      <CardContent sx={{ py: 1.75, '&:last-child': { pb: 1.75 } }}>
        <Stack
          direction={{ xs: 'column', md: 'row' }}
          justifyContent="space-between"
          alignItems={{ xs: 'flex-start', md: 'center' }}
          spacing={2}
        >
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap alignItems="center">
            <Typography variant="body2" color="text.secondary" sx={{ lineHeight: 1.4 }}>
              {t('pools.countsSummary', {
                tapes: pool.tape_count,
                files: pool.file_count,
              })}
            </Typography>
            <Chip
              size="small"
              color={pool.compression ? 'primary' : 'default'}
              variant={pool.compression ? 'filled' : 'outlined'}
              label={t('pools.policy.compressionState', {
                state: pool.compression ? t('common.enabled') : t('common.disabled'),
              })}
            />
            <Chip
              size="small"
              color={pool.auto_evict_oldest ? 'warning' : 'default'}
              variant={pool.auto_evict_oldest ? 'filled' : 'outlined'}
              label={t('pools.policy.autoEvictState', {
                state: pool.auto_evict_oldest ? t('common.enabled') : t('common.disabled'),
              })}
            />
          </Stack>

          <Stack
            direction={{ xs: 'column', sm: 'row' }}
            spacing={1.5}
            alignItems={{ xs: 'flex-start', sm: 'center' }}
            flexWrap="wrap"
            useFlexGap
            sx={{ width: { xs: '100%', md: 'auto' } }}
          >
            <CapacityBar
              liveBytes={pool.live_bytes}
              usedBytes={pool.used_bytes}
              logicalLiveBytes={pool.logical_live_bytes}
              deadBytes={pool.dead_bytes}
              totalBytes={pool.total_capacity_bytes}
              inline
            />
            {isFullAccess && pool.dead_bytes > 0 && (
              <Button
                size="small"
                variant="outlined"
                color="warning"
                startIcon={<AutoFixHighOutlinedIcon />}
                onClick={onOpenReorg}
              >
                {t('poolDetail.reorgShortcut')}
              </Button>
            )}
          </Stack>
        </Stack>
      </CardContent>
    </Card>
  );
}

export function PoolDetailPage() {
  const { poolName = '' } = useParams<{ poolName: string }>();
  const decodedName = decodeURIComponent(poolName);
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const { trackTask } = useTaskTracker();

  const [searchParams, setSearchParams] = useSearchParams();
  const tab: 'files' | 'tapes' = searchParams.get('tab') === 'tapes' ? 'tapes' : 'files';
  const setTab = useCallback(
    (nextTab: 'files' | 'tapes') => {
      const next = new URLSearchParams(searchParams);
      if (nextTab === 'tapes') {
        next.set('tab', 'tapes');
        next.delete('path');
      } else {
        next.delete('tab');
      }
      setSearchParams(next);
    },
    [searchParams, setSearchParams],
  );

  const fetchPool = useCallback(
    (signal: AbortSignal) => api.getPool(decodedName, signal),
    [decodedName],
  );
  const {
    data: detail,
    loading,
    error,
    clearError,
    reload,
  } = useAsyncQuery(fetchPool, { enabled: Boolean(decodedName) });

  const [notice, setNotice] = useState<NoticeState | null>(null);
  const [editOpen, setEditOpen] = useState(false);
  const [reorgOpen, setReorgOpen] = useState(false);

  const handleTaskFinished = useCallback(
    (task: Task) => {
      if (task.pool_name === decodedName || task.type === 'scan_tape') {
        reload();
      }
    },
    [decodedName, reload],
  );
  useOnTaskFinished(handleTaskFinished);

  const handleNotify = useCallback((message: ReactNode, showTaskLink = false) => {
    setNotice({ message, showTaskLink });
  }, []);

  const handleReorgStarted = (task: Task) => {
    trackTask(task, decodedName);
    handleNotify(t('reorg.started', { taskId: task.id }), true);
    reload();
  };

  const pool = detail?.pool;
  const hasNoTapes = Boolean(detail && detail.tapes.length === 0);

  return (
    <Box>
      <PageHeader
        title={pool?.name ?? decodedName}
        subtitle={pool?.description || undefined}
        subtitlePlacement="inline"
        backLink={{ to: '/pools', label: t('common.back') }}
        actions={
          <>
            <RefreshButton onClick={reload} disabled={loading} />
            {isFullAccess && pool && (
              <Button
                variant="outlined"
                startIcon={<EditOutlinedIcon />}
                onClick={() => setEditOpen(true)}
              >
                {t('common.edit')}
              </Button>
            )}
          </>
        }
      />

      <FeedbackAlert
        error={error}
        success={notice?.message}
        successAction={notice?.showTaskLink ? { label: t('tasks.viewQueue'), to: '/tasks' } : null}
        onClearError={clearError}
        onClearSuccess={() => setNotice(null)}
      />

      {hasNoTapes && (
        <Alert
          severity="warning"
          sx={{ mb: 2.5 }}
          action={
            isFullAccess && tab !== 'tapes' ? (
              <Button size="small" color="inherit" onClick={() => setTab('tapes')}>
                {t('poolDetail.addTapesShortcut')}
              </Button>
            ) : undefined
          }
        >
          {t('poolDetail.noTapesWarning')}
        </Alert>
      )}

      {!detail && loading ? (
        <Card>
          <LoadingSpinner />
        </Card>
      ) : (
        <>
          {pool && (
            <PoolSummaryCard
              pool={pool}
              isFullAccess={isFullAccess}
              onOpenReorg={() => setReorgOpen(true)}
            />
          )}

          <Box sx={{ borderBottom: 1, borderColor: 'divider', mb: 2.5 }}>
            <Tabs
              value={tab}
              onChange={(_, next: 'files' | 'tapes') => {
                if (next !== tab) {
                  setTab(next);
                }
              }}
            >
              <Tab value="files" label={t('poolDetail.tab.files')} />
              <Tab
                value="tapes"
                label={t('poolDetail.tab.tapes')}
                icon={
                  <Chip
                    component="span"
                    size="small"
                    variant="outlined"
                    label={detail?.tapes.length ?? 0}
                  />
                }
                iconPosition="end"
                sx={{ minHeight: 48, '& .MuiTab-iconWrapper': { ml: 0.75, mr: 0 } }}
              />
            </Tabs>
          </Box>

          {tab === 'files' ? (
            <PoolFileBrowser poolName={decodedName} onChanged={reload} onNotify={handleNotify} />
          ) : (
            <PoolTapeSet
              poolName={decodedName}
              tapes={detail?.tapes ?? []}
              onChanged={reload}
              onNotify={handleNotify}
            />
          )}
        </>
      )}

      {pool && (
        <PoolFormDialog
          open={editOpen}
          editing={pool}
          onClose={() => setEditOpen(false)}
          onSaved={reload}
        />
      )}

      <ReorganizeDialog
        open={reorgOpen}
        poolName={decodedName}
        onClose={() => setReorgOpen(false)}
        onStarted={handleReorgStarted}
      />
    </Box>
  );
}
