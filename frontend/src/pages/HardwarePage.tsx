import { useCallback, useMemo, useState, type MouseEvent } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import EjectOutlinedIcon from '@mui/icons-material/EjectOutlined';
import InputOutlinedIcon from '@mui/icons-material/InputOutlined';
import ReportProblemOutlinedIcon from '@mui/icons-material/ReportProblemOutlined';
import ScannerOutlinedIcon from '@mui/icons-material/ScannerOutlined';
import SyncIcon from '@mui/icons-material/Sync';
import { api } from '../api/client';
import type { DriveState, SlotState, Tape, Task } from '../api/types';
import { CapacityBar } from '../components/CapacityBar';
import { ConfirmImpactDialog } from '../components/ConfirmImpactDialog';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { TapeStatusChip } from '../components/StatusChip';
import { useI18n } from '../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../tasks/context';
import { errorMessage } from '../utils/format';
import { formatMediaType } from '../utils/labels';
import { usePollingQuery } from '../utils/usePollingQuery';

function compatibleDrivesForSlot(drives: DriveState[], slot: SlotState): DriveState[] {
  const media = slot.media_type.trim().toUpperCase();
  return drives.filter((drv) => {
    if (drv.supported_media.length === 0 || !media) return true;
    return drv.supported_media.some((m) => m.trim().toUpperCase() === media);
  });
}

function TapeCatalogDetails({ tape, mediaType }: { tape?: Tape; mediaType: string }) {
  const { t } = useI18n();
  const displayMedia = mediaType || tape?.media_type || '';

  return (
    <Stack spacing={1} sx={{ mt: 1.25 }}>
      <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
        {displayMedia && (
          <Chip size="small" variant="outlined" label={formatMediaType(displayMedia)} />
        )}
        {tape && <TapeStatusChip status={tape.status} />}
        {tape && (
          <Typography variant="caption" color="text.secondary">
            {t('hardware.col.pool')}:{' '}
            {tape.pool_name ? `${tape.pool_name} (#${tape.pool_seq})` : t('hardware.unassigned')}
          </Typography>
        )}
      </Stack>
      {tape && (
        <CapacityBar
          liveBytes={tape.live_bytes}
          usedBytes={tape.used_bytes}
          totalBytes={tape.capacity_bytes}
          compact
        />
      )}
    </Stack>
  );
}

function TapeCatalogActions({
  tape,
  allowScan,
  onScan,
  onToggleDamaged,
  onDelete,
}: {
  tape?: Tape;
  allowScan: boolean;
  onScan: (tag: string) => void;
  onToggleDamaged: (tape: Tape) => void;
  onDelete: (tag: string) => void;
}) {
  const { t } = useI18n();
  if (!tape) return null;

  return (
    <>
      {allowScan && (
        <Button
          size="small"
          variant="outlined"
          startIcon={<ScannerOutlinedIcon fontSize="small" />}
          disabled={tape.location_type === 'offline'}
          onClick={() => onScan(tape.volume_tag)}
        >
          {t('hardware.scan')}
        </Button>
      )}
      <Button
        size="small"
        color={tape.status === 'damaged' ? 'success' : 'warning'}
        variant="outlined"
        onClick={() => onToggleDamaged(tape)}
      >
        {tape.status === 'damaged' ? t('hardware.unmarkDamaged') : t('hardware.markDamaged')}
      </Button>
      {!tape.available && (
        <Button
          size="small"
          color="error"
          variant="outlined"
          startIcon={<DeleteOutlineIcon fontSize="small" />}
          onClick={() => onDelete(tape.volume_tag)}
        >
          {t('hardware.deleteTape')}
        </Button>
      )}
    </>
  );
}

