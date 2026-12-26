import { useState, type ReactNode } from 'react';
import Box from '@mui/material/Box';
import IconButton from '@mui/material/IconButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import CheckCircleOutlineIcon from '@mui/icons-material/CheckCircleOutline';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import MoreHorizIcon from '@mui/icons-material/MoreHoriz';
import ScannerOutlinedIcon from '@mui/icons-material/ScannerOutlined';
import WarningAmberOutlinedIcon from '@mui/icons-material/WarningAmberOutlined';
import type { Tape } from '../../api/types';
import { CapacityBar } from '../../components/CapacityBar';
import { VolumeTagBadge } from '../../components/MonoBadge';
import { TapeStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY, accessibleToneColor, getOctopusSurfaces } from '../../theme/palette';
import { formatMediaType } from '../../utils/labels';

const COMPACT_MENU_ITEM_SX = { py: 0.5, px: 1.5, minHeight: 30 } as const;
const COMPACT_MENU_ICON_SX = { minWidth: 22, color: 'inherit' } as const;
const COMPACT_MENU_TEXT_PROPS = { variant: 'body2' as const, fontSize: '0.8125rem' };

export function MediaGenBadge({ mediaType }: { mediaType: string }) {
  return (
    <Box
      component="span"
      sx={(theme) => ({
        display: 'inline-flex',
        alignItems: 'center',
        height: 21,
        px: 0.65,
        borderRadius: '4px',
        border: '1px solid',
        borderColor: getOctopusSurfaces(theme).border,
        color: 'text.secondary',
        fontFamily: MONO_FONT_FAMILY,
        fontSize: '0.6875rem',
        fontWeight: 600,
        lineHeight: 1,
        whiteSpace: 'nowrap',
      })}
    >
      {formatMediaType(mediaType)}
    </Box>
  );
}

export function TapeHeaderBadges({
  volumeTag,
  mediaType,
  tape,
}: {
  volumeTag: string;
  mediaType?: string;
  tape?: Tape;
}) {
  const displayMedia = mediaType || tape?.media_type || '';
  return (
    <>
      <VolumeTagBadge prefix="SN:" value={volumeTag} />
      {displayMedia && <MediaGenBadge mediaType={displayMedia} />}
      {tape && <TapeStatusChip status={tape.status} />}
    </>
  );
}

export function TapeCatalogDetails({ tape, actions }: { tape?: Tape; actions?: ReactNode }) {
  const { t } = useI18n();
  if (!tape) return null;

  const poolValue = tape.pool_name
    ? `${tape.pool_name} #${tape.pool_seq}`
    : t('hardware.unassigned');

  return (
    <Stack spacing={1} sx={{ mt: 1.25, minWidth: 0 }}>
      <CapacityBar
        liveBytes={tape.live_bytes}
        usedBytes={tape.used_bytes}
        logicalLiveBytes={tape.logical_live_bytes}
        deadBytes={tape.dead_bytes}
        totalBytes={tape.capacity_bytes}
        segments={tape.segments}
        compact
      />
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        sx={{ minHeight: 26, minWidth: 0 }}
      >
        <Typography
          variant="caption"
          color="text.secondary"
          noWrap
          title={poolValue}
          sx={{ minWidth: 0, flex: 1, fontVariantNumeric: 'tabular-nums' }}
        >
          {t('hardware.poolLabel', { value: poolValue })}
        </Typography>
        {actions && <Box sx={{ flexShrink: 0 }}>{actions}</Box>}
      </Stack>
    </Stack>
  );
}

export function TapeCatalogActions({
  tape,
  allowScan,
  busy,
  onScan,
  onToggleDamaged,
  onDelete,
}: {
  tape?: Tape;
  allowScan: boolean;
  busy: boolean;
  onScan: (tag: string) => void;
  onToggleDamaged: (tape: Tape) => void;
  onDelete: (tag: string) => void;
}) {
  const { t } = useI18n();
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  if (!tape) return null;

  const open = Boolean(anchorEl);
  const closeMenu = () => setAnchorEl(null);
  const isDamaged = tape.status === 'damaged';

  return (
    <>
      <IconButton
        size="small"
        disabled={busy}
        aria-label={t('hardware.moreActions')}
        aria-haspopup="menu"
        aria-expanded={open ? 'true' : undefined}
        onClick={(e) => setAnchorEl(e.currentTarget)}
        sx={(theme) => ({
          p: 0.375,
          borderRadius: '5px',
          border: '1px solid',
          borderColor: getOctopusSurfaces(theme).border,
        })}
      >
        <MoreHorizIcon sx={{ fontSize: 16 }} />
      </IconButton>
      <Menu
        anchorEl={anchorEl}
        open={open}
        onClose={closeMenu}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
        transformOrigin={{ vertical: 'top', horizontal: 'right' }}
        slotProps={{ list: { dense: true, sx: { py: 0.5 } } }}
      >
        {allowScan && (
          <MenuItem
            disabled={busy || tape.location_type === 'offline'}
            sx={COMPACT_MENU_ITEM_SX}
            onClick={() => {
              closeMenu();
              onScan(tape.volume_tag);
            }}
          >
            <ListItemIcon sx={COMPACT_MENU_ICON_SX}>
              <ScannerOutlinedIcon sx={{ fontSize: 16 }} />
            </ListItemIcon>
            <ListItemText primaryTypographyProps={COMPACT_MENU_TEXT_PROPS}>
              {t('hardware.scan')}
            </ListItemText>
          </MenuItem>
        )}
        <MenuItem
          disabled={busy}
          onClick={() => {
            closeMenu();
            onToggleDamaged(tape);
          }}
          sx={(theme) => ({
            ...COMPACT_MENU_ITEM_SX,
            color: accessibleToneColor(theme, isDamaged ? 'success' : 'warning'),
          })}
        >
          <ListItemIcon sx={COMPACT_MENU_ICON_SX}>
            {isDamaged ? (
              <CheckCircleOutlineIcon sx={{ fontSize: 16 }} />
            ) : (
              <WarningAmberOutlinedIcon sx={{ fontSize: 16 }} />
            )}
          </ListItemIcon>
          <ListItemText primaryTypographyProps={COMPACT_MENU_TEXT_PROPS}>
            {isDamaged ? t('hardware.unmarkDamaged') : t('hardware.markDamaged')}
          </ListItemText>
        </MenuItem>
        {tape.location_type === 'offline' && (
          <MenuItem
            disabled={busy}
            onClick={() => {
              closeMenu();
              onDelete(tape.volume_tag);
            }}
            sx={{ ...COMPACT_MENU_ITEM_SX, color: 'error.main' }}
          >
            <ListItemIcon sx={COMPACT_MENU_ICON_SX}>
              <DeleteOutlineIcon sx={{ fontSize: 16 }} />
            </ListItemIcon>
            <ListItemText primaryTypographyProps={COMPACT_MENU_TEXT_PROPS}>
              {t('hardware.deleteTape')}
            </ListItemText>
          </MenuItem>
        )}
      </Menu>
    </>
  );
}
