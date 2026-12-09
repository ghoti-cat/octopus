import { useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import CircularProgress from '@mui/material/CircularProgress';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import List from '@mui/material/List';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { api } from '../../api/client';
import type { Tape } from '../../api/types';
import { MonoBadge } from '../../components/MonoBadge';
import { TapeStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { errorMessage, formatBytes } from '../../utils/format';
import { formatLocationLabel } from '../../utils/labels';

interface AddTapesDialogProps {
  open: boolean;
  poolName: string;
  onClose: () => void;
  onAdded: () => void;
}

export function AddTapesDialog({ open, poolName, onClose, onAdded }: AddTapesDialogProps) {
  const { t } = useI18n();
  const [candidates, setCandidates] = useState<Tape[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setLoading(true);
    setSelected([]);
    setError(null);
    api
      .getHardware()
      .then((hw) => {
        if (!active) return;
        const available = hw.tapes.filter(
          (tp) => !tp.pool_id && tp.status !== 'damaged' && tp.location_type !== 'offline',
        );
        setCandidates(available);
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
  }, [open]);

  const toggleTag = (tag: string) => {
    setSelected((prev) =>
      prev.includes(tag) ? prev.filter((item) => item !== tag) : [...prev, tag],
    );
  };

  const handleAdd = async () => {
    if (selected.length === 0) return;
    setSubmitting(true);
    setError(null);
    try {
      await api.addTapesToPool(poolName, selected);
      onAdded();
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onClose={submitting ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{t('poolTapes.addTitle', { pool: poolName })}</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          <Alert severity="info">{t('poolTapes.addNote')}</Alert>
          {error && <Alert severity="error">{error}</Alert>}
          {loading && (
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 2 }}>
              <CircularProgress size={20} />
              <Typography variant="body2">{t('common.loading')}</Typography>
            </Stack>
          )}
          {!loading && candidates.length === 0 && (
            <Typography variant="body2" color="text.secondary" sx={{ py: 2 }}>
              {t('poolTapes.noAvailableTapes')}
            </Typography>
          )}
          {!loading && candidates.length > 0 && (
            <List dense sx={{ maxHeight: 320, overflow: 'auto' }}>
              {candidates.map((tape) => {
                const checked = selected.includes(tape.volume_tag);
                return (
                  <ListItemButton key={tape.volume_tag} onClick={() => toggleTag(tape.volume_tag)}>
                    <ListItemIcon sx={{ minWidth: 36 }}>
                      <Checkbox edge="start" checked={checked} tabIndex={-1} disableRipple />
                    </ListItemIcon>
                    <ListItemText
                      primary={
                        <Stack direction="row" spacing={1} alignItems="center">
                          <MonoBadge value={tape.volume_tag} />
                          <TapeStatusChip status={tape.status} />
                        </Stack>
                      }
                      secondary={`${tape.media_type} · ${formatBytes(tape.capacity_bytes)} · ${formatLocationLabel(t, tape.location_type, tape.location_address)}`}
                    />
                  </ListItemButton>
                );
              })}
            </List>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={submitting}>
          {t('common.cancel')}
        </Button>
        <Button
          variant="contained"
          onClick={() => void handleAdd()}
          disabled={submitting || selected.length === 0}
        >
          {t('poolTapes.addConfirm', { count: selected.length })}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
