import { useCallback, useState } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import Link from '@mui/material/Link';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import AddIcon from '@mui/icons-material/Add';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import { api } from '../api/client';
import type { Pool } from '../api/types';
import { useAuth } from '../auth/context';
import { CapacityBar } from '../components/CapacityBar';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { DataTableCard } from '../components/DataTableCard';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { PoolPolicyChips } from '../components/StatusChip';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY } from '../theme/palette';
import { errorMessage } from '../utils/format';
import { renderWithCode } from '../utils/renderWithCode';
import { useAsyncQuery } from '../utils/usePollingQuery';
import { PoolFormDialog } from './PoolFormDialog';

export function PoolsPage() {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const fetchPools = useCallback((signal: AbortSignal) => api.listPools(signal), []);
  const {
    data: poolList,
    loading,
    error: queryError,
    clearError,
    reload,
  } = useAsyncQuery(fetchPools);
  const [actionError, setActionError] = useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<Pool | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Pool | null>(null);
  const [deleting, setDeleting] = useState(false);

  const pools = poolList ?? [];
  const error = actionError ?? queryError;

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deletePool(deleteTarget.name);
      setDeleteTarget(null);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Box>
      <PageHeader
        title={t('pools.title')}
        subtitle={t('pools.subtitle')}
        actions={
          <>
            <RefreshButton onClick={reload} disabled={loading} />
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

      <FeedbackAlert
        error={error}
        onClearError={() => {
          setActionError(null);
          clearError();
        }}
      />

      <DataTableCard
        loading={loading && pools.length === 0}
        refreshing={loading && pools.length > 0}
        empty={pools.length === 0}
        emptyMessage={isFullAccess ? t('overview.noPools') : t('pools.empty')}
        head={
          <>
            <TableCell sx={{ minWidth: 180 }}>{t('pools.col.name')}</TableCell>
            <TableCell sx={{ minWidth: 120 }}>{t('pools.col.policies')}</TableCell>
            <TableCell align="right">{t('pools.col.tapes')}</TableCell>
            <TableCell align="right">{t('pools.col.files')}</TableCell>
            <TableCell sx={{ minWidth: 250 }}>{t('pools.col.capacity')}</TableCell>
            {isFullAccess && <TableCell align="right">{t('common.actions')}</TableCell>}
          </>
        }
      >
        {pools.map((pool) => (
          <TableRow key={pool.id} hover>
            <TableCell sx={{ minWidth: 180, maxWidth: 300 }}>
              <Link
                component={RouterLink}
                to={`/pools/${encodeURIComponent(pool.name)}`}
                underline="hover"
                sx={{ fontWeight: 700, overflowWrap: 'break-word' }}
              >
                {pool.name}
              </Link>
              {pool.description && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  display="block"
                  sx={{ overflowWrap: 'break-word' }}
                >
                  {pool.description}
                </Typography>
              )}
            </TableCell>
            <TableCell>
              {pool.compression || pool.auto_evict_oldest ? (
                <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                  <PoolPolicyChips pool={pool} />
                </Stack>
              ) : (
                '—'
              )}
            </TableCell>
            <TableCell
              align="right"
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
              }}
            >
              {pool.tape_count}
            </TableCell>
            <TableCell
              align="right"
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
              }}
            >
              {pool.file_count}
            </TableCell>
            <TableCell sx={{ minWidth: 250 }}>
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
      </DataTableCard>

      <PoolFormDialog
        open={dialogOpen}
        editing={editing}
        onClose={() => setDialogOpen(false)}
        onSaved={reload}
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
