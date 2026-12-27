import { useCallback, useState, type ReactNode } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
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
import { PoolPolicyChips } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import { MONO_FONT_FAMILY, accessibleToneColor, getOctopusSurfaces } from '../../theme/palette';
import { formatBytes, formatPercent, isEffectivelyCompressed } from '../../utils/format';
import { useAsyncQuery } from '../../utils/usePollingQuery';
import { PoolFormDialog } from '../PoolFormDialog';
import { PoolFileBrowser } from './PoolFileBrowser';
import { PoolTapeSet } from './PoolTapeSet';
import { ReorganizeDialog } from './ReorganizeDialog';

interface NoticeState {
  message: ReactNode;
  showTaskLink: boolean;
}

function TelemetryCell({
  label,
  value,
  sublabel,
  accentTone,
  action,
  index,
}: {
  label: string;
  value: string;
  sublabel?: string;
  accentTone?: 'warning' | 'info';
  action?: ReactNode;
  index: number;
}) {
  return (
    <Box
      sx={(theme) => {
        const border = `1px solid ${theme.palette.divider}`;
        return {
          p: 1.75,
          minWidth: 0,
          borderBottom: {
            xs: index < 3 ? border : 'none',
            sm: index < 2 ? border : 'none',
            lg: 'none',
          },
          borderRight: {
            xs: 'none',
            sm: index % 2 === 0 ? border : 'none',
            lg: index < 3 ? border : 'none',
          },
          display: 'flex',
          flexDirection: 'column',
          gap: 0.5,
        };
      }}
    >
      <Typography
        variant="caption"
        color="text.secondary"
        sx={{
          fontSize: '0.6875rem',
          fontWeight: 600,
          letterSpacing: '0.05em',
          textTransform: 'uppercase',
        }}
      >
        {label}
      </Typography>
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        flexWrap="wrap"
        useFlexGap
      >
        <Typography
          variant="h6"
          sx={(theme) => ({
            fontVariantNumeric: 'tabular-nums',
            color: accentTone ? accessibleToneColor(theme, accentTone) : 'text.primary',
          })}
        >
          {value}
        </Typography>
        {action}
      </Stack>
      {sublabel && (
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {sublabel}
        </Typography>
      )}
    </Box>
  );
}

function PoolTelemetryStrip({
  pool,
  isFullAccess,
  onOpenReorg,
}: {
  pool: Pool;
  isFullAccess: boolean;
  onOpenReorg: () => void;
}) {
  const { t } = useI18n();
  const pct = formatPercent(pool.used_bytes, pool.total_capacity_bytes);
  const compressed =
    pool.logical_live_bytes !== undefined &&
    isEffectivelyCompressed(pool.logical_live_bytes, pool.live_bytes);

  return (
    <Card sx={{ mb: 3, overflow: 'hidden' }}>
      <Box
        sx={{
          display: 'grid',
          gridTemplateColumns: {
            xs: '1fr',
            sm: 'repeat(2, minmax(0, 1fr))',
            lg: 'repeat(4, minmax(0, 1fr))',
          },
        }}
      >
        <TelemetryCell
          index={0}
          label={t('poolDetail.metric.capacity')}
          value={formatBytes(pool.total_capacity_bytes)}
          sublabel={t('poolDetail.metric.utilized', { pct })}
        />
        <TelemetryCell
          index={1}
          label={t('poolDetail.metric.liveData')}
          value={formatBytes(pool.live_bytes)}
          sublabel={
            compressed && pool.logical_live_bytes !== undefined
              ? t('poolDetail.metric.logicalRatio', {
                  original: formatBytes(pool.logical_live_bytes),
                  ratio: (pool.logical_live_bytes / pool.live_bytes).toFixed(2),
                })
              : undefined
          }
          accentTone="info"
        />
        <TelemetryCell
          index={2}
          label={t('poolDetail.metric.reclaimable')}
          value={formatBytes(pool.dead_bytes)}
          accentTone={pool.dead_bytes > 0 ? 'warning' : undefined}
          action={
            isFullAccess && pool.dead_bytes > 0 ? (
              <Button
                size="small"
                variant="outlined"
                color="warning"
                startIcon={<AutoFixHighOutlinedIcon sx={{ fontSize: 15 }} />}
                onClick={onOpenReorg}
                sx={{ height: 26, px: 1, fontSize: '0.73rem' }}
              >
                {t('poolDetail.reorgShortcut')}
              </Button>
            ) : undefined
          }
        />
        <TelemetryCell
          index={3}
          label={t('poolDetail.metric.inventory')}
          value={t('pools.countsSummary', {
            tapes: pool.tape_count,
            files: pool.file_count,
          })}
        />
      </Box>

      <Box
        sx={(theme) => ({
          px: 2,
          py: 1.375,
          borderTop: 1,
          borderColor: 'divider',
          bgcolor: getOctopusSurfaces(theme).elevated,
        })}
      >
        <CapacityBar
          liveBytes={pool.live_bytes}
          usedBytes={pool.used_bytes}
          logicalLiveBytes={pool.logical_live_bytes}
          deadBytes={pool.dead_bytes}
          totalBytes={pool.total_capacity_bytes}
          showSummaryHeader={false}
        />
      </Box>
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
        titleEnd={pool ? <PoolPolicyChips pool={pool} /> : undefined}
        subtitle={pool?.description.trim() || undefined}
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
            <PoolTelemetryStrip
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
                  <Box
                    component="span"
                    sx={(theme) => ({
                      display: 'inline-flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      minWidth: 20,
                      height: 19,
                      px: 0.65,
                      borderRadius: '4px',
                      border: '1px solid',
                      borderColor: getOctopusSurfaces(theme).borderStrong,
                      bgcolor: getOctopusSurfaces(theme).recessed,
                      fontFamily: MONO_FONT_FAMILY,
                      fontVariantNumeric: 'tabular-nums',
                      fontSize: '0.6875rem',
                      fontWeight: 600,
                    })}
                  >
                    {detail?.tapes.length ?? 0}
                  </Box>
                }
                iconPosition="end"
                sx={{ minHeight: 42, '& .MuiTab-iconWrapper': { ml: 0.75, mr: 0 } }}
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
              onOpenReorganize={() => setReorgOpen(true)}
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
