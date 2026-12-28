import { useCallback, useMemo, useState } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Stack from '@mui/material/Stack';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import Typography from '@mui/material/Typography';
import SyncIcon from '@mui/icons-material/Sync';
import { api } from '../../api/client';
import type {
  DriveState,
  HardwareResponse,
  SlotState,
  Tape,
  TapeStatus,
  Task,
} from '../../api/types';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { ConfirmImpactDialog } from '../../components/ConfirmImpactDialog';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../../components/FeedbackAlert';
import { MonoBadge } from '../../components/MonoBadge';
import { PageHeader } from '../../components/PageHeader';
import { SearchTextField } from '../../components/SearchTextField';
import { SectionCard } from '../../components/SectionCard';
import { useI18n } from '../../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import { accessibleToneColor, getOctopusSurfaces } from '../../theme/palette';
import { errorMessage } from '../../utils/format';
import { usePollingQuery } from '../../utils/usePollingQuery';
import { DriveBayCard } from './DriveBayCard';
import {
  filterSlots,
  restoredStatusAfterDamaged,
  summarizeHardware,
  type HardwareSummary,
  type SlotStatusFilter,
} from './hardwareUtils';
import { OfflineTapeCard } from './OfflineTapeCard';
import { SlotBayCard } from './SlotBayCard';
import { TapeCatalogActions } from './TapeCatalogControls';

function LibraryChassisHeader({ hw, summary }: { hw: HardwareResponse; summary: HardwareSummary }) {
  const { t } = useI18n();

  const metrics = [
    {
      label: t('hardware.chassis.drives'),
      value: `${summary.busyDrives} / ${summary.totalDrives}`,
      detail: t('hardware.chassis.drivesSummary', {
        busy: summary.busyDrives,
        loaded: summary.loadedDrives,
        total: summary.totalDrives,
      }),
      warn: false,
    },
    {
      label: t('hardware.chassis.slots'),
      value: `${summary.occupiedSlots} / ${summary.totalSlots}`,
      detail: t('hardware.chassis.slotsSummary', {
        occupied: summary.occupiedSlots,
        empty: summary.emptySlots,
      }),
      warn: false,
    },
    {
      label: t('hardware.chassis.mailslots'),
      value: String(summary.ieSlots),
      detail: t('hardware.chassis.mailslotsDetail'),
      warn: false,
    },
    {
      label: t('hardware.chassis.unsupported'),
      value: String(summary.unsupportedSlots),
      detail: t('hardware.chassis.unsupportedDetail'),
      warn: summary.unsupportedSlots > 0,
    },
  ];

  return (
    <Card sx={{ overflow: 'hidden' }}>
      <Box
        sx={(theme) => ({
          px: 2,
          py: 1.125,
          borderBottom: 1,
          borderColor: 'divider',
          bgcolor: getOctopusSurfaces(theme).elevated,
        })}
      >
        <Stack direction="row" spacing={1.25} alignItems="center" flexWrap="wrap" useFlexGap>
          <MonoBadge value={t('hardware.changerLabel', { value: hw.changer_device })} />
          <MonoBadge value={t('hardware.driverLabel', { value: hw.driver })} />
        </Stack>
      </Box>

      <Box
        sx={{
          display: 'grid',
          gridTemplateColumns: {
            xs: '1fr',
            sm: 'repeat(2, minmax(0, 1fr))',
            lg: 'repeat(4, minmax(0, 1fr))',
          },
        }}
      >
        {metrics.map((m, idx) => (
          <Box
            key={m.label}
            sx={(theme) => {
              const border = `1px solid ${theme.palette.divider}`;
              return {
                p: 1.75,
                minWidth: 0,
                borderBottom: {
                  xs: idx < 3 ? border : 'none',
                  sm: idx < 2 ? border : 'none',
                  lg: 'none',
                },
                borderRight: {
                  xs: 'none',
                  sm: idx % 2 === 0 ? border : 'none',
                  lg: idx < 3 ? border : 'none',
                },
              };
            }}
          >
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{
                display: 'block',
                fontSize: '0.6875rem',
                fontWeight: 600,
                letterSpacing: '0.05em',
                textTransform: 'uppercase',
              }}
            >
              {m.label}
            </Typography>
            <Typography
              variant="h6"
              sx={(theme) => ({
                mt: 0.375,
                fontVariantNumeric: 'tabular-nums',
                color: m.warn ? accessibleToneColor(theme, 'warning') : 'text.primary',
              })}
            >
              {m.value}
            </Typography>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ display: 'block', mt: 0.25, fontVariantNumeric: 'tabular-nums' }}
            >
              {m.detail}
            </Typography>
          </Box>
        ))}
      </Box>
    </Card>
  );
}

