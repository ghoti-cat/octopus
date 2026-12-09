import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import Stack from '@mui/material/Stack';
import { api } from '../../api/client';
import { TapePickerList } from '../../components/TapePickerList';
import { useI18n } from '../../i18n/context';
import { errorMessage } from '../../utils/format';
import { useAvailableTapes } from '../../utils/useAvailableTapes';

interface AddTapesDialogProps {
  open: boolean;
  poolName: string;
  onClose: () => void;
  onAdded: () => void;
}

export function AddTapesDialog({ open, poolName, onClose, onAdded }: AddTapesDialogProps) {
  const { t } = useI18n();
  const { candidates, selected, loading, loadError, toggleTag } = useAvailableTapes(open);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const error = submitError ?? loadError;

  const handleAdd = async () => {
    if (selected.length === 0) return;
    setSubmitting(true);
    setSubmitError(null);
    try {
      await api.addTapesToPool(poolName, selected);
      onAdded();
      onClose();
    } catch (err: unknown) {
      setSubmitError(errorMessage(err));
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
          <TapePickerList
            candidates={candidates}
            selected={selected}
            loading={loading}
            disabled={submitting}
            maxHeight={320}
            onToggle={toggleTag}
          />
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
