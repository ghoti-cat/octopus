import { useCallback, useMemo, useState, type MouseEvent } from 'react';
import { alpha, type Theme } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import IconButton from '@mui/material/IconButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CheckCircleOutlineIcon from '@mui/icons-material/CheckCircleOutline';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import EjectOutlinedIcon from '@mui/icons-material/EjectOutlined';
import InputOutlinedIcon from '@mui/icons-material/InputOutlined';
import MoreHorizIcon from '@mui/icons-material/MoreHoriz';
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

const COMPACT_ACTION_SX = {
  px: 1,
  py: 0.25,
  minWidth: 0,
  fontSize: '0.75rem',
  lineHeight: 1.5,
  whiteSpace: 'nowrap',
} as const;

function compatibleDrivesForSlot(drives: DriveState[], slot: SlotState): DriveState[] {
  const media = slot.media_type.trim().toUpperCase();
  return drives.filter((drv) => {
    if (drv.supported_media.length === 0 || !media) return true;
    return drv.supported_media.some((m) => m.trim().toUpperCase() === media);
  });
}

function TapeHeaderBadges({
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
      <MonoBadge prefix="SN:" value={volumeTag} />
      {displayMedia && (
        <Chip size="small" variant="outlined" label={formatMediaType(displayMedia)} />
      )}
      {tape && <TapeStatusChip status={tape.status} />}
    </>
  );
}

