import { useCallback, useState, type ReactNode } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api, triggerTaskDownload } from '../api/client';
import type { TapeCounts } from '../api/types';
import { useAuth } from '../auth/context';
import { CapacityBar } from '../components/CapacityBar';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { compareTasksOldestFirst, errorMessage, formatBytes, formatPercent } from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';

function KpiCard({
  label,
  value,
  footer,
  bar,
}: {
  label: string;
  value: string | number;
  footer: string;
  bar?: ReactNode;
}) {
  return (
    <Card sx={{ height: '100%', minWidth: 0 }}>
      <CardContent
        sx={{
          height: '100%',
          display: 'flex',
          flexDirection: 'column',
          justifyContent: 'space-between',
        }}
      >
        <Box>
          <Typography variant="caption" color="text.secondary" sx={{ textTransform: 'uppercase' }}>
            {label}
          </Typography>
          <Typography variant="h4" sx={{ mt: 0.75, mb: 1, fontVariantNumeric: 'tabular-nums' }}>
            {value}
          </Typography>
          {bar}
        </Box>
        <Typography variant="caption" color="text.secondary">
          {footer}
        </Typography>
      </CardContent>
    </Card>
  );
}

function TapeCountsBar({
  counts,
  assigned,
  idle,
}: {
  counts: TapeCounts;
  assigned: number;
  idle: number;
}) {
  const { t } = useI18n();
  const total = counts.total;
  const segments = [
    {
      kind: 'assigned',
      count: assigned,
      color: 'primary.main',
      label: t('overview.kpi.tapesAssigned', { count: assigned }),
    },
    {
      kind: 'idle',
      count: idle,
      color: 'success.main',
      label: t('overview.kpi.tapesIdle', { count: idle }),
    },
    {
      kind: 'unsupported',
      count: counts.unsupported,
      color: 'warning.main',
      label: t('overview.kpi.tapesUnsupported', { count: counts.unsupported }),
    },
  ].filter((seg) => seg.count > 0);

  return (
    <Box
      data-testid="tape-counts-bar"
      sx={{
        display: 'flex',
        height: 6,
        borderRadius: 99,
        overflow: 'hidden',
        bgcolor: 'action.hover',
        mb: 1,
      }}
    >
      {total > 0 &&
        segments.map((seg) => (
          <Tooltip key={seg.kind} title={seg.label}>
            <Box
              data-segment-kind={seg.kind}
              sx={{
                width: `${Math.min(100, (seg.count / total) * 100)}%`,
                bgcolor: seg.color,
                transition: 'width 200ms ease',
              }}
            />
          </Tooltip>
        ))}
    </Box>
  );
}

