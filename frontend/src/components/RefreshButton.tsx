import Button, { type ButtonProps } from '@mui/material/Button';
import RefreshIcon from '@mui/icons-material/Refresh';
import { useI18n } from '../i18n/context';

interface RefreshButtonProps {
  onClick: () => void;
  disabled?: boolean;
  sx?: ButtonProps['sx'];
}

export function RefreshButton({ onClick, disabled, sx }: RefreshButtonProps) {
  const { t } = useI18n();
  return (
    <Button
      variant="outlined"
      startIcon={<RefreshIcon />}
      onClick={onClick}
      disabled={disabled}
      sx={sx}
    >
      {t('common.refresh')}
    </Button>
  );
}
