import { useCallback, useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import AlertTitle from '@mui/material/AlertTitle';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import AddIcon from '@mui/icons-material/Add';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api } from '../api/client';
import type { APIKey, CreateAPIKeyResponse, Pool } from '../api/types';
import { useAuth } from '../auth/context';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { EmptyState, FeedbackAlert } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { useI18n } from '../i18n/context';
import { errorMessage, formatDateTime } from '../utils/format';
import { CreateApiKeyDialog } from './CreateApiKeyDialog';

export function ApiKeysPage() {
  const { t } = useI18n();
  const { me } = useAuth();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [pools, setPools] = useState<Pool[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [newRawKey, setNewRawKey] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<APIKey | null>(null);
  const [revoking, setRevoking] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [keyList, poolList] = await Promise.all([api.listApiKeys(), api.listPools()]);
      setKeys(keyList);
      setPools(poolList);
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

  const handleConfirmRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    try {
      await api.deleteApiKey(revokeTarget.id);
      setRevokeTarget(null);
      await load();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setRevoking(false);
    }
  };

  const handleCreated = (res: CreateAPIKeyResponse) => {
    setNewRawKey(res.raw_key);
    void load();
  };

  return (
    <Box>
      <PageHeader
        title={t('keys.title')}
        subtitle={t('keys.subtitle')}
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
            <Button variant="contained" startIcon={<AddIcon />} onClick={() => setCreateOpen(true)}>
              {t('keys.createButton')}
            </Button>
          </>
        }
      />

      <FeedbackAlert error={error} onClearError={() => setError(null)} />

      {newRawKey && (
        <Alert severity="success" onClose={() => setNewRawKey(null)} sx={{ mb: 2.5 }}>
          <AlertTitle>{t('keys.newKeyAlertTitle')}</AlertTitle>
          <Typography variant="body2" sx={{ mb: 1 }}>
            {t('keys.newKeyAlertBody')}
          </Typography>
          <MonoBadge value={newRawKey} copyable tone="primary" />
        </Alert>
      )}

      <Card>
        {!loading && keys.length === 0 ? (
          <EmptyState message={t('keys.empty')} />
        ) : (
          <TableContainer sx={{ overflowX: 'auto' }}>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t('keys.col.name')}</TableCell>
                  <TableCell>{t('keys.col.prefix')}</TableCell>
                  <TableCell>{t('keys.col.role')}</TableCell>
                  <TableCell>{t('keys.col.permissions')}</TableCell>
                  <TableCell>{t('keys.col.lastUsed')}</TableCell>
                  <TableCell>{t('common.createdAt')}</TableCell>
                  <TableCell align="right">{t('common.actions')}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {keys.map((key) => (
                  <TableRow key={key.id} hover>
                    <TableCell sx={{ fontWeight: 600, whiteSpace: 'nowrap' }}>
                      <Stack
                        direction="row"
                        spacing={1}
                        alignItems="center"
                        flexWrap="wrap"
                        useFlexGap
                      >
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
                      <MonoBadge value={key.key_prefix} />
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      <Chip
                        size="small"
                        color={key.role === 'full_access' ? 'primary' : 'default'}
                        label={
                          key.role === 'full_access' ? t('auth.roleFull') : t('auth.roleScoped')
                        }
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
                              label={`${perm.pool_name || perm.pool_id} · ${[
                                perm.can_read ? 'R' : '',
                                perm.can_write ? 'W' : '',
                              ].join('')}`}
                            />
                          ))}
                        </Stack>
                      )}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      {formatDateTime(key.last_used_at)}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      {formatDateTime(key.created_at)}
                    </TableCell>
                    <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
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
              </TableBody>
            </Table>
          </TableContainer>
        )}
      </Card>

      <CreateApiKeyDialog
        open={createOpen}
        pools={pools}
        onClose={() => setCreateOpen(false)}
        onCreated={handleCreated}
      />

      <ConfirmDialog
        open={Boolean(revokeTarget)}
        title={t('keys.revokeTitle', { name: revokeTarget?.name ?? '' })}
        description={t('keys.revokeConfirm', { name: revokeTarget?.name ?? '' })}
        confirmLabel={t('keys.revoke')}
        loading={revoking}
        onCancel={() => setRevokeTarget(null)}
        onConfirm={() => void handleConfirmRevoke()}
      />
    </Box>
  );
}