function TapeCatalogDetails({ tape }: { tape?: Tape }) {
  const { t } = useI18n();
  if (!tape) return null;

  return (
    <Stack spacing={0.75} sx={{ mt: 1.25 }}>
      <Typography variant="caption" color="text.secondary" noWrap>
        {t('hardware.col.pool')}:{' '}
        {tape.pool_name ? `${tape.pool_name} #${tape.pool_seq}` : t('hardware.unassigned')}
      </Typography>
      <CapacityBar
        liveBytes={tape.live_bytes}
        usedBytes={tape.used_bytes}
        logicalLiveBytes={tape.logical_live_bytes}
        deadBytes={tape.dead_bytes}
        totalBytes={tape.capacity_bytes}
        segments={tape.segments}
        compact
      />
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
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  if (!tape) return null;

  const open = Boolean(anchorEl);
  const closeMenu = () => setAnchorEl(null);
  const isDamaged = tape.status === 'damaged';

  return (
    <>
      <IconButton
        size="small"
        aria-label={t('hardware.moreActions')}
        aria-haspopup="menu"
        aria-expanded={open ? 'true' : undefined}
        onClick={(e) => setAnchorEl(e.currentTarget)}
        sx={{ p: 0.5 }}
      >
        <MoreHorizIcon fontSize="small" />
      </IconButton>
      <Menu
        anchorEl={anchorEl}
        open={open}
        onClose={closeMenu}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
        transformOrigin={{ vertical: 'top', horizontal: 'right' }}
      >
        {allowScan && (
          <MenuItem
            disabled={tape.location_type === 'offline'}
            onClick={() => {
              closeMenu();
              onScan(tape.volume_tag);
            }}
          >
            <ListItemIcon>
              <ScannerOutlinedIcon fontSize="small" />
            </ListItemIcon>
            <ListItemText>{t('hardware.scan')}</ListItemText>
          </MenuItem>
        )}
        <MenuItem
          onClick={() => {
            closeMenu();
            onToggleDamaged(tape);
          }}
          sx={{ color: isDamaged ? 'success.main' : 'warning.main' }}
        >
          <ListItemIcon sx={{ color: 'inherit' }}>
            {isDamaged ? (
              <CheckCircleOutlineIcon fontSize="small" />
            ) : (
              <ReportProblemOutlinedIcon fontSize="small" />
            )}
          </ListItemIcon>
          <ListItemText>
            {isDamaged ? t('hardware.unmarkDamaged') : t('hardware.markDamaged')}
          </ListItemText>
        </MenuItem>
        {!tape.available && (
          <MenuItem
            onClick={() => {
              closeMenu();
              onDelete(tape.volume_tag);
            }}
            sx={{ color: 'error.main' }}
          >
            <ListItemIcon sx={{ color: 'inherit' }}>
              <DeleteOutlineIcon fontSize="small" />
            </ListItemIcon>
            <ListItemText>{t('hardware.deleteTape')}</ListItemText>
          </MenuItem>
        )}
      </Menu>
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

function slotCardBg(theme: Theme, slot: SlotState): string {
  if (!slot.full) {
    return theme.palette.mode === 'light' ? '#F8FAFC' : alpha(theme.palette.common.white, 0.03);
  }
  if (slot.unsupported) {
    return alpha(theme.palette.warning.main, 0.08);
  }
  return theme.palette.background.paper;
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

  const renderSlotHeaderBadge = () => {
    if (!slot.full) {
      return null;
    }
    if (slot.unsupported) {
      return slot.volume_tag ? (
        <MonoBadge prefix="SN:" value={slot.volume_tag} tone="warning" />
      ) : null;
    }
    return <TapeHeaderBadges volumeTag={slot.volume_tag} mediaType={slot.media_type} tape={tape} />;
  };

  const renderSlotBody = () => {
    if (!slot.full) {
      return (
        <Box sx={{ flex: 1, display: 'flex', alignItems: 'center' }}>
          <Typography variant="body2" color="text.disabled">
            {t('hardware.slotEmpty')}
          </Typography>
        </Box>
      );
    }
    if (slot.unsupported) {
      return (
        <Box sx={{ flex: 1, display: 'flex', alignItems: 'center', mt: 1 }}>
          <Chip
            size="small"
            color="warning"
            icon={<ReportProblemOutlinedIcon />}
            label={unsupportedLabel()}
          />
        </Box>
      );
    }
    return <TapeCatalogDetails tape={tape} />;
  };

  return (
    <Box
      sx={(theme) => ({
        height: '100%',
        minHeight: 136,
        p: 1.75,
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        border: 1,
        borderStyle: slot.full ? 'solid' : 'dashed',
        borderRadius: 2,
        borderColor: slot.unsupported ? 'warning.main' : 'divider',
        bgcolor: slotCardBg(theme, slot),
      })}
    >
      <Stack
        direction="row"
        justifyContent="space-between"
        alignItems="center"
        spacing={1}
        sx={{ minHeight: 30 }}
        flexWrap="wrap"
        useFlexGap
      >
        <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
          <Typography
            variant="body2"
            sx={{ fontWeight: 700, fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}
          >
            {t('hardware.slotNumber', { slot: slot.address })}
          </Typography>
          {slot.import_export && (
            <Chip size="small" variant="outlined" label={t('hardware.slotIE')} />
          )}
          {renderSlotHeaderBadge()}
        </Stack>

        {slot.full && !slot.unsupported && (
          <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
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

      {renderSlotBody()}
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
        task.type === 'sync_hardware' ||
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
      const { task } = await api.syncHardware();
      trackTask(task, hw?.changer_device || t('taskType.sync_hardware'));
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
      const label = drive.volume_tag ? `${drive.volume_tag} · ${drive.id}` : drive.id;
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
                  gridAutoRows: '1fr',
                }}
              >
                {hw.drives.map((drv) => {
                  const loadedTape = drv.loaded ? tapeByTag.get(drv.volume_tag) : undefined;
                  return (
                    <Box
                      key={drv.id}
                      sx={{
                        height: '100%',
                        minHeight: 168,
                        p: 2,
                        border: 1,
                        borderColor: 'divider',
                        borderRadius: 2,
                        display: 'flex',
                        flexDirection: 'column',
                        justifyContent: 'space-between',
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
                            <Stack
                              direction="row"
                              spacing={0.75}
                              alignItems="center"
                              flexWrap="wrap"
                              useFlexGap
                            >
                              <TapeHeaderBadges
                                volumeTag={drv.volume_tag}
                                mediaType={loadedTape?.media_type}
                                tape={loadedTape}
                              />
                            </Stack>
                            <Stack
                              direction="row"
                              spacing={0.5}
                              alignItems="center"
                              flexWrap="wrap"
                              useFlexGap
                            >
                              <Button
                                size="small"
                                variant="outlined"
                                sx={COMPACT_ACTION_SX}
                                startIcon={<EjectOutlinedIcon sx={{ fontSize: 15 }} />}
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
                          <TapeCatalogDetails tape={loadedTape} />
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
              <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 1.5 }}>
                <Typography variant="subtitle1">{t('hardware.slotsTitle')}</Typography>
                <Chip size="small" variant="outlined" label={hw.slots.length} />
              </Stack>
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.5,
                  gridTemplateColumns: { xs: '1fr', lg: 'repeat(2, 1fr)' },
                  gridAutoRows: '1fr',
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
                <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 1.5 }}>
                  <Typography variant="subtitle1">{t('hardware.offlineTapesTitle')}</Typography>
                  <Chip size="small" variant="outlined" label={offlineTapes.length} />
                </Stack>
                <Box
                  sx={{
                    display: 'grid',
                    gap: 1.5,
                    gridTemplateColumns: { xs: '1fr', lg: 'repeat(2, 1fr)' },
                    gridAutoRows: '1fr',
                  }}
                >
                  {offlineTapes.map((tape) => (
                    <Box
                      key={tape.volume_tag}
                      sx={{
                        height: '100%',
                        minHeight: 132,
                        p: 1.75,
                        border: 1,
                        borderColor: 'divider',
                        borderRadius: 2,
                        display: 'flex',
                        flexDirection: 'column',
                        justifyContent: 'space-between',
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
                        <Stack
                          direction="row"
                          spacing={0.75}
                          alignItems="center"
                          flexWrap="wrap"
                          useFlexGap
                        >
                          <TapeHeaderBadges
                            volumeTag={tape.volume_tag}
                            mediaType={tape.media_type}
                            tape={tape}
                          />
                        </Stack>
                        <Stack
                          direction="row"
                          spacing={0.5}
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
                      <TapeCatalogDetails tape={tape} />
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