export function OverviewPage() {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const [actionError, setActionError] = useState<string | null>(null);
  const fetchOverview = useCallback((signal: AbortSignal) => api.getOverview(signal), []);
  const {
    data,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchOverview, 4000);
  const error = actionError ?? pollError;

  const activeTasks =
    data?.recent_tasks.filter((tk) => tk.status === 'queued' || tk.status === 'running') ?? [];
  const overviewTasks = (
    data?.recent_tasks.filter(
      (tk) => tk.status === 'queued' || tk.status === 'running' || tk.download_ready,
    ) ?? []
  ).sort(compareTasksOldestFirst);
  const activeTaskCount = activeTasks.length;
  const stagingUsed = data ? Math.max(0, data.staging.total_bytes - data.staging.free_bytes) : 0;
  const stagingPct = data ? formatPercent(stagingUsed, data.staging.total_bytes) : 0;

  const totalFiles = data ? data.pools.reduce((sum, p) => sum + p.file_count, 0) : 0;
  const totalBytes = data
    ? data.pools.reduce(
        (sum, p) =>
          sum +
          (p.logical_live_bytes !== undefined && p.logical_live_bytes > 0
            ? p.logical_live_bytes
            : p.live_bytes),
        0,
      )
    : 0;

  const tc = data?.tape_counts;
  const idleTapes = tc ? (tc.idle ?? 0) : 0;
  const assignedTapes = tc ? (tc.assigned ?? Math.max(0, tc.usable - idleTapes)) : 0;

  const handleDownload = async (taskId: string) => {
    setActionError(null);
    try {
      await triggerTaskDownload(taskId);
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const showDrives = Boolean(data && (isFullAccess || data.drives.length > 0));

  return (
    <Box>
      <PageHeader
        title={t('overview.title')}
        subtitle={t('overview.subtitle')}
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

      {!data && loading && (
        <Card>
          <LoadingSpinner />
        </Card>
      )}

      {data && tc && (
        <Stack spacing={3}>
          <Box
            sx={{
              display: 'grid',
              gap: 2,
              gridTemplateColumns: {
                xs: '1fr',
                sm: 'repeat(2, minmax(0, 1fr))',
                lg: 'repeat(4, minmax(0, 1fr))',
              },
              gridAutoRows: '1fr',
            }}
          >
            <KpiCard
              label={t('overview.kpi.pools')}
              value={data.pools.length}
              footer={t('overview.kpi.poolsSummary', {
                files: totalFiles,
                size: formatBytes(totalBytes),
              })}
            />
            <KpiCard
              label={t('overview.kpi.tapes')}
              value={tc.total}
              bar={<TapeCountsBar counts={tc} assigned={assignedTapes} idle={idleTapes} />}
              footer={t('overview.kpi.tapesSummary', {
                usable: tc.usable,
                idle: idleTapes,
                unsupported: tc.unsupported,
              })}
            />
            <KpiCard
              label={t('overview.kpi.staging')}
              value={`${stagingPct}%`}
              bar={
                <LinearProgress
                  variant="determinate"
                  value={stagingPct}
                  sx={{ height: 6, borderRadius: 99, mb: 1 }}
                />
              }
              footer={t('overview.kpi.stagingDetail', {
                staged: formatBytes(data.staging.staged_bytes),
                free: formatBytes(data.staging.free_bytes),
                total: formatBytes(data.staging.total_bytes),
              })}
            />
            <KpiCard
              label={t('overview.kpi.activeTasks')}
              value={activeTaskCount}
              footer={t('overview.kpi.activeHint')}
            />
          </Box>

          <Card>
            <CardContent>
              <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
                {t('overview.poolsSummaryTitle')}
              </Typography>
              {data.pools.length === 0 ? (
                <EmptyState message={t('overview.noPools')} />
              ) : (
                <Box
                  sx={{
                    display: 'grid',
                    gap: 2,
                    gridTemplateColumns: { xs: '1fr', md: 'repeat(2, minmax(0, 1fr))' },
                    gridAutoRows: '1fr',
                  }}
                >
                  {data.pools.map((pool) => (
                    <Box
                      key={pool.id}
                      component={RouterLink}
                      to={`/pools/${encodeURIComponent(pool.name)}`}
                      sx={{
                        height: '100%',
                        minWidth: 0,
                        p: 2,
                        border: 1,
                        borderColor: 'divider',
                        borderRadius: 1.5,
                        display: 'flex',
                        flexDirection: 'column',
                        justifyContent: 'space-between',
                        textDecoration: 'none',
                        color: 'inherit',
                        '&:hover': { borderColor: 'primary.main' },
                        '&:focus-visible': {
                          outline: '2px solid',
                          outlineColor: 'primary.main',
                          outlineOffset: 2,
                          borderColor: 'primary.main',
                        },
                      }}
                    >
                      <Stack
                        direction="row"
                        justifyContent="space-between"
                        alignItems="center"
                        spacing={1}
                        sx={{ mb: 1 }}
                      >
                        <Typography
                          variant="subtitle1"
                          sx={{ overflowWrap: 'anywhere', minWidth: 0 }}
                        >
                          {pool.name}
                        </Typography>
                        <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>
                          {t('pools.countsSummary', {
                            tapes: pool.tape_count,
                            files: pool.file_count,
                          })}
                        </Typography>
                      </Stack>
                      <CapacityBar
                        liveBytes={pool.live_bytes}
                        usedBytes={pool.used_bytes}
                        logicalLiveBytes={pool.logical_live_bytes}
                        deadBytes={pool.dead_bytes}
                        totalBytes={pool.total_capacity_bytes}
                      />
                    </Box>
                  ))}
                </Box>
              )}
            </CardContent>
          </Card>

          {showDrives && (
            <Card>
              <CardContent>
                <Stack
                  direction="row"
                  justifyContent="space-between"
                  alignItems="center"
                  sx={{ mb: 1.5 }}
                >
                  <Typography variant="subtitle1">{t('overview.drivesTitle')}</Typography>
                  {isFullAccess && (
                    <Button component={RouterLink} to="/hardware" size="small">
                      {t('overview.viewAllTapes')}
                    </Button>
                  )}
                </Stack>
                <Box
                  sx={{
                    display: 'grid',
                    gap: 1.5,
                    gridTemplateColumns: { xs: '1fr', sm: 'repeat(2, minmax(0, 1fr))' },
                    gridAutoRows: '1fr',
                  }}
                >
                  {data.drives.map((drv) => (
                    <Box
                      key={drv.id}
                      sx={{
                        height: '100%',
                        minWidth: 0,
                        p: 1.5,
                        border: 1,
                        borderColor: 'divider',
                        borderRadius: 1.5,
                        display: 'flex',
                        flexDirection: 'column',
                        justifyContent: 'space-between',
                        gap: 1,
                      }}
                    >
                      <Stack
                        direction="row"
                        justifyContent="space-between"
                        alignItems="center"
                        spacing={1}
                        sx={{ minWidth: 0 }}
                      >
                        <MonoBadge value={drv.id} tone="primary" />
                        <Chip
                          size="small"
                          color={drv.busy ? 'info' : 'default'}
                          label={drv.busy ? t('overview.driveBusy') : t('overview.driveIdle')}
                          sx={{ flexShrink: 0 }}
                        />
                      </Stack>
                      <Tooltip title={drv.device}>
                        <Typography variant="caption" color="text.secondary" display="block" noWrap>
                          {drv.device}
                        </Typography>
                      </Tooltip>
                    </Box>
                  ))}
                </Box>
              </CardContent>
            </Card>
          )}

          <Card>
            <CardContent>
              <Stack
                direction="row"
                justifyContent="space-between"
                alignItems="center"
                sx={{ mb: 1.5 }}
              >
                <Typography variant="subtitle1">{t('overview.recentTasksTitle')}</Typography>
                <Button component={RouterLink} to="/tasks" size="small">
                  {t('overview.viewAllTasks')}
                </Button>
              </Stack>
              <TasksTable
                tasks={overviewTasks.slice(0, 8)}
                emptyMessage={t('overview.noTasks')}
                compact
                onDownload={(taskId) => void handleDownload(taskId)}
              />
            </CardContent>
          </Card>
        </Stack>
      )}
    </Box>
  );
}
