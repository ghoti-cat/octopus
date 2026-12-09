import { useCallback } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api, triggerTaskDownload } from '../api/client';
import { CapacityBar } from '../components/CapacityBar';
import { EmptyState, FeedbackAlert } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { formatBytes, formatPercent } from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';

function KpiCard({
  label,
  value,
  footer,
  progress,
}: {
  label: string;
  value: string | number;
  footer: string;
  progress?: number;
}) {
  return (
    <Card sx={{ height: '100%' }}>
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
          {progress !== undefined && (
            <LinearProgress
              variant="determinate"
              value={progress}
              sx={{ height: 6, borderRadius: 99, mb: 1 }}
            />
          )}
        </Box>
        <Typography variant="caption" color="text.secondary">
          {footer}
        </Typography>
      </CardContent>
    </Card>
  );
}

export function OverviewPage() {
  const { t } = useI18n();
  const fetchOverview = useCallback((signal: AbortSignal) => api.getOverview(signal), []);
  const { data, loading, error, clearError, reload } = usePollingQuery(fetchOverview, 4000);

  const activeTasks =
    data?.recent_tasks.filter((tk) => tk.status === 'queued' || tk.status === 'running') ?? [];
  const overviewTasks =
    data?.recent_tasks.filter(
      (tk) => tk.status === 'queued' || tk.status === 'running' || tk.download_ready,
    ) ?? [];
  const activeTaskCount = activeTasks.length;
  const stagingUsed = data ? Math.max(0, data.staging.total_bytes - data.staging.free_bytes) : 0;
  const stagingPct = data ? formatPercent(stagingUsed, data.staging.total_bytes) : 0;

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
      <FeedbackAlert error={error} onClearError={clearError} />

      {data && (
        <Stack spacing={3}>
          <Box
            sx={{
              display: 'grid',
              gap: 2,
              gridTemplateColumns: { xs: '1fr', sm: 'repeat(2, 1fr)', lg: 'repeat(4, 1fr)' },
              gridAutoRows: '1fr',
            }}
          >
            <KpiCard
              label={t('overview.kpi.pools')}
              value={data.pools.length}
              footer={t('overview.kpi.usable', { count: data.tape_counts.usable })}
            />
            <KpiCard
              label={t('overview.kpi.tapes')}
              value={data.tape_counts.total}
              footer={[
                t('overview.kpi.usable', { count: data.tape_counts.usable }),
                t('overview.kpi.offline', { count: data.tape_counts.offline }),
                t('overview.kpi.unsupported', { count: data.tape_counts.unsupported }),
              ].join(' · ')}
            />
            <KpiCard
              label={t('overview.kpi.staging')}
              value={`${stagingPct}%`}
              progress={stagingPct}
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
                {t('overview.drivesTitle')}
              </Typography>
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.5,
                  gridTemplateColumns: { xs: '1fr', sm: 'repeat(2, 1fr)' },
                  gridAutoRows: '1fr',
                }}
              >
                {data.drives.map((drv) => (
                  <Box
                    key={drv.id}
                    sx={{
                      height: '100%',
                      minHeight: 104,
                      p: 1.5,
                      border: 1,
                      borderColor: 'divider',
                      borderRadius: 1.5,
                      display: 'flex',
                      flexDirection: 'column',
                      justifyContent: 'space-between',
                    }}
                  >
                    <Stack direction="row" justifyContent="space-between" alignItems="center">
                      <MonoBadge value={drv.id} tone="primary" />
                      <Chip
                        size="small"
                        color={drv.busy ? 'info' : 'default'}
                        label={drv.busy ? t('overview.driveBusy') : t('overview.driveIdle')}
                      />
                    </Stack>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      noWrap
                      sx={{ mt: 0.75 }}
                    >
                      {drv.device}
                    </Typography>
                    <Typography variant="body2" sx={{ mt: 0.5 }}>
                      {drv.loaded
                        ? t('overview.driveLoaded', { tag: drv.volume_tag })
                        : t('overview.driveEmpty')}
                    </Typography>
                  </Box>
                ))}
              </Box>
            </CardContent>
          </Card>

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
                onDownload={(taskId) => void triggerTaskDownload(taskId)}
              />
            </CardContent>
          </Card>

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
                    gridTemplateColumns: { xs: '1fr', md: 'repeat(2, 1fr)' },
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
                      }}
                    >
                      <Stack
                        direction="row"
                        justifyContent="space-between"
                        alignItems="center"
                        sx={{ mb: 1 }}
                      >
                        <Typography variant="subtitle1">{pool.name}</Typography>
                        <Typography variant="caption" color="text.secondary">
                          {pool.tape_count} {t('pools.col.tapes')} · {pool.file_count}{' '}
                          {t('pools.col.files')}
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
        </Stack>
      )}
    </Box>
  );
}
