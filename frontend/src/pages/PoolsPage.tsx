import { useCallback, useEffect, useState } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Chip from '@mui/material/Chip';
import IconButton from '@mui/material/IconButton';
import Link from '@mui/material/Link';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import AddIcon from '@mui/icons-material/Add';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api } from '../api/client';
import type { Pool } from '../api/types';
import { useAuth } from '../auth/context';
import { CapacityBar } from '../components/CapacityBar';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { renderWithCode } from '../utils/renderWithCode';
import { PoolFormDialog } from './PoolFormDialog';

export function PoolsPage() {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const [pools, setPools] = useState<Pool[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<Pool | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Pool | null>(null);
  const [deleting, setDeleting] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listPools();
      setPools(list);
      setError(null);
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deletePool(deleteTarget.name);
      setDeleteTarget(null);
      await load();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  const renderPoolsCard = () => {
    if (loading && pools.length === 0) {
      return <LoadingSpinner />;
    }
    if (pools.length === 0) {
      return <EmptyState message={isFullAccess ? t('overview.noPools') : t('pools.empty')} />;
    }
    return (
      <TableContainer sx={{ overflowX: 'auto' }}>
        <Table size="small">
          <TableHead>
            <TableRow>
              <TableCell>{t('pools.col.name')}</TableCell>
              <TableCell>{t('pools.col.policies')}</TableCell>
              <TableCell align="right">{t('pools.col.tapes')}</TableCell>
              <TableCell align="right">{t('pools.col.files')}</TableCell>
              <TableCell sx={{ minWidth: 240 }}>{t('pools.col.capacity')}</TableCell>
              {isFullAccess && <TableCell align="right">{t('common.actions')}</TableCell>}
            </TableRow>
          </TableHead>
          <TableBody>
            {pools.map((pool) => (
              <TableRow key={pool.id} hover>
                <TableCell sx={{ maxWidth: 280 }}>
                  <Link
                    component={RouterLink}
                    to={`/pools/${encodeURIComponent(pool.name)}`}
                    underline="hover"
                    sx={{ fontWeight: 700, overflowWrap: 'anywhere' }}
                  >
                    {pool.name}
                  </Link>
                  {pool.description && (
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      sx={{ overflowWrap: 'anywhere' }}
                    >
                      {pool.description}
                    </Typography>
                  )}
                </TableCell>
                <TableCell>
                  {pool.compression || pool.auto_evict_oldest ? (
                    <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                      {pool.compression && (
                        <Chip
                          size="small"
                          variant="filled"
                          color="primary"
                          label={t('pools.policy.compression')}
                        />
                      )}
                      {pool.auto_evict_oldest && (
                        <Chip
                          size="small"
                          variant="filled"
                          color="warning"
                          label={t('pools.policy.autoEvict')}
                        />
                      )}
                    </Stack>
                  ) : (
                    '—'
                  )}
                </TableCell>
                <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                  {pool.tape_count}
                </TableCell>
                <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                  {pool.file_count}
                </TableCell>
                <TableCell sx={{ minWidth: 240 }}>
                  <CapacityBar
                    liveBytes={pool.live_bytes}
                    usedBytes={pool.used_bytes}
                    logicalLiveBytes={pool.logical_live_bytes}
                    deadBytes={pool.dead_bytes}
                    totalBytes={pool.total_capacity_bytes}
                    compact
                  />
                </TableCell>
                {isFullAccess && (
                  <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                    <Tooltip title={t('common.edit')}>
                      <IconButton
                        size="small"
                        aria-label={t('common.edit')}
                        onClick={() => {
                          setEditing(pool);
                          setDialogOpen(true);
                        }}
                      >
                        <EditOutlinedIcon fontSize="small" />
                      </IconButton>
                    </Tooltip>
                    <Tooltip title={t('common.delete')}>
                      <IconButton
                        size="small"
                        color="error"
                        aria-label={t('common.delete')}
                        onClick={() => setDeleteTarget(pool)}
                      >
                        <DeleteOutlineIcon fontSize="small" />
                      </IconButton>
                    </Tooltip>
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
    );
  };

  return (
    <Box>
      <PageHeader
        title={t('pools.title')}
        subtitle={t('pools.subtitle')}
        actions={
          <>
            <Button
              variant="outlined"
              startIcon={<RefreshIcon />}
              onClick={() => void load()}
              disabled={loading}
            >
              {t('common.refresh')}
            </Button>
            {isFullAccess && (
              <Button
                variant="contained"
                startIcon={<AddIcon />}
                onClick={() => {
                  setEditing(null);
                  setDialogOpen(true);
                }}
              >
                {t('pools.createButton')}
              </Button>
            )}
          </>
        }
      />

      <FeedbackAlert error={error} onClearError={() => setError(null)} />

      <Card>{renderPoolsCard()}</Card>

      <PoolFormDialog
        open={dialogOpen}
        editing={editing}
        onClose={() => setDialogOpen(false)}
        onSaved={() => void load()}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={renderWithCode(t('pools.deleteTitle'), { name: deleteTarget?.name ?? '' })}
        description={renderWithCode(t('pools.deleteConfirm'), { name: deleteTarget?.name ?? '' })}
        confirmLabel={t('common.delete')}
        loading={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleConfirmDelete()}
      />
    </Box>
  );
}
