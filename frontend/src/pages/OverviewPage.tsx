import { useCallback, type ReactNode } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardActionArea from '@mui/material/CardActionArea';
import CardContent from '@mui/material/CardContent';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import ArrowForwardIcon from '@mui/icons-material/ArrowForward';
import FolderCopyOutlinedIcon from '@mui/icons-material/FolderCopyOutlined';
import Inventory2OutlinedIcon from '@mui/icons-material/Inventory2Outlined';
import MemoryOutlinedIcon from '@mui/icons-material/MemoryOutlined';
import StorageOutlinedIcon from '@mui/icons-material/StorageOutlined';
import SyncAltOutlinedIcon from '@mui/icons-material/SyncAltOutlined';
import { api } from '../api/client';
import type { TapeCounts } from '../api/types';
import { useAuth } from '../auth/context';
import { CapacityBar } from '../components/CapacityBar';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { SectionCard } from '../components/SectionCard';
import { SegmentedBar } from '../components/SegmentedBar';
import { PoolPolicyChips } from '../components/StatusChip';
import { TasksTable } from '../components/TasksTable';
import { useI18n } from '../i18n/context';
import { getOctopusSurfaces } from '../theme/palette';
import {
  compareTasksOldestFirst,
  formatBytes,
  formatPercent,
  isActiveTaskStatus,
} from '../utils/format';
import { usePollingQuery } from '../utils/usePollingQuery';
import { useTaskDownload } from '../utils/useTaskDownload';
import { DriveBayCard } from './hardware/DriveBayCard';

function KpiCard({
  label,
  value,
  footer,
  icon,
  bar,
}: {
  label: string;
  value: string | number;
  footer: string;
  icon?: ReactNode;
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
          gap: 0.75,
        }}
      >
        <Box>
          <Stack direction="row" justifyContent="space-between" alignItems="flex-start" spacing={1}>
            <Box sx={{ minWidth: 0 }}>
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
              <Typography variant="h4" sx={{ mt: 0.75, mb: 1, fontVariantNumeric: 'tabular-nums' }}>
                {value}
              </Typography>
            </Box>
            {icon && (
              <Box
                sx={(theme) => ({
                  width: 34,
                  height: 34,
                  borderRadius: '7px',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  flexShrink: 0,
                  border: '1px solid',
                  borderColor: getOctopusSurfaces(theme).border,
                  bgcolor: getOctopusSurfaces(theme).recessed,
                  color: 'text.secondary',
                })}
              >
                {icon}
              </Box>
            )}
          </Stack>
          {bar}
        </Box>
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {footer.replace(/(\d)\s+(B|KiB|MiB|GiB|TiB|PiB)\b/g, '$1\u00A0$2')}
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
  const segments = [
    {
      key: 'assigned',
      kind: 'assigned',
      value: assigned,
      color: 'info.main',
      tooltip: t('overview.kpi.tapesAssigned', { count: assigned }),
    },
    {
      key: 'idle',
      kind: 'idle',
      value: idle,
      color: 'success.main',
      tooltip: t('overview.kpi.tapesIdle', { count: idle }),
    },
    {
      key: 'unsupported',
      kind: 'unsupported',
      value: counts.unsupported,
      color: 'warning.main',
      hatched: true,
      tooltip: t('overview.kpi.tapesUnsupported', { count: counts.unsupported }),
    },
  ];

  return (
    <SegmentedBar
      testId="tape-counts-bar"
      segments={segments}
      total={counts.total}
      height={5}
      sx={{ mb: 1 }}
    />
  );
}