export function HardwarePage() {
  const { t } = useI18n();
  const { trackTask } = useTaskTracker();
  const [syncing, setSyncing] = useState(false);
  const [busyActions, setBusyActions] = useState<Record<string, boolean>>({});
  const [actionError, setActionError] = useState<string | null>(null);
  const [deletingTag, setDeletingTag] = useState<string | null>(null);
  const [markDamagedTarget, setMarkDamagedTarget] = useState<Tape | null>(null);
  const [slotFilter, setSlotFilter] = useState<SlotStatusFilter>('all');
  const [slotQuery, setSlotQuery] = useState('');

  const fetchHardware = useCallback((signal: AbortSignal) => api.getHardware(signal), []);
  const {
    data: hw,
    loading,
    error: pollError,
    clearError,
    reload,
  } = usePollingQuery(fetchHardware, 4000);
  const error = actionError ?? pollError;

  const runAction = async (key: string, fn: () => Promise<void>) => {
    setBusyActions((prev) => ({ ...prev, [key]: true }));
    setActionError(null);
    try {
      await fn();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    } finally {
      setBusyActions((prev) => {
        const next = { ...prev };
        delete next[key];
        return next;
      });
    }
  };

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

  const summary = useMemo(() => (hw ? summarizeHardware(hw) : null), [hw]);

  const filteredSlots = useMemo(
    () => (hw ? filterSlots(hw.slots, tapeByTag, slotFilter, slotQuery) : []),
    [hw, tapeByTag, slotFilter, slotQuery],
  );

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

  const handleLoad = (drive: DriveState, slot: SlotState) =>
    runAction(`load:${slot.address}`, async () => {
      const { task } = await api.loadDrive(drive.id, slot.address);
      trackTask(task, `${slot.volume_tag} → ${drive.id}`);
      reload();
    });

  const handleUnload = (drive: DriveState) =>
    runAction(`unload:${drive.id}`, async () => {
      const { task } = await api.unloadDrive(drive.id);
      const label = drive.volume_tag ? `${drive.volume_tag} · ${drive.id}` : drive.id;
      trackTask(task, label);
      reload();
    });

  const handleScan = (volumeTag: string) =>
    runAction(`tape:${volumeTag}`, async () => {
      const { task } = await api.scanTape(volumeTag);
      trackTask(task, volumeTag);
    });

  const applyTapeStatus = (tape: Tape, nextStatus: TapeStatus) =>
    runAction(`tape:${tape.volume_tag}`, async () => {
      await api.updateTapeStatus(tape.volume_tag, nextStatus);
      reload();
    });

  const handleToggleDamaged = (tape: Tape) => {
    if (tape.status === 'damaged') {
      void applyTapeStatus(tape, restoredStatusAfterDamaged(tape));
      return;
    }
    const needsConfirm = Boolean(tape.pool_id) || tape.status !== 'blank' || tape.used_bytes > 0;
    if (needsConfirm) {
      setMarkDamagedTarget(tape);
      return;
    }
    void applyTapeStatus(tape, 'damaged');
  };

  const handleConfirmMarkDamaged = async () => {
    if (!markDamagedTarget) return;
    const target = markDamagedTarget;
    await applyTapeStatus(target, 'damaged');
    setMarkDamagedTarget(null);
  };

  const loadDeleteImpact = useCallback(
    (signal: AbortSignal) => api.getTapeDeleteImpact(deletingTag ?? '', signal),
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
            loading={syncing}
            loadingPosition="start"
            onClick={() => void handleSync()}
            disabled={loading}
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

      {!hw && loading && (
        <Card>
          <LoadingSpinner />
        </Card>
      )}

      {hw && summary && (
        <Stack spacing={3}>
          <LibraryChassisHeader hw={hw} summary={summary} />

          <SectionCard title={t('hardware.drivesTitle')} count={hw.drives.length}>
            <Box
              sx={{
                display: 'grid',
                gap: 2,
                gridTemplateColumns: { xs: '1fr', md: 'repeat(2, minmax(0, 1fr))' },
                gridAutoRows: '1fr',
              }}
            >
              {hw.drives.map((drv) => {
                const loadedTape = drv.loaded ? tapeByTag.get(drv.volume_tag) : undefined;
                return (
                  <DriveBayCard
                    key={drv.id}
                    drive={drv}
                    loadedTape={loadedTape}
                    unloadBusy={Boolean(busyActions[`unload:${drv.id}`])}
                    onUnload={(target) => void handleUnload(target)}
                    catalogActions={
                      <TapeCatalogActions
                        tape={loadedTape}
                        allowScan
                        busy={Boolean(loadedTape && busyActions[`tape:${loadedTape.volume_tag}`])}
                        onScan={(tag) => void handleScan(tag)}
                        onToggleDamaged={handleToggleDamaged}
                        onDelete={setDeletingTag}
                      />
                    }
                  />
                );
              })}
            </Box>
          </SectionCard>

          <SectionCard title={t('hardware.slotsTitle')} count={hw.slots.length}>
            <Stack
              direction={{ xs: 'column', md: 'row' }}
              justifyContent="space-between"
              alignItems={{ xs: 'stretch', md: 'center' }}
              spacing={1.5}
              sx={{ mb: 2 }}
            >
              <Box
                sx={{
                  maxWidth: '100%',
                  overflowX: 'auto',
                  alignSelf: { xs: 'flex-start', md: 'center' },
                }}
              >
                <ToggleButtonGroup
                  size="small"
                  exclusive
                  value={slotFilter}
                  onChange={(_, next: SlotStatusFilter | null) => {
                    if (next) setSlotFilter(next);
                  }}
                  aria-label={t('hardware.slotsTitle')}
                  sx={{
                    flexWrap: 'nowrap',
                    '& .MuiToggleButton-root': {
                      height: 32,
                      px: 1.25,
                      whiteSpace: 'nowrap',
                      fontVariantNumeric: 'tabular-nums',
                    },
                  }}
                >
                  <ToggleButton value="all">{`${t('common.all')} (${hw.slots.length})`}</ToggleButton>
                  <ToggleButton value="occupied">
                    {`${t('hardware.filter.occupied')} (${summary.occupiedSlots})`}
                  </ToggleButton>
                  <ToggleButton value="empty">
                    {`${t('hardware.filter.empty')} (${summary.emptySlots})`}
                  </ToggleButton>
                  <ToggleButton value="unsupported">
                    {`${t('hardware.filter.unsupported')} (${summary.unsupportedSlots})`}
                  </ToggleButton>
                </ToggleButtonGroup>
              </Box>

              <SearchTextField
                placeholder={t('hardware.filter.searchPlaceholder')}
                ariaLabel={t('hardware.filter.searchAria')}
                value={slotQuery}
                onChange={setSlotQuery}
                sx={{
                  width: { xs: '100%', md: 300 },
                  '& .MuiInputBase-root': { height: 32 },
                }}
              />
            </Stack>

            {filteredSlots.length === 0 ? (
              <EmptyState message={t('hardware.slotsFilterEmpty')} />
            ) : (
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.25,
                  gridTemplateColumns: {
                    xs: '1fr',
                    sm: 'repeat(2, minmax(0, 1fr))',
                    xl: 'repeat(3, minmax(0, 1fr))',
                  },
                }}
              >
                {filteredSlots.map((slot) => {
                  const slotTape = slot.volume_tag ? tapeByTag.get(slot.volume_tag) : undefined;
                  return (
                    <SlotBayCard
                      key={slot.address}
                      slot={slot}
                      tape={slotTape}
                      drives={hw.drives}
                      loadBusy={Boolean(busyActions[`load:${slot.address}`])}
                      tapeBusy={Boolean(slotTape && busyActions[`tape:${slotTape.volume_tag}`])}
                      onLoad={(drv, sl) => void handleLoad(drv, sl)}
                      onScan={(tag) => void handleScan(tag)}
                      onToggleDamaged={handleToggleDamaged}
                      onDelete={setDeletingTag}
                    />
                  );
                })}
              </Box>
            )}
          </SectionCard>

          {offlineTapes.length > 0 && (
            <SectionCard title={t('hardware.offlineTapesTitle')} count={offlineTapes.length}>
              <Box
                sx={{
                  display: 'grid',
                  gap: 1.25,
                  gridTemplateColumns: {
                    xs: '1fr',
                    sm: 'repeat(2, minmax(0, 1fr))',
                    xl: 'repeat(3, minmax(0, 1fr))',
                  },
                }}
              >
                {offlineTapes.map((tape) => (
                  <OfflineTapeCard
                    key={tape.volume_tag}
                    tape={tape}
                    busy={Boolean(busyActions[`tape:${tape.volume_tag}`])}
                    onScan={(tag) => void handleScan(tag)}
                    onToggleDamaged={handleToggleDamaged}
                    onDelete={setDeletingTag}
                  />
                ))}
              </Box>
            </SectionCard>
          )}
        </Stack>
      )}

      <ConfirmDialog
        open={Boolean(markDamagedTarget)}
        title={t('hardware.markDamagedTitle', { tag: markDamagedTarget?.volume_tag ?? '' })}
        description={t('hardware.markDamagedConfirm', {
          tag: markDamagedTarget?.volume_tag ?? '',
        })}
        confirmLabel={t('hardware.markDamaged')}
        confirmColor="warning"
        loading={Boolean(markDamagedTarget && busyActions[`tape:${markDamagedTarget.volume_tag}`])}
        onCancel={() => setMarkDamagedTarget(null)}
        onConfirm={() => void handleConfirmMarkDamaged()}
      />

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
