import { useRef, type ReactNode } from 'react';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import Typography from '@mui/material/Typography';
import { useI18n } from '../i18n/context';

interface ConfirmDialogProps {
  open: boolean;
  title: ReactNode;
  description: ReactNode;
  cancelLabel?: string;
  confirmLabel: string;
  confirmColor?: 'primary' | 'error' | 'warning';
  loading?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}

export function ConfirmDialog({
  open,
  title,
  description,
  cancelLabel,
  confirmLabel,
  confirmColor = 'error',
  loading = false,
  onCancel,
  onConfirm,
}: ConfirmDialogProps) {
  const { t } = useI18n();
  const snapshotRef = useRef({
    title,
    description,
    cancelLabel,
    confirmLabel,
    confirmColor,
  });
  if (open) {
    snapshotRef.current = { title, description, cancelLabel, confirmLabel, confirmColor };
  }
  const shown = open
    ? { title, description, cancelLabel, confirmLabel, confirmColor }
    : snapshotRef.current;

  return (
    <Dialog open={open} onClose={loading ? undefined : onCancel} maxWidth="sm" fullWidth>
      <DialogTitle>{shown.title}</DialogTitle>
      <DialogContent dividers>
        <Typography variant="body2">{shown.description}</Typography>
      </DialogContent>
      <DialogActions>
        <Button onClick={onCancel} disabled={loading}>
          {shown.cancelLabel ?? t('common.cancel')}
        </Button>
        <Button
          variant="contained"
          color={shown.confirmColor}
          onClick={onConfirm}
          disabled={loading}
        >
          {shown.confirmLabel}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
