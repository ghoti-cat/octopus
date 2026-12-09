import Checkbox from '@mui/material/Checkbox';
import CircularProgress from '@mui/material/CircularProgress';
import List from '@mui/material/List';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { Tape } from '../api/types';
import { useI18n } from '../i18n/context';
import { formatBytes } from '../utils/format';
import { formatLocationLabel, formatMediaType } from '../utils/labels';
import { MonoBadge } from './MonoBadge';
import { TapeStatusChip } from './StatusChip';

interface TapePickerListProps {
  candidates: Tape[];
  selected: string[];
  loading: boolean;
  disabled?: boolean;
  maxHeight?: number;
  onToggle: (tag: string) => void;
}

export function TapePickerList({
  candidates,
  selected,
  loading,
  disabled = false,
  maxHeight = 260,
  onToggle,
}: TapePickerListProps) {
  const { t } = useI18n();

  if (loading) {
    return (
      <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 1.5 }}>
        <CircularProgress size={18} />
        <Typography variant="body2">{t('common.loading')}</Typography>
      </Stack>
    );
  }

  if (candidates.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary" sx={{ py: 1 }}>
        {t('poolTapes.noAvailableTapes')}
      </Typography>
    );
  }

  return (
    <List
      dense
      sx={{
        maxHeight,
        overflow: 'auto',
        border: 1,
        borderColor: 'divider',
        borderRadius: 1,
      }}
    >
      {candidates.map((tape) => {
        const checked = selected.includes(tape.volume_tag);
        return (
          <ListItemButton
            key={tape.volume_tag}
            disabled={disabled}
            onClick={() => onToggle(tape.volume_tag)}
          >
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
              secondary={`${formatMediaType(tape.media_type)} · ${formatBytes(tape.capacity_bytes)} · ${formatLocationLabel(t, tape.location_type, tape.location_address)}`}
            />
          </ListItemButton>
        );
      })}
    </List>
  );
}
