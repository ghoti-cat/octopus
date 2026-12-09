import { useEffect, useMemo, useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import type { DriveState, HardwareResponse, SlotState } from '../api/types';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';

interface LoadDriveDialogProps {
  drive: DriveState | null;
  slots: SlotState[];
  onClose: () => void;
  onLoaded: (hw: HardwareResponse) => void;
}

export function LoadDriveDialog({ drive, slots, onClose, onLoaded }: LoadDriveDialogProps) {
  const { t } = useI18n();
  const [selectedSlot, setSelectedSlot] = useState<number | ''>('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const compatibleSlots = useMemo(
    () =>
      slots.filter((slot) => {
        if (!slot.full || slot.unsupported || !slot.volume_tag) return false;
        if (!drive || drive.supported_media.length === 0) return true;
        const media = slot.media_type.toUpperCase();
        return drive.supported_media.some((m) => m.trim().toUpperCase() === media);
      }),
    [drive, slots],
  );

  useEffect(() => {
    if (!drive) return;
    setSelectedSlot(compatibleSlots[0]?.address ?? '');
    setError(null);
  }, [drive, compatibleSlots]);

  const handleLoad = async () => {
    if (!drive || selectedSlot === '') return;
    setSubmitting(true);
    setError(null);
    try {
      const updated = await api.loadDrive(drive.id, Number(selectedSlot));
      onLoaded(updated);
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      open={Boolean(drive)}
      onClose={submitting ? undefined : onClose}
      maxWidth="xs"
      fullWidth
    >
      <DialogTitle>{t('hardware.loadTitle', { drive: drive?.id ?? '' })}</DialogTitle>
      <DialogContent dividers>
        {error && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {error}
          </Alert>
        )}
        {compatibleSlots.length === 0 ? (
          <Typography variant="body2" color="text.secondary">
            {t('hardware.loadNoSlots')}
          </Typography>
        ) : (
          <FormControl fullWidth size="small" sx={{ mt: 1 }}>
            <InputLabel>{t('hardware.loadSelectSlot')}</InputLabel>
            <Select
              label={t('hardware.loadSelectSlot')}
              value={selectedSlot}
              onChange={(e) => setSelectedSlot(Number(e.target.value))}
            >
              {compatibleSlots.map((slot) => (
                <MenuItem key={slot.address} value={slot.address}>
                  {t('hardware.slotNumber', { slot: slot.address })} — {slot.volume_tag} (
                  {slot.media_type})
                </MenuItem>
              ))}
            </Select>
          </FormControl>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={submitting}>
          {t('common.cancel')}
        </Button>
        <Button
          variant="contained"
          onClick={() => void handleLoad()}
          disabled={submitting || selectedSlot === ''}
        >
          {t('hardware.load')}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
