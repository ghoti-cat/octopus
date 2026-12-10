import type { ReactNode } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import CircularProgress from '@mui/material/CircularProgress';
import IconButton from '@mui/material/IconButton';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import CloseIcon from '@mui/icons-material/Close';
import { useI18n } from '../i18n/context';

interface FeedbackAlertProps {
  error?: string | null;
  success?: ReactNode;
  successAction?: { label: string; to: string } | null;
  onClearError?: () => void;
  onClearSuccess?: () => void;
}

export function FeedbackAlert({
  error,
  success,
  successAction,
  onClearError,
  onClearSuccess,
}: FeedbackAlertProps) {
  const { t } = useI18n();
  return (
    <>
      {error && (
        <Alert severity="error" onClose={onClearError} sx={{ mb: 2 }}>
          {error}
        </Alert>
      )}
      {success && (
        <Alert
          severity="success"
          onClose={successAction ? undefined : onClearSuccess}
          action={
            successAction ? (
              <Stack direction="row" spacing={0.5} alignItems="center">
                <Button component={RouterLink} to={successAction.to} size="small" color="inherit">
                  {successAction.label}
                </Button>
                {onClearSuccess && (
                  <IconButton
                    size="small"
                    color="inherit"
                    aria-label={t('common.close')}
                    onClick={onClearSuccess}
                  >
                    <CloseIcon fontSize="small" />
                  </IconButton>
                )}
              </Stack>
            ) : undefined
          }
          sx={{ mb: 2 }}
        >
          {success}
        </Alert>
      )}
    </>
  );
}

export function EmptyState({ message }: { message: string }) {
  return (
    <Box sx={{ py: 5, px: 2, textAlign: 'center' }}>
      <Typography variant="body2" color="text.secondary">
        {message}
      </Typography>
    </Box>
  );
}

export function LoadingSpinner({ label }: { label?: string }) {
  if (label) {
    return (
      <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 2 }}>
        <CircularProgress size={20} />
        <Typography variant="body2">{label}</Typography>
      </Stack>
    );
  }
  return (
    <Stack alignItems="center" sx={{ py: 5 }}>
      <CircularProgress size={24} />
    </Stack>
  );
}
