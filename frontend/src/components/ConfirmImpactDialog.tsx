import { useEffect, useRef, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import type { TapeImpactResponse } from '../api/types';
import { useI18n } from '../i18n/context';
import { errorMessage, formatBytes } from '../utils/format';
import { MonoBadge } from './MonoBadge';

interface ConfirmImpactDialogProps {
  open: boolean;
  volumeTag: string;
  poolName?: string;
  mode: 'remove' | 'delete';
  loadImpact: () => Promise<TapeImpactResponse>;
  onConfirm: (confirmFlag: boolean) => Promise<void>;
  onClose: () => void;
}

export function ConfirmImpactDialog({
  open,
  volumeTag,
  poolName,
  mode,
  loadImpact,
  onConfirm,
  onClose,
}: ConfirmImpactDialogProps) {
  const { t } = useI18n();
  const [impact, setImpact] = useState<TapeImpactResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [ackChecked, setAckChecked] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const snapshotRef = useRef({ volumeTag, poolName, mode });
  if (open && volumeTag) {
    snapshotRef.current = { volumeTag, poolName, mode };
  }
  const shown = open && volumeTag ? { volumeTag, poolName, mode } : snapshotRef.current;

  useEffect(() => {
    if (!open || !volumeTag) return;
    let active = true;
    setLoading(true);
    setImpact(null);
    setAckChecked(false);
    setError(null);
    loadImpact()
      .then((res) => {
        if (active) setImpact(res);
      })
      .catch((err: unknown) => {
        if (active) setError(errorMessage(err));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, volumeTag, loadImpact]);

  const affected = impact?.affected_files ?? [];
  const hasAffected = affected.length > 0;
  const confirmDisabled = loading || submitting || (hasAffected && !ackChecked);

  const handleSubmit = async () => {
    setSubmitting(true);
    setError(null);
    try {
      await onConfirm(true);
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  const title =
    shown.mode === 'remove'
      ? t('impact.removeFromPoolTitle', { tag: shown.volumeTag, pool: shown.poolName ?? '' })
      : t('impact.deleteTapeTitle', { tag: shown.volumeTag });

  return (
    <Dialog open={open} onClose={submitting ? undefined : onClose} maxWidth="md" fullWidth>
      <DialogTitle>{title}</DialogTitle>
      <DialogContent dividers>
        {error && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {error}
          </Alert>
        )}
        {loading && (
          <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 3 }}>
            <CircularProgress size={20} />
            <Typography variant="body2">{t('impact.loading')}</Typography>
          </Stack>
        )}
        {!loading && impact && !hasAffected && (
          <Alert severity="info">{t('impact.noFiles', { tag: shown.volumeTag })}</Alert>
        )}
        {!loading && hasAffected && (
          <Stack spacing={2}>
            <Alert severity="warning">
              <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
                {t('impact.warningTitle', { count: affected.length })}
              </Typography>
              <Typography variant="body2">{t('impact.warningBody')}</Typography>
            </Alert>
            <Box
              sx={{
                maxHeight: 300,
                overflow: 'auto',
                border: 1,
                borderColor: 'divider',
                borderRadius: 1,
              }}
            >
              <Table size="small" stickyHeader>
                <TableHead>
                  <TableRow>
                    <TableCell>{t('impact.col.objectKey')}</TableCell>
                    <TableCell>{t('impact.col.size')}</TableCell>
                    <TableCell>{t('impact.col.tapes')}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {affected.map((file) => {
                    const spanned = file.fragment_count > 1 || file.volume_tags.length > 1;
                    return (
                      <TableRow key={file.id}>
                        <TableCell>
                          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
                            <MonoBadge value={file.object_key} />
                            {spanned && (
                              <Chip
                                size="small"
                                color="warning"
                                label={t('impact.spannedBadge', {
                                  count: Math.max(file.volume_tags.length, file.fragment_count),
                                })}
                              />
                            )}
                          </Stack>
                        </TableCell>
                        <TableCell sx={{ whiteSpace: 'nowrap' }}>
                          {formatBytes(file.size_bytes)}
                        </TableCell>
                        <TableCell>
                          <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                            {file.volume_tags.map((tag) => (
                              <MonoBadge
                                key={tag}
                                value={tag}
                                tone={tag === shown.volumeTag ? 'error' : 'neutral'}
                              />
                            ))}
                          </Stack>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </Box>
            <FormControlLabel
              control={
                <Checkbox checked={ackChecked} onChange={(e) => setAckChecked(e.target.checked)} />
              }
              label={t('impact.confirmCheckbox', { count: affected.length })}
            />
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={submitting}>
          {t('common.cancel')}
        </Button>
        <Button
          variant="contained"
          color="error"
          onClick={() => void handleSubmit()}
          disabled={confirmDisabled}
        >
          {shown.mode === 'remove' ? t('impact.confirmRemove') : t('impact.confirmDelete')}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