export function OverviewPage() {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const { downloadError, clearDownloadError, downloadTask } = useTaskDownload();
  const fetchOverview = useCallback((signal: AbortSignal) => api.getOverview(signal), []);
  const {
    data,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchOverview, 4000);
  const error = downloadError ?? pollError;

  const overviewTasks = (
    data?.recent_tasks.filter((tk) => isActiveTaskStatus(tk.status) || tk.download_ready) ?? []
  ).sort(compareTasksOldestFirst);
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

  const showDrives = Boolean(data && (isFullAccess || data.drives.length > 0));

  return (
    <Box>
      <PageHeader
        title={t('overview.title')}
        subtitle={t('overview.subtitle')}
        actions={<RefreshButton onClick={reload} disabled={loading} />}
      />
      <FeedbackAlert
        error={error}
        onClearError={() => {
          clearDownloadError();
          clearError();
        }}
      />

      {!data && loading && (
        <Card>
          <LoadingSpinner />
        </Card>
      )}

      {data && tc && (
        <Stack spacing={{ xs: 2, sm: 3 }}>
          <Box
            sx={{
              display: 'grid',
              gap: { xs: 1.25, sm: 2 },
              gridTemplateColumns: {
                xs: '1fr',
                sm: 'repeat(2, minmax(0, 1fr))',
                lg: 'repeat(4, minmax(0, 1fr))',
              },
              gridAutoRows: '1fr',
            }}
          >
            <KpiCard
              icon={<FolderCopyOutlinedIcon fontSize="small" />}
              label={t('overview.kpi.pools')}
              value={data.pools.length}
              footer={t('overview.kpi.poolsSummary', {
                files: totalFiles,
                size: formatBytes(totalBytes),
              })}
            />
            <KpiCard
              icon={<Inventory2OutlinedIcon fontSize="small" />}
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
              icon={<StorageOutlinedIcon fontSize="small" />}
              label={t('overview.kpi.staging')}
              value={`${stagingPct}%`}
              bar={
                <LinearProgress
                  variant="determinate"
                  value={stagingPct}
                  color="info"
                  sx={{ height: 5, borderRadius: '3px', mb: 1 }}
                />
              }
              footer={t('overview.kpi.stagingDetail', {
                staged: formatBytes(data.staging.staged_bytes),
                free: formatBytes(data.staging.free_bytes),
                total: formatBytes(data.staging.total_bytes),
              })}
            />
            <KpiCard
              icon={<SyncAltOutlinedIcon fontSize="small" />}
              label={t('overview.kpi.activeTasks')}
              value={data.active_task_count}
              footer={t('overview.kpi.activeHint')}
            />
          </Box>

          <SectionCard
            icon={<FolderCopyOutlinedIcon fontSize="small" sx={{ color: 'text.secondary' }} />}
            title={t('overview.poolsSummaryTitle')}
          >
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
                  <Card
                    key={pool.id}
                    sx={{
                      height: '100%',
                      minWidth: 0,
                      borderRadius: '8px',
                      transition: 'border-color 150ms ease',
                      '&:hover': { borderColor: 'primary.main' },
                    }}
                  >
                    <CardActionArea
                      component={RouterLink}
                      to={`/pools/${encodeURIComponent(pool.name)}`}
                      sx={{
                        height: '100%',
                        p: 2,
                        display: 'flex',
                        flexDirection: 'column',
                        alignItems: 'stretch',
                        justifyContent: 'space-between',
                        gap: 1.25,
                      }}
                    >
                      <Stack
                        direction="row"
                        justifyContent="space-between"
                        alignItems="center"
                        spacing={1}
                        flexWrap="wrap"
                        useFlexGap
                      >
                        <Stack
                          direction="row"
                          spacing={0.75}
                          alignItems="center"
                          flexWrap="wrap"
                          useFlexGap
                          sx={{ minWidth: 0 }}
                        >
                          <Typography
                            variant="subtitle1"
                            sx={{ overflowWrap: 'anywhere', minWidth: 0 }}
                          >
                            {pool.name}
                          </Typography>
                          <PoolPolicyChips pool={pool} />
                        </Stack>
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{ flexShrink: 0, fontVariantNumeric: 'tabular-nums' }}
                        >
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
                    </CardActionArea>
                  </Card>
                ))}
              </Box>
            )}
          </SectionCard>

          {showDrives && (
            <SectionCard
              icon={<MemoryOutlinedIcon fontSize="small" sx={{ color: 'text.secondary' }} />}
              title={t('overview.drivesTitle')}
              action={
                isFullAccess ? (
                  <Button
                    component={RouterLink}
                    to="/hardware"
                    size="small"
                    variant="outlined"
                    endIcon={<ArrowForwardIcon />}
                  >
                    {t('overview.viewAllTapes')}
                  </Button>
                ) : undefined
              }
            >
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.5,
                  gridTemplateColumns: { xs: '1fr', md: 'repeat(2, minmax(0, 1fr))' },
                  gridAutoRows: '1fr',
                }}
              >
                {data.drives.map((drv) => (
                  <DriveBayCard key={drv.id} drive={drv} compact />
                ))}
              </Box>
            </SectionCard>
          )}

          <SectionCard
            icon={<SyncAltOutlinedIcon fontSize="small" sx={{ color: 'text.secondary' }} />}
            title={t('overview.recentTasksTitle')}
            action={
              <Button
                component={RouterLink}
                to="/tasks"
                size="small"
                variant="outlined"
                endIcon={<ArrowForwardIcon />}
              >
                {t('overview.viewAllTasks')}
              </Button>
            }
          >
            <TasksTable
              tasks={overviewTasks.slice(0, 8)}
              emptyMessage={t('overview.noTasks')}
              compact
              onDownload={downloadTask}
            />
          </SectionCard>
        </Stack>
      )}
    </Box>
  );
}
