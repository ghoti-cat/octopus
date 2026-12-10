import { useCallback, useState } from 'react';
import Alert from '@mui/material/Alert';
import AlertTitle from '@mui/material/AlertTitle';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import AddIcon from '@mui/icons-material/Add';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import { api } from '../api/client';
import type { APIKey, CreateAPIKeyResponse } from '../api/types';
import { useAuth } from '../auth/context';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { DataTableCard } from '../components/DataTableCard';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { useI18n } from '../i18n/context';
import { errorMessage, formatDateTime } from '../utils/format';
import { renderWithCode } from '../utils/renderWithCode';
import { useAsyncQuery } from '../utils/usePollingQuery';
import { CreateApiKeyDialog } from './CreateApiKeyDialog';

export function ApiKeysPage() {
  const { locale, t } = useI18n();
  const { me } = useAuth();
  const fetchKeysAndPools = useCallback(async (signal: AbortSignal) => {
    const [keys, pools] = await Promise.all([api.listApiKeys(signal), api.listPools(signal)]);
    return { keys, pools };
  }, []);
  const { data, loading, error: queryError, clearError, reload } = useAsyncQuery(fetchKeysAndPools);

  const [actionError, setActionError] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [newRawKey, setNewRawKey] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<APIKey | null>(null);
  const [revoking, setRevoking] = useState(false);

  const keys = data?.keys ?? [];
  const pools = data?.pools ?? [];
  const error = actionError ?? queryError;

  const handleConfirmRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    try {
      await api.deleteApiKey(revokeTarget.id);
      setRevokeTarget(null);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    } finally {
      setRevoking(false);
    }
  };

  const handleCreated = (res: CreateAPIKeyResponse) => {
    setNewRawKey(res.raw_key);
    reload();
  };

  const formatPermLabel = (canRead: boolean, canWrite: boolean) => {
    if (canRead && canWrite) return t('keys.permReadWriteShort');
    if (canWrite) return t('keys.permWriteShort');
    return t('keys.permReadShort');
  };

  return (
    <Box>
      <PageHeader
        title={t('keys.title')}
        subtitle={t('keys.subtitle')}
        actions={
          <>
            <RefreshButton onClick={reload} disabled={loading} />
            <Button variant="contained" startIcon={<AddIcon />} onClick={() => setCreateOpen(true)}>
              {t('keys.createButton')}
            </Button>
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

      {newRawKey && (
        <Alert severity="success" onClose={() => setNewRawKey(null)} sx={{ mb: 2.5 }}>
          <AlertTitle>{t('keys.newKeyAlertTitle')}</AlertTitle>
          <Typography variant="body2" sx={{ mb: 1 }}>
            {t('keys.newKeyAlertBody')}
          </Typography>
          <MonoBadge value={newRawKey} copyable tone="primary" />
        </Alert>
      )}

      <DataTableCard
        loading={loading && keys.length === 0}
        empty={keys.length === 0}
        emptyMessage={t('keys.empty')}
        head={
          <>
            <TableCell>{t('keys.col.name')}</TableCell>
            <TableCell>{t('keys.col.prefix')}</TableCell>
            <TableCell>{t('keys.col.role')}</TableCell>
            <TableCell>{t('keys.col.permissions')}</TableCell>
            <TableCell>{t('keys.col.lastUsed')}</TableCell>
            <TableCell>{t('common.createdAt')}</TableCell>
            <TableCell>{t('common.actions')}</TableCell>
          </>
        }
      >
        {keys.map((key) => (
          <TableRow key={key.id} hover>
            <TableCell sx={{ fontWeight: 600, whiteSpace: 'nowrap' }}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <span>{key.name}</span>
                {key.id === me?.id && (
                  <Chip
                    size="small"
                    color="success"
                    variant="outlined"
                    label={t('keys.currentSession')}
                  />
                )}
              </Stack>
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <MonoBadge value={`${key.key_prefix}...`} />
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <Chip
                size="small"
                color={key.role === 'full_access' ? 'primary' : 'default'}
                label={key.role === 'full_access' ? t('auth.roleFull') : t('auth.roleScoped')}
              />
            </TableCell>
            <TableCell>
              {key.role === 'full_access' ? (
                <Typography variant="caption" color="text.secondary" noWrap>
                  {t('keys.allPools')}
                </Typography>
              ) : (
                <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                  {key.permissions.map((perm) => (
                    <Chip
                      key={perm.pool_id}
                      size="small"
                      variant="outlined"
                      label={`${perm.pool_name || perm.pool_id} · ${formatPermLabel(
                        perm.can_read,
                        perm.can_write,
                      )}`}
                    />
                  ))}
                </Stack>
              )}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              {formatDateTime(key.last_used_at, locale)}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              {formatDateTime(key.created_at, locale)}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <Button
                size="small"
                color="error"
                variant="outlined"
                startIcon={<DeleteOutlineIcon fontSize="small" />}
                disabled={key.id === me?.id}
                onClick={() => setRevokeTarget(key)}
              >
                {t('keys.revoke')}
              </Button>
            </TableCell>
          </TableRow>
        ))}
      </DataTableCard>

      <CreateApiKeyDialog
        open={createOpen}
        pools={pools}
        onClose={() => setCreateOpen(false)}
        onCreated={handleCreated}
      />

      <ConfirmDialog
        open={Boolean(revokeTarget)}
        title={renderWithCode(t('keys.revokeTitle'), { name: revokeTarget?.name ?? '' })}
        description={renderWithCode(t('keys.revokeConfirm'), { name: revokeTarget?.name ?? '' })}
        confirmLabel={t('keys.revoke')}
        loading={revoking}
        onCancel={() => setRevokeTarget(null)}
        onConfirm={() => void handleConfirmRevoke()}
      />
    </Box>
  );
}
