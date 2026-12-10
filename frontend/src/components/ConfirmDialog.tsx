import { useMemo, type ReactNode } from 'react';
import Typography from '@mui/material/Typography';
import { useRetainedValue } from '../utils/useRetainedValue';
import { ModalDialog } from './ModalDialog';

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
  const snapshot = useMemo(
    () => ({ title, description, cancelLabel, confirmLabel, confirmColor }),
    [title, description, cancelLabel, confirmLabel, confirmColor],
  );
  const shown = useRetainedValue(snapshot, open);

  return (
    <ModalDialog
      open={open}
      title={shown.title}
      busy={loading}
      cancelLabel={shown.cancelLabel}
      confirmLabel={shown.confirmLabel}
      confirmColor={shown.confirmColor}
      onClose={onCancel}
      onConfirm={onConfirm}
    >
      <Typography variant="body2">{shown.description}</Typography>
    </ModalDialog>
  );
}
