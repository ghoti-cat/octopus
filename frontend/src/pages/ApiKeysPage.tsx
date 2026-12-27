import { useCallback, useState } from 'react';
import { alpha } from '@mui/material/styles';
import Alert from '@mui/material/Alert';
import AlertTitle from '@mui/material/AlertTitle';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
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
import { StatusPill } from '../components/StatusChip';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';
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
        refreshing={loading && keys.length > 0}
        empty={keys.length === 0}
        emptyMessage={t('keys.empty')}
        head={
          <>
            <TableCell sx={{ minWidth: 150 }}>{t('keys.col.name')}</TableCell>
            <TableCell>{t('keys.col.prefix')}</TableCell>
            <TableCell>{t('keys.col.role')}</TableCell>
            <TableCell sx={{ minWidth: 160 }}>{t('keys.col.permissions')}</TableCell>
            <TableCell>{t('keys.col.lastUsed')}</TableCell>
            <TableCell>{t('common.createdAt')}</TableCell>
            <TableCell align="right">{t('common.actions')}</TableCell>
          </>
        }
      >
        {keys.map((key) => (
          <TableRow key={key.id} hover>
            <TableCell sx={{ fontWeight: 600, minWidth: 150 }}>
              <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                <span>{key.name}</span>
                {key.id === me?.id && (
                  <StatusPill tone="success" label={t('keys.currentSession')} />
                )}
              </Stack>
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <MonoBadge value={`${key.key_prefix}...`} />
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <StatusPill
                tone={key.role === 'full_access' ? 'primary' : 'neutral'}
                dot={false}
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
                    <Box
                      key={perm.pool_id}
                      component="span"
                      sx={(theme) => ({
                        display: 'inline-flex',
                        alignItems: 'center',
                        height: 21,
                        px: 0.75,
                        borderRadius: '5px',
                        border: '1px solid',
                        borderColor: getOctopusSurfaces(theme).border,
                        bgcolor: getOctopusSurfaces(theme).recessed,
                        fontSize: '0.72rem',
                        fontWeight: 500,
                        whiteSpace: 'nowrap',
                      })}
                    >
                      {`${perm.pool_name || perm.pool_id} · ${formatPermLabel(
                        perm.can_read,
                        perm.can_write,
                      )}`}
                    </Box>
                  ))}
                </Stack>
              )}
            </TableCell>
            <TableCell
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
                fontSize: '0.75rem',
                color: 'text.secondary',
              }}
            >
              {formatDateTime(key.last_used_at, locale)}
            </TableCell>
            <TableCell
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
                fontSize: '0.75rem',
                color: 'text.secondary',
              }}
            >
              {formatDateTime(key.created_at, locale)}
            </TableCell>
            <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
              <Button
                size="small"
                color="inherit"
                variant="outlined"
                startIcon={<DeleteOutlineIcon sx={{ fontSize: 14 }} />}
                disabled={key.id === me?.id}
                onClick={() => setRevokeTarget(key)}
                sx={(theme) => ({
                  height: 26,
                  px: 0.875,
                  py: 0,
                  fontSize: '0.73rem',
                  color: 'text.secondary',
                  '&:hover': {
                    color: 'error.main',
                    borderColor: alpha(theme.palette.error.main, 0.5),
                    bgcolor: alpha(theme.palette.error.main, 0.08),
                  },
                })}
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
