import { useMemo, useState, type MouseEvent } from 'react';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import InputOutlinedIcon from '@mui/icons-material/InputOutlined';
import WarningAmberOutlinedIcon from '@mui/icons-material/WarningAmberOutlined';
import type { DriveState, SlotState, Tape } from '../../api/types';
import { VolumeTagBadge } from '../../components/MonoBadge';
import { StatusPill } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../../theme/palette';
import { COMPACT_ACTION_SX, compatibleDrivesForSlot } from './hardwareUtils';
import { TapeCatalogActions, TapeCatalogDetails, TapeHeaderBadges } from './TapeCatalogControls';

interface SlotBayCardProps {
  slot: SlotState;
  tape?: Tape;
  drives: DriveState[];
  loadBusy: boolean;
  tapeBusy: boolean;
  onLoad: (drive: DriveState, slot: SlotState) => void;
  onScan: (tag: string) => void;
  onToggleDamaged: (tape: Tape) => void;
  onDelete: (tag: string) => void;
}

function LoadSlotButton({
  slot,
  drives,
  busy,
  onLoad,
}: {
  slot: SlotState;
  drives: DriveState[];
  busy: boolean;
  onLoad: (drive: DriveState, slot: SlotState) => void;
}) {
  const { t } = useI18n();
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const compatible = useMemo(() => compatibleDrivesForSlot(drives, slot), [drives, slot]);

  const driveStatusLabel = (drv: DriveState): string => {
    if (drv.busy) return t('overview.driveBusy');
    if (drv.loaded) return t('hardware.driveLoaded', { tag: drv.volume_tag });
    return t('overview.driveIdle');
  };

  if (compatible.length === 0) {
    return (
      <Tooltip title={t('hardware.noCompatibleDrive')}>
        <span tabIndex={0}>
          <Button
            size="small"
            variant="contained"
            sx={COMPACT_ACTION_SX}
            startIcon={<InputOutlinedIcon sx={{ fontSize: 15 }} />}
            disabled
          >
            {t('hardware.load')}
          </Button>
        </span>
      </Tooltip>
    );
  }

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    if (compatible.length === 1 && compatible[0]) {
      onLoad(compatible[0], slot);
      return;
    }
    setAnchorEl(event.currentTarget);
  };

  return (
    <>
      <Button
        size="small"
        variant="contained"
        disabled={busy}
        sx={COMPACT_ACTION_SX}
        startIcon={<InputOutlinedIcon sx={{ fontSize: 15 }} />}
        onClick={handleClick}
      >
        {t('hardware.load')}
      </Button>
      <Menu anchorEl={anchorEl} open={Boolean(anchorEl)} onClose={() => setAnchorEl(null)}>
        {compatible.map((drv) => (
          <MenuItem
            key={drv.id}
            disabled={busy}
            onClick={() => {
              setAnchorEl(null);
              onLoad(drv, slot);
            }}
          >
            {t('hardware.loadIntoDriveStatus', {
              drive: drv.id,
              status: driveStatusLabel(drv),
            })}
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}

export function SlotBayCard({
  slot,
  tape,
  drives,
  loadBusy,
  tapeBusy,
  onLoad,
  onScan,
  onToggleDamaged,
  onDelete,
}: SlotBayCardProps) {
  const { t } = useI18n();

  const unsupportedLabel = () => {
    if (slot.reason === 'unlabeled_media') return t('hardware.unsupportedUnlabeled');
    if (slot.reason === 'cleaning_cartridge') return t('hardware.unsupportedCleaning');
    return t('hardware.unsupportedGeneric');
  };

  const renderSlotHeaderBadge = () => {
    if (!slot.full) {
      return <StatusPill tone="neutral" dot={false} label={t('hardware.slotEmpty')} />;
    }
    if (slot.unsupported) {
      return (
        <>
          {slot.volume_tag && (
            <VolumeTagBadge
              prefix="SN:"
              value={slot.volume_tag}
              tone="warning"
              cleaning={slot.reason === 'cleaning_cartridge'}
            />
          )}
          <StatusPill
            tone="warning"
            icon={<WarningAmberOutlinedIcon sx={{ fontSize: 13 }} />}
            label={unsupportedLabel()}
          />
        </>
      );
    }
    return <TapeHeaderBadges volumeTag={slot.volume_tag} mediaType={slot.media_type} tape={tape} />;
  };

  return (
    <Paper
      variant="outlined"
      sx={(theme) => {
        const surfaces = getOctopusSurfaces(theme);
        const isDark = theme.palette.mode === 'dark';
        let bgcolor = surfaces.paper;
        let borderColor = surfaces.border;
        if (!slot.full) {
          bgcolor = surfaces.recessed;
          borderColor = surfaces.borderStrong;
        } else if (slot.unsupported) {
          bgcolor = alpha(theme.palette.warning.main, isDark ? 0.08 : 0.05);
          borderColor = alpha(theme.palette.warning.main, 0.45);
        }

        return {
          position: 'relative',
          overflow: 'hidden',
          minWidth: 0,
          p: slot.full ? 1.5 : 1.25,
          display: 'flex',
          flexDirection: 'column',
          justifyContent: slot.full ? 'space-between' : 'center',
          borderStyle: slot.full ? 'solid' : 'dashed',
          borderRadius: '8px',
          borderColor,
          bgcolor,
          ...(slot.unsupported && {
            '&::before': {
              content: '""',
              position: 'absolute',
              top: 0,
              left: 0,
              right: 0,
              height: 3,
              backgroundImage: `repeating-linear-gradient(-45deg, ${alpha(
                theme.palette.warning.main,
                0.7,
              )} 0px, ${alpha(theme.palette.warning.main, 0.7)} 4px, transparent 4px, transparent 8px)`,
            },
          }),
        };
      }}
    >
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        sx={{ minHeight: 26 }}
        flexWrap="wrap"
        useFlexGap
      >
        <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
          <Typography
            variant="body2"
            color={slot.full ? 'text.primary' : 'text.secondary'}
            sx={{
              fontFamily: MONO_FONT_FAMILY,
              fontWeight: 700,
              fontSize: '0.78rem',
              fontVariantNumeric: 'tabular-nums',
              whiteSpace: 'nowrap',
            }}
          >
            {t('hardware.slotNumber', { slot: slot.address })}
          </Typography>
          {slot.import_export && (
            <Box
              component="span"
              sx={(theme) => ({
                px: 0.65,
                py: 0.15,
                borderRadius: '4px',
                border: '1px solid',
                borderColor: getOctopusSurfaces(theme).borderStrong,
                fontSize: '0.68rem',
                fontWeight: 600,
                color: 'text.secondary',
                whiteSpace: 'nowrap',
              })}
            >
              {t('hardware.slotIE')}
            </Box>
          )}
          {renderSlotHeaderBadge()}
        </Stack>

        {slot.full && !slot.unsupported && (
          <LoadSlotButton slot={slot} drives={drives} busy={loadBusy} onLoad={onLoad} />
        )}
      </Stack>

      {slot.full && !slot.unsupported && (
        <TapeCatalogDetails
          tape={tape}
          actions={
            <TapeCatalogActions
              tape={tape}
              allowScan
              busy={tapeBusy}
              onScan={onScan}
              onToggleDamaged={onToggleDamaged}
              onDelete={onDelete}
            />
          }
        />
      )}
    </Paper>
  );
}
