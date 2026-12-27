import type { FormEvent, ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Button, { type ButtonProps } from '@mui/material/Button';
import Dialog, { type DialogProps } from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import { useI18n } from '../i18n/context';

interface ModalDialogProps {
  open: boolean;
  title: ReactNode;
  maxWidth?: DialogProps['maxWidth'];
  busy?: boolean;
  error?: string | null;
  cancelLabel?: string;
  onClose: () => void;
  onSubmit?: (event: FormEvent<HTMLFormElement>) => void;
  actions?: ReactNode;
  confirmLabel?: string;
  confirmColor?: ButtonProps['color'];
  confirmDisabled?: boolean;
  onConfirm?: () => void;
  children: ReactNode;
}

export function ModalDialog({
  open,
  title,
  maxWidth = 'sm',
  busy = false,
  error,
  cancelLabel,
  onClose,
  onSubmit,
  actions,
  confirmLabel,
  confirmColor = 'primary',
  confirmDisabled = false,
  onConfirm,
  children,
}: ModalDialogProps) {
  const { t } = useI18n();

  const body = (
    <>
      <DialogContent dividers>
        {error && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {error}
          </Alert>
        )}
        {children}
      </DialogContent>
      <DialogActions sx={{ flexWrap: 'wrap', gap: 1 }}>
        {actions ?? (
          <>
            <Button onClick={onClose} disabled={busy}>
              {cancelLabel ?? t('common.cancel')}
            </Button>
            {confirmLabel && (
              <Button
                type={onSubmit ? 'submit' : 'button'}
                variant="contained"
                color={confirmColor}
                loading={busy}
                disabled={confirmDisabled}
                onClick={onSubmit ? undefined : onConfirm}
              >
                {confirmLabel}
              </Button>
            )}
          </>
        )}
      </DialogActions>
    </>
  );

  return (
    <Dialog
      open={open}
      onClose={busy ? undefined : onClose}
      maxWidth={maxWidth}
      fullWidth
      slotProps={{
        paper: {
          sx: {
            m: { xs: 1.5, sm: 4 },
            width: { xs: 'calc(100% - 24px)', sm: 'calc(100% - 64px)' },
            maxHeight: 'calc(100dvh - 32px)',
          },
        },
      }}
    >
      <DialogTitle sx={{ overflowWrap: 'anywhere' }}>{title}</DialogTitle>
      {onSubmit ? <form onSubmit={onSubmit}>{body}</form> : body}
    </Dialog>
  );
}
