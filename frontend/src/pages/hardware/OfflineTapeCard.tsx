import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import type { Tape } from '../../api/types';
import { TapeCatalogActions, TapeCatalogDetails, TapeHeaderBadges } from './TapeCatalogControls';

interface OfflineTapeCardProps {
  tape: Tape;
  busy: boolean;
  onScan: (tag: string) => void;
  onToggleDamaged: (tape: Tape) => void;
  onDelete: (tag: string) => void;
}

export function OfflineTapeCard({
  tape,
  busy,
  onScan,
  onToggleDamaged,
  onDelete,
}: OfflineTapeCardProps) {
  return (
    <Paper
      variant="outlined"
      sx={{
        height: '100%',
        minWidth: 0,
        p: 1.5,
        borderRadius: '8px',
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
      }}
    >
      <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
        <TapeHeaderBadges volumeTag={tape.volume_tag} mediaType={tape.media_type} tape={tape} />
      </Stack>
      <TapeCatalogDetails
        tape={tape}
        actions={
          <TapeCatalogActions
            tape={tape}
            allowScan={false}
            busy={busy}
            onScan={onScan}
            onToggleDamaged={onToggleDamaged}
            onDelete={onDelete}
          />
        }
      />
    </Paper>
  );
}
