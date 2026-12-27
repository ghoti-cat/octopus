import { useEffect, useState, type FormEvent } from 'react';
import Checkbox from '@mui/material/Checkbox';
import Radio from '@mui/material/Radio';
import RadioGroup from '@mui/material/RadioGroup';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import type { CreateAPIKeyResponse, KeyRole, Pool } from '../api/types';
import { ModalDialog } from '../components/ModalDialog';
import { OptionControlLabel } from '../components/OptionControlLabel';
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
    <ModalDialog
      open={open}
      title={t('keys.form.title')}
      busy={submitting}
      error={error}
      confirmLabel={t('common.create')}
      confirmDisabled={!canSubmit}
      onClose={onClose}
      onSubmit={(e) => void handleSubmit(e)}
    >
      <Stack spacing={2.5}>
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
            <OptionControlLabel
              value="full_access"
              control={<Radio size="small" sx={{ py: 0.25, pl: 0, pr: 1 }} />}
              title={t('auth.roleFull')}
              description={t('keys.form.roleFullDesc')}
            />
            <OptionControlLabel
              value="pool_scoped"
              control={<Radio size="small" sx={{ py: 0.25, pl: 0, pr: 1 }} />}
              title={t('auth.roleScoped')}
              description={t('keys.form.roleScopedDesc')}
            />
          </RadioGroup>
        </div>

        {role === 'pool_scoped' && (
          <div>
            <Typography variant="subtitle2" sx={{ mb: 1 }}>
              {t('keys.form.poolMatrix')}
            </Typography>
            <TableContainer
              sx={{
                overflowX: 'auto',
                border: 1,
                borderColor: 'divider',
                borderRadius: 1,
              }}
            >
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell sx={{ px: { xs: 1.25, sm: 2 } }}>{t('pools.col.name')}</TableCell>
                    <TableCell align="center" sx={{ whiteSpace: 'nowrap', px: { xs: 1, sm: 2 } }}>
                      {t('keys.form.read')}
                    </TableCell>
                    <TableCell align="center" sx={{ whiteSpace: 'nowrap', px: { xs: 1, sm: 2 } }}>
                      {t('keys.form.write')}
                    </TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {pools.map((pool) => {
                    const draft = matrix[pool.id] ?? { can_read: false, can_write: false };
                    return (
                      <TableRow key={pool.id}>
                        <TableCell
                          sx={{
                            minWidth: 110,
                            px: { xs: 1.25, sm: 2 },
                            overflowWrap: 'anywhere',
                          }}
                        >
                          {pool.name}
                        </TableCell>
                        <TableCell align="center" sx={{ px: { xs: 1, sm: 2 } }}>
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
                        <TableCell align="center" sx={{ px: { xs: 1, sm: 2 } }}>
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
            </TableContainer>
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
    </ModalDialog>
  );
}
