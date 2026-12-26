import type { ReactNode } from 'react';
import { alpha, keyframes } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import EjectOutlinedIcon from '@mui/icons-material/EjectOutlined';
import type { DriveState, Tape } from '../../api/types';
import { MonoBadge, VolumeTagBadge } from '../../components/MonoBadge';
import { DriveStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../../theme/palette';
import { COMPACT_ACTION_SX } from './hardwareUtils';
import { MediaGenBadge, TapeCatalogDetails, TapeHeaderBadges } from './TapeCatalogControls';

const ledPulse = keyframes`
  0%, 100% { opacity: 1; box-shadow: 0 0 0 0 rgba(56, 189, 248, 0.55); }
  50% { opacity: 0.55; box-shadow: 0 0 0 4px rgba(56, 189, 248, 0); }
`;

interface DriveBayCardProps {
  drive: DriveState;
  loadedTape?: Tape;
  compact?: boolean;
  unloadBusy?: boolean;
  onUnload?: (drive: DriveState) => void;
  catalogActions?: ReactNode;
}

function DriveActivityLed({ busy, loaded }: { busy: boolean; loaded: boolean }) {
  return (
    <Box
      component="span"
      aria-hidden="true"
      sx={(theme) => {
        let color = theme.palette.text.disabled;
        if (busy) {
          color = theme.palette.info.main;
        } else if (loaded) {
          color = theme.palette.success.main;
        }
        return {
          width: 8,
          height: 8,
          borderRadius: '50%',
          flexShrink: 0,
          bgcolor: color,
          ...(busy && {
            animation: `${ledPulse} 1.5s ease-in-out infinite`,
          }),
        };
      }}
    />
  );
}

export function DriveBayCard({
  drive,
  loadedTape,
  compact = false,
  unloadBusy = false,
  onUnload,
  catalogActions,
}: DriveBayCardProps) {
  const { t } = useI18n();

  return (
    <Paper
      variant="outlined"
      sx={(theme) => ({
        height: '100%',
        minWidth: 0,
        p: compact ? 1.5 : 2,
        borderRadius: '8px',
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        gap: 1.25,
        borderColor: drive.busy
          ? alpha(theme.palette.info.main, 0.45)
          : getOctopusSurfaces(theme).border,
      })}
    >
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        flexWrap="wrap"
        useFlexGap
      >
        <Stack
          direction="row"
          spacing={0.875}
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
          sx={{ minWidth: 0 }}
        >
          <DriveActivityLed busy={drive.busy} loaded={drive.loaded} />
          <MonoBadge value={drive.id} tone="primary" />
          <Tooltip title={drive.device}>
            <Typography
              variant="caption"
              color="text.secondary"
              noWrap
              sx={{ fontFamily: MONO_FONT_FAMILY, fontSize: '0.73rem' }}
            >
              {drive.device}
            </Typography>
          </Tooltip>
          {!compact && (
            <Typography
              variant="caption"
              color="text.disabled"
              sx={{ fontFamily: MONO_FONT_FAMILY, fontVariantNumeric: 'tabular-nums' }}
            >
              {t('hardware.elementAddr', { address: drive.changer_address })}
            </Typography>
          )}
          {drive.supported_media.map((m) => (
            <MediaGenBadge key={m} mediaType={m} />
          ))}
        </Stack>
        <DriveStatusChip busy={drive.busy} sx={{ flexShrink: 0 }} />
      </Stack>

      {drive.loaded ? (
        <Box
          sx={(theme) => ({
            p: compact ? 1.125 : 1.375,
            borderRadius: '6px',
            border: '1px solid',
            borderColor: getOctopusSurfaces(theme).border,
            bgcolor: getOctopusSurfaces(theme).elevated,
          })}
        >
          <Stack
            direction="row"
            justifyContent="space-between"
            alignItems="center"
            spacing={1}
            flexWrap="wrap"
            useFlexGap
          >
            <Stack
              direction="row"
              spacing={0.75}
              alignItems="center"
              flexWrap="wrap"
              useFlexGap
              sx={{ minWidth: 0 }}
            >
              {compact ? (
                <VolumeTagBadge value={drive.volume_tag} />
              ) : (
                <TapeHeaderBadges
                  volumeTag={drive.volume_tag}
                  mediaType={loadedTape?.media_type}
                  tape={loadedTape}
                />
              )}
              {drive.source_slot > 0 && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}
                >
                  {t('hardware.fromSlot', { slot: drive.source_slot })}
                </Typography>
              )}
              {drive.task_id && <MonoBadge value={drive.task_id.slice(0, 8)} tone="info" />}
            </Stack>

            {onUnload && (
              <Button
                size="small"
                variant="outlined"
                disabled={unloadBusy}
                sx={COMPACT_ACTION_SX}
                startIcon={<EjectOutlinedIcon sx={{ fontSize: 15 }} />}
                onClick={() => onUnload(drive)}
              >
                {t('hardware.unload')}
              </Button>
            )}
          </Stack>

          {!compact && <TapeCatalogDetails tape={loadedTape} actions={catalogActions} />}
        </Box>
      ) : (
        <Box
          sx={(theme) => ({
            flex: 1,
            px: 1.5,
            py: compact ? 1 : 1.25,
            borderRadius: '6px',
            border: '1px dashed',
            borderColor: getOctopusSurfaces(theme).borderStrong,
            bgcolor: getOctopusSurfaces(theme).recessed,
            display: 'flex',
            alignItems: 'center',
            justifyContent: compact ? 'flex-start' : 'center',
          })}
        >
          <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
            {t('overview.driveEmpty')}
          </Typography>
        </Box>
      )}
    </Paper>
  );
}
