import { useEffect, useState, type FormEvent } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import Radio from '@mui/material/Radio';
import RadioGroup from '@mui/material/RadioGroup';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import type { CreateAPIKeyResponse, KeyRole, Pool } from '../api/types';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';

interface PoolPermDraft {
  can_read: boolean;
  can_write: boolean;
}

interface CreateApiKeyDialogProps {
  open: boolean;
  pools: Pool[];
  onClose: () => void;
  onCreated: (res: CreateAPIKeyResponse) => void;
}

export function CreateApiKeyDialog({ open, pools, onClose, onCreated }: CreateApiKeyDialogProps) {
  const { t } = useI18n();
  const [name, setName] = useState('');
  const [role, setRole] = useState<KeyRole>('pool_scoped');
  const [matrix, setMatrix] = useState<Record<string, PoolPermDraft>>({});
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName('');
    setRole('pool_scoped');
    setMatrix({});
    setError(null);
  }, [open]);

  const setPoolFlag = (poolId: string, field: 'can_read' | 'can_write', checked: boolean) => {
    setMatrix((prev) => {
      const current = prev[poolId] ?? { can_read: false, can_write: false };
      const next: PoolPermDraft = { ...current, [field]: checked };
      if (field === 'can_write' && checked) {
        next.can_read = true;
      }
      return { ...prev, [poolId]: next };
    });
  };

  const hasSelectedPermission = Object.values(matrix).some((d) => d.can_read || d.can_write);
  const canSubmit = Boolean(name.trim()) && (role === 'full_access' || hasSelectedPermission);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!canSubmit) return;
    setSubmitting(true);
    setError(null);
    try {
      const permissions =
        role === 'full_access'
          ? []
          : Object.entries(matrix)
              .filter(([, draft]) => draft.can_read || draft.can_write)
              .map(([poolId, draft]) => ({
                pool_id: poolId,
                can_read: draft.can_read,
                can_write: draft.can_write,
              }));
      const created = await api.createApiKey({
        name: name.trim(),
        role,
        permissions,
      });
      onCreated(created);
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onClose={submitting ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{t('keys.form.title')}</DialogTitle>
      <form onSubmit={(e) => void handleSubmit(e)}>
        <DialogContent dividers>
          <Stack spacing={2.5}>
            {error && <Alert severity="error">{error}</Alert>}
            <TextField
              label={t('keys.form.nameLabel')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              fullWidth
              disabled={submitting}
            />

            <div>
              <Typography variant="subtitle2" sx={{ mb: 1.25 }}>
                {t('keys.form.roleLabel')}
              </Typography>
              <RadioGroup
                value={role}
                onChange={(e) => setRole(e.target.value as KeyRole)}
                sx={{ gap: 1.5 }}
              >
                <FormControlLabel
                  value="full_access"
                  sx={{ alignItems: 'flex-start', m: 0 }}
                  control={<Radio size="small" sx={{ py: 0.25, pl: 0, pr: 1 }} />}
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.35 }}>
                        {t('auth.roleFull')}
                      </Typography>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        display="block"
                        sx={{ mt: 0.25, lineHeight: 1.4 }}
                      >
                        {t('keys.form.roleFullDesc')}
                      </Typography>
                    </Box>
                  }
                />
                <FormControlLabel
                  value="pool_scoped"
                  sx={{ alignItems: 'flex-start', m: 0 }}
                  control={<Radio size="small" sx={{ py: 0.25, pl: 0, pr: 1 }} />}
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.35 }}>
                        {t('auth.roleScoped')}
                      </Typography>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        display="block"
                        sx={{ mt: 0.25, lineHeight: 1.4 }}
                      >
                        {t('keys.form.roleScopedDesc')}
                      </Typography>
                    </Box>
                  }
                />
              </RadioGroup>
            </div>

            {role === 'pool_scoped' && (
              <div>
                <Typography variant="subtitle2" sx={{ mb: 1 }}>
                  {t('keys.form.poolMatrix')}
                </Typography>
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      <TableCell>{t('pools.col.name')}</TableCell>
                      <TableCell align="center">{t('keys.form.read')}</TableCell>
                      <TableCell align="center">{t('keys.form.write')}</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {pools.map((pool) => {
                      const draft = matrix[pool.id] ?? { can_read: false, can_write: false };
                      return (
                        <TableRow key={pool.id}>
                          <TableCell>{pool.name}</TableCell>
                          <TableCell align="center">
                            <Checkbox
                              size="small"
                              checked={draft.can_read}
                              inputProps={{
                                'aria-label': t('keys.form.poolPermAria', {
                                  pool: pool.name,
                                  perm: t('keys.form.read'),
                                }),
                              }}
                              onChange={(e) => setPoolFlag(pool.id, 'can_read', e.target.checked)}
                            />
                          </TableCell>
                          <TableCell align="center">
                            <Checkbox
                              size="small"
                              checked={draft.can_write}
                              inputProps={{
                                'aria-label': t('keys.form.poolPermAria', {
                                  pool: pool.name,
                                  perm: t('keys.form.write'),
                                }),
                              }}
                              onChange={(e) => setPoolFlag(pool.id, 'can_write', e.target.checked)}
                            />
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
                {!hasSelectedPermission && (
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    display="block"
                    sx={{ mt: 0.75 }}
                  >
                    {t('keys.form.permissionRequired')}
                  </Typography>
                )}
              </div>
            )}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={submitting}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" variant="contained" disabled={submitting || !canSubmit}>
            {t('common.create')}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
