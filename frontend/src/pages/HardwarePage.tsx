import { useCallback, useEffect, useState } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import EjectOutlinedIcon from '@mui/icons-material/EjectOutlined';
import InputOutlinedIcon from '@mui/icons-material/InputOutlined';
import ReportProblemOutlinedIcon from '@mui/icons-material/ReportProblemOutlined';
import ScannerOutlinedIcon from '@mui/icons-material/ScannerOutlined';
import SyncIcon from '@mui/icons-material/Sync';
import { api } from '../api/client';
import type { DriveState, HardwareResponse, SlotState, Tape } from '../api/types';
import { CapacityBar } from '../components/CapacityBar';
import { ConfirmImpactDialog } from '../components/ConfirmImpactDialog';
import { EmptyState, FeedbackAlert } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { TapeStatusChip } from '../components/StatusChip';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { formatLocationLabel } from '../utils/labels';
import { LoadDriveDialog } from './LoadDriveDialog';

function SlotCard({ slot }: { slot: SlotState }) {
  const { t } = useI18n();

  const unsupportedLabel = () => {
    if (slot.reason === 'unlabeled_media') return t('hardware.unsupportedUnlabeled');
    if (slot.reason === 'cleaning_cartridge') return t('hardware.unsupportedCleaning');
    return t('hardware.unsupportedGeneric');
  };

  const renderSlotContent = () => {
    if (!slot.full) {
      return (
        <Typography variant="body2" color="text.secondary">
          {t('hardware.slotEmpty')}
        </Typography>
      );
    }
    if (slot.unsupported) {
      return (
        <Stack spacing={0.75}>
          {slot.volume_tag && <MonoBadge value={slot.volume_tag} tone="warning" />}
          <Chip
            size="small"
            color="warning"
            icon={<ReportProblemOutlinedIcon />}
            label={unsupportedLabel()}
          />
        </Stack>
      );
    }
    return (
      <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
        <MonoBadge value={slot.volume_tag} copyable />
        {slot.media_type && <Chip size="small" variant="outlined" label={slot.media_type} />}
      </Stack>
    );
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
      <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 0.75 }}>
        <Typography variant="caption" sx={{ fontWeight: 700 }}>
          {t('hardware.slotNumber', { slot: slot.address })}
        </Typography>
        {slot.import_export && (
          <Chip size="small" variant="outlined" label={t('hardware.slotIE')} />
        )}
      </Stack>
      {renderSlotContent()}
    </Box>
  );
}

