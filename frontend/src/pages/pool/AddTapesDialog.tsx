import { useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import Stack from '@mui/material/Stack';
import { api } from '../../api/client';
import { ModalDialog } from '../../components/ModalDialog';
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

  useEffect(() => {
    if (open) {
      setSubmitError(null);
    }
  }, [open]);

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
    <ModalDialog
      open={open}
      title={t('poolTapes.addTitle', { pool: poolName })}
      busy={submitting}
      error={error}
      confirmLabel={t('poolTapes.addConfirm', { count: selected.length })}
      confirmDisabled={selected.length === 0}
      onClose={onClose}
      onConfirm={() => void handleAdd()}
    >
      <Stack spacing={2}>
        <Alert severity="info">{t('poolTapes.addNote')}</Alert>
        <TapePickerList
          candidates={candidates}
          selected={selected}
          loading={loading}
          disabled={submitting}
          maxHeight={320}
          onToggle={toggleTag}
        />
      </Stack>
    </ModalDialog>
  );
}