function LoadSlotButton({
  slot,
  drives,
  onLoad,
}: {
  slot: SlotState;
  drives: DriveState[];
  onLoad: (drive: DriveState, slot: SlotState) => void;
}) {
  const { t } = useI18n();
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const compatible = useMemo(() => compatibleDrivesForSlot(drives, slot), [drives, slot]);

  if (compatible.length === 0) {
    return (
      <Tooltip title={t('hardware.noCompatibleDrive')}>
        <span>
          <Button size="small" variant="contained" startIcon={<InputOutlinedIcon />} disabled>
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
        startIcon={<InputOutlinedIcon fontSize="small" />}
        onClick={handleClick}
      >
        {t('hardware.load')}
      </Button>
      <Menu anchorEl={anchorEl} open={Boolean(anchorEl)} onClose={() => setAnchorEl(null)}>
        {compatible.map((drv) => (
          <MenuItem
            key={drv.id}
            onClick={() => {
              setAnchorEl(null);
              onLoad(drv, slot);
            }}
          >
            {t('hardware.loadIntoDrive', { drive: drv.id })}
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}

function SlotCard({
  slot,
  tape,
  drives,
  onLoad,
  onScan,
  onToggleDamaged,
  onDelete,
}: {
  slot: SlotState;
  tape?: Tape;
  drives: DriveState[];
  onLoad: (drive: DriveState, slot: SlotState) => void;
  onScan: (tag: string) => void;
  onToggleDamaged: (tape: Tape) => void;
  onDelete: (tag: string) => void;
}) {
  const { t } = useI18n();

  const unsupportedLabel = () => {
    if (slot.reason === 'unlabeled_media') return t('hardware.unsupportedUnlabeled');
    if (slot.reason === 'cleaning_cartridge') return t('hardware.unsupportedCleaning');
    return t('hardware.unsupportedGeneric');
  };

  const renderSlotIdentity = () => {
    if (!slot.full) {
      return (
        <Typography variant="body2" color="text.secondary">
          {t('hardware.slotEmpty')}
        </Typography>
      );
    }
    if (slot.unsupported) {
      return slot.volume_tag ? <MonoBadge value={slot.volume_tag} tone="warning" /> : null;
    }
    return <MonoBadge value={slot.volume_tag} copyable />;
  };

  return (
    <Box
      sx={{
        p: 1.5,
        border: 1,
        borderRadius: 1.5,
        borderColor: slot.unsupported ? 'warning.main' : 'divider',
        bgcolor: slot.unsupported ? 'action.selected' : 'background.paper',
      }}
    >
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        flexWrap="wrap"
        useFlexGap
      >
        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          <Typography variant="body2" sx={{ fontWeight: 700, minWidth: 56 }}>
            {t('hardware.slotNumber', { slot: slot.address })}
          </Typography>
          {slot.import_export && (
            <Chip size="small" variant="outlined" label={t('hardware.slotIE')} />
          )}
          {renderSlotIdentity()}
        </Stack>

        {slot.full && !slot.unsupported && (
          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
            <LoadSlotButton slot={slot} drives={drives} onLoad={onLoad} />
            <TapeCatalogActions
              tape={tape}
              allowScan
              onScan={onScan}
              onToggleDamaged={onToggleDamaged}
              onDelete={onDelete}
            />
          </Stack>
        )}
      </Stack>

      {slot.full && slot.unsupported && (
        <Box sx={{ mt: 1 }}>
          <Chip
            size="small"
            color="warning"
            icon={<ReportProblemOutlinedIcon />}
            label={unsupportedLabel()}
          />
        </Box>
      )}

      {slot.full && !slot.unsupported && (
        <TapeCatalogDetails tape={tape} mediaType={slot.media_type} />
      )}
    </Box>
  );
}

export function HardwarePage() {
  const { t } = useI18n();
  const { trackTask } = useTaskTracker();
  const [syncing, setSyncing] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [deletingTag, setDeletingTag] = useState<string | null>(null);

  const fetchHardware = useCallback((signal: AbortSignal) => api.getHardware(signal), []);
  const {
    data: hw,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchHardware, 4000);
  const error = actionError ?? pollError;

  const handleTaskFinished = useCallback(
    (task: Task) => {
      if (
        task.type === 'load_tape' ||
        task.type === 'unload_tape' ||
        task.type === 'scan_tape' ||
        task.type === 'archive' ||
        task.type === 'reorganize_pool'
      ) {
        reload();
      }
    },
    [reload],
  );
  useOnTaskFinished(handleTaskFinished);

  const tapeByTag = useMemo(() => {
    const map = new Map<string, Tape>();
    for (const tp of hw?.tapes ?? []) {
      map.set(tp.volume_tag, tp);
    }
    return map;
  }, [hw?.tapes]);

  const offlineTapes = useMemo(
    () => (hw?.tapes ?? []).filter((tp) => tp.location_type === 'offline'),
    [hw?.tapes],
  );

  const handleSync = async () => {
    setSyncing(true);
    setActionError(null);
    try {
      await api.syncHardware();
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    } finally {
      setSyncing(false);
    }
  };

  const handleLoad = async (drive: DriveState, slot: SlotState) => {
    setActionError(null);
    try {
      const { task } = await api.loadDrive(drive.id, slot.address);
      trackTask(task, `${slot.volume_tag} → ${drive.id}`);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const handleUnload = async (drive: DriveState) => {
    setActionError(null);
    try {
      const { task } = await api.unloadDrive(drive.id);
      const label = drive.volume_tag ? `${drive.volume_tag} (${drive.id})` : drive.id;
      trackTask(task, label);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const handleScan = async (volumeTag: string) => {
    setActionError(null);
    try {
      const { task } = await api.scanTape(volumeTag);
      trackTask(task, volumeTag);
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const handleToggleDamaged = async (tape: Tape) => {
    let nextStatus: 'blank' | 'writable' | 'damaged' = 'damaged';
    if (tape.status === 'damaged') {
      nextStatus = tape.used_bytes > 0 ? 'writable' : 'blank';
    }
    try {
      await api.updateTapeStatus(tape.volume_tag, nextStatus);
      reload();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    }
  };

  const loadDeleteImpact = useCallback(
    () => api.getTapeDeleteImpact(deletingTag ?? ''),
    [deletingTag],
  );

  const confirmDeleteTape = useCallback(
    async (confirmFlag: boolean) => {
      if (!deletingTag) return;
      await api.deleteTape(deletingTag, confirmFlag);
      reload();
    },
    [deletingTag, reload],
  );

  return (
    <Box>
      <PageHeader
        title={t('hardware.title')}
        subtitle={t('hardware.subtitle')}
        actions={
          <Button
            variant="contained"
            startIcon={<SyncIcon />}
            onClick={() => void handleSync()}
            disabled={syncing || loading}
          >
            {t('hardware.syncButton')}
          </Button>
        }
      />

      <FeedbackAlert
        error={error}
        onClearError={() => {
          setActionError(null);
          clearError();
        }}
      />

      {hw && (
        <Stack spacing={3}>
          <Stack direction="row" spacing={1.5} flexWrap="wrap" useFlexGap>
            <Chip label={`${t('hardware.driver')}: ${hw.driver}`} variant="outlined" />
            <Chip label={`${t('hardware.changer')}: ${hw.changer_device}`} variant="outlined" />
          </Stack>

          <Card>
            <CardContent>
              <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
                {t('hardware.drivesTitle')}
              </Typography>
              <Box
                sx={{
                  display: 'grid',
                  gap: 2,
                  gridTemplateColumns: { xs: '1fr', md: 'repeat(2, 1fr)' },
                }}
              >
                {hw.drives.map((drv) => {
                  const loadedTape = drv.loaded ? tapeByTag.get(drv.volume_tag) : undefined;
                  return (
                    <Box
                      key={drv.id}
                      sx={{ p: 2, border: 1, borderColor: 'divider', borderRadius: 1.5 }}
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
                          spacing={1}
                          alignItems="center"
                          flexWrap="wrap"
                          useFlexGap
                        >
                          <MonoBadge value={drv.id} tone="primary" />
                          <Typography variant="caption" color="text.secondary">
                            {drv.device}
                          </Typography>
                          {drv.supported_media.map((m) => (
                            <Chip
                              key={m}
                              size="small"
                              variant="outlined"
                              label={formatMediaType(m)}
                            />
                          ))}
                        </Stack>
                        <Chip
                          size="small"
                          color={drv.busy ? 'info' : 'default'}
                          label={drv.busy ? t('overview.driveBusy') : t('overview.driveIdle')}
                        />
                      </Stack>

                      {drv.loaded ? (
                        <Box sx={{ mt: 1.5, pt: 1.5, borderTop: 1, borderColor: 'divider' }}>
                          <Stack
                            direction="row"
                            justifyContent="space-between"
                            alignItems="center"
                            spacing={1}
                            flexWrap="wrap"
                            useFlexGap
                          >
                            <Stack direction="row" spacing={1} alignItems="center">
                              <MonoBadge value={drv.volume_tag} copyable />
                              <Typography variant="caption" color="text.secondary">
                                {t('hardware.slotNumber', { slot: drv.source_slot })}
                              </Typography>
                            </Stack>
                            <Stack
                              direction="row"
                              spacing={0.75}
                              alignItems="center"
                              flexWrap="wrap"
                              useFlexGap
                            >
                              <Button
                                size="small"
                                variant="outlined"
                                startIcon={<EjectOutlinedIcon fontSize="small" />}
                                onClick={() => void handleUnload(drv)}
                              >
                                {t('hardware.unload')}
                              </Button>
                              <TapeCatalogActions
                                tape={loadedTape}
                                allowScan
                                onScan={(tag) => void handleScan(tag)}
                                onToggleDamaged={(tp) => void handleToggleDamaged(tp)}
                                onDelete={setDeletingTag}
                              />
                            </Stack>
                          </Stack>
                          <TapeCatalogDetails
                            tape={loadedTape}
                            mediaType={loadedTape?.media_type ?? ''}
                          />
                        </Box>
                      ) : (
                        <Typography variant="body2" color="text.secondary" sx={{ mt: 1.5 }}>
                          {t('overview.driveEmpty')}
                        </Typography>
                      )}
                    </Box>
                  );
                })}
              </Box>
            </CardContent>
          </Card>

          <Card>
            <CardContent>
              <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
                {t('hardware.slotsTitle')} ({hw.slots.length})
              </Typography>
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.5,
                  gridTemplateColumns: { xs: '1fr', lg: 'repeat(2, 1fr)' },
                }}
              >
                {hw.slots.map((slot) => (
                  <SlotCard
                    key={slot.address}
                    slot={slot}
                    tape={slot.volume_tag ? tapeByTag.get(slot.volume_tag) : undefined}
                    drives={hw.drives}
                    onLoad={(drv, sl) => void handleLoad(drv, sl)}
                    onScan={(tag) => void handleScan(tag)}
                    onToggleDamaged={(tp) => void handleToggleDamaged(tp)}
                    onDelete={setDeletingTag}
                  />
                ))}
              </Box>
            </CardContent>
          </Card>

          {offlineTapes.length > 0 && (
            <Card>
              <CardContent>
                <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
                  {t('hardware.offlineTapesTitle')} ({offlineTapes.length})
                </Typography>
                <Box
                  sx={{
                    display: 'grid',
                    gap: 1.5,
                    gridTemplateColumns: { xs: '1fr', lg: 'repeat(2, 1fr)' },
                  }}
                >
                  {offlineTapes.map((tape) => (
                    <Box
                      key={tape.volume_tag}
                      sx={{ p: 1.5, border: 1, borderColor: 'divider', borderRadius: 1.5 }}
                    >
                      <Stack
                        direction="row"
                        justifyContent="space-between"
                        alignItems="center"
                        spacing={1}
                        flexWrap="wrap"
                        useFlexGap
                      >
                        <MonoBadge value={tape.volume_tag} copyable />
                        <Stack
                          direction="row"
                          spacing={0.75}
                          alignItems="center"
                          flexWrap="wrap"
                          useFlexGap
                        >
                          <TapeCatalogActions
                            tape={tape}
                            allowScan={false}
                            onScan={(tag) => void handleScan(tag)}
                            onToggleDamaged={(tp) => void handleToggleDamaged(tp)}
                            onDelete={setDeletingTag}
                          />
                        </Stack>
                      </Stack>
                      <TapeCatalogDetails tape={tape} mediaType={tape.media_type} />
                    </Box>
                  ))}
                </Box>
              </CardContent>
            </Card>
          )}
        </Stack>
      )}

      <ConfirmImpactDialog
        open={Boolean(deletingTag)}
        volumeTag={deletingTag ?? ''}
        mode="delete"
        loadImpact={loadDeleteImpact}
        onConfirm={confirmDeleteTape}
        onClose={() => setDeletingTag(null)}
      />
    </Box>
  );
}