export function HardwarePage() {
  const { t } = useI18n();
  const [hw, setHw] = useState<HardwareResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [loadDriveTarget, setLoadDriveTarget] = useState<DriveState | null>(null);
  const [deletingTag, setDeletingTag] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.getHardware();
      setHw(res);
      setError(null);
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleSync = async () => {
    setSyncing(true);
    setError(null);
    try {
      const res = await api.syncHardware();
      setHw(res);
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSyncing(false);
    }
  };

  const handleUnload = async (drive: DriveState) => {
    try {
      const res = await api.unloadDrive(drive.id);
      setHw(res);
    } catch (err: unknown) {
      setError(errorMessage(err));
    }
  };

  const handleScan = async (volumeTag: string) => {
    try {
      await api.scanTape(volumeTag);
      setSuccess(t('hardware.scanQueued', { tag: volumeTag }));
    } catch (err: unknown) {
      setError(errorMessage(err));
    }
  };

  const handleToggleDamaged = async (tape: Tape) => {
    let nextStatus: 'blank' | 'writable' | 'damaged' = 'damaged';
    if (tape.status === 'damaged') {
      nextStatus = tape.used_bytes > 0 ? 'writable' : 'blank';
    }
    try {
      await api.updateTapeStatus(tape.volume_tag, nextStatus);
      await load();
    } catch (err: unknown) {
      setError(errorMessage(err));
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
      await load();
    },
    [deletingTag, load],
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
        success={success}
        successAction={success ? { label: t('tasks.viewQueue'), to: '/tasks' } : null}
        onClearError={() => setError(null)}
        onClearSuccess={() => setSuccess(null)}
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
                {hw.drives.map((drv) => (
                  <Box
                    key={drv.id}
                    sx={{ p: 2, border: 1, borderColor: 'divider', borderRadius: 1.5 }}
                  >
                    <Stack direction="row" justifyContent="space-between" alignItems="center">
                      <Stack direction="row" spacing={1} alignItems="center">
                        <MonoBadge value={drv.id} tone="primary" />
                        <Typography variant="caption" color="text.secondary">
                          {drv.device}
                        </Typography>
                      </Stack>
                      <Chip
                        size="small"
                        color={drv.busy ? 'info' : 'default'}
                        label={drv.busy ? t('overview.driveBusy') : t('overview.driveIdle')}
                      />
                    </Stack>

                    <Typography variant="body2" sx={{ my: 1.25 }}>
                      {drv.loaded
                        ? t('overview.driveLoaded', { tag: drv.volume_tag, slot: drv.source_slot })
                        : t('overview.driveEmpty')}
                    </Typography>

                    <Stack
                      direction="row"
                      spacing={1}
                      alignItems="center"
                      justifyContent="space-between"
                    >
                      <Stack direction="row" spacing={0.5}>
                        {drv.supported_media.map((m) => (
                          <Chip key={m} size="small" variant="outlined" label={m} />
                        ))}
                      </Stack>
                      {drv.loaded ? (
                        <Button
                          size="small"
                          variant="outlined"
                          startIcon={<EjectOutlinedIcon />}
                          disabled={drv.busy}
                          onClick={() => void handleUnload(drv)}
                        >
                          {t('hardware.unload')}
                        </Button>
                      ) : (
                        <Button
                          size="small"
                          variant="contained"
                          startIcon={<InputOutlinedIcon />}
                          disabled={drv.busy}
                          onClick={() => setLoadDriveTarget(drv)}
                        >
                          {t('hardware.load')}
                        </Button>
                      )}
                    </Stack>
                  </Box>
                ))}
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
                  gridTemplateColumns: {
                    xs: '1fr',
                    sm: 'repeat(2, 1fr)',
                    md: 'repeat(4, 1fr)',
                  },
                }}
              >
                {hw.slots.map((slot) => (
                  <SlotCard key={slot.address} slot={slot} />
                ))}
              </Box>
            </CardContent>
          </Card>

          <Card>
            <CardContent>
              <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
                {t('hardware.tapesTitle')} ({hw.tapes.length})
              </Typography>
              {hw.tapes.length === 0 ? (
                <EmptyState message={t('hardware.noTapes')} />
              ) : (
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      <TableCell>{t('poolTapes.col.volumeTag')}</TableCell>
                      <TableCell>{t('common.status')}</TableCell>
                      <TableCell>{t('poolTapes.col.location')}</TableCell>
                      <TableCell>{t('hardware.col.pool')}</TableCell>
                      <TableCell>{t('poolTapes.col.usage')}</TableCell>
                      <TableCell align="right">{t('common.actions')}</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {hw.tapes.map((tape) => (
                      <TableRow key={tape.volume_tag} hover>
                        <TableCell>
                          <MonoBadge value={tape.volume_tag} copyable />
                        </TableCell>
                        <TableCell>
                          <TapeStatusChip status={tape.status} />
                        </TableCell>
                        <TableCell>
                          {formatLocationLabel(t, tape.location_type, tape.location_address)}
                        </TableCell>
                        <TableCell>
                          {tape.pool_name ? `${tape.pool_name} (#${tape.pool_seq})` : '—'}
                        </TableCell>
                        <TableCell>
                          <CapacityBar
                            liveBytes={tape.live_bytes}
                            usedBytes={tape.used_bytes}
                            totalBytes={tape.capacity_bytes}
                            compact
                          />
                        </TableCell>
                        <TableCell align="right">
                          <Stack
                            direction="row"
                            spacing={0.75}
                            justifyContent="flex-end"
                            flexWrap="wrap"
                            useFlexGap
                          >
                            <Button
                              size="small"
                              variant="outlined"
                              startIcon={<ScannerOutlinedIcon fontSize="small" />}
                              disabled={tape.location_type === 'offline'}
                              onClick={() => void handleScan(tape.volume_tag)}
                            >
                              {t('hardware.scan')}
                            </Button>
                            <Button
                              size="small"
                              color={tape.status === 'damaged' ? 'success' : 'warning'}
                              variant="outlined"
                              onClick={() => void handleToggleDamaged(tape)}
                            >
                              {tape.status === 'damaged'
                                ? t('hardware.unmarkDamaged')
                                : t('hardware.markDamaged')}
                            </Button>
                            {!tape.available && (
                              <Button
                                size="small"
                                color="error"
                                variant="outlined"
                                startIcon={<DeleteOutlineIcon fontSize="small" />}
                                onClick={() => setDeletingTag(tape.volume_tag)}
                              >
                                {t('hardware.deleteTape')}
                              </Button>
                            )}
                          </Stack>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </Stack>
      )}

      <LoadDriveDialog
        drive={loadDriveTarget}
        slots={hw?.slots ?? []}
        onClose={() => setLoadDriveTarget(null)}
        onLoaded={(updated) => setHw(updated)}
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
