import { useEffect, useMemo, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import type { TapeImpactResponse } from '../api/types';
import { useI18n } from '../i18n/context';
import { errorMessage, formatBytes } from '../utils/format';
import { useAsyncQuery } from '../utils/usePollingQuery';
import { useRetainedValue } from '../utils/useRetainedValue';
import { LoadingSpinner } from './FeedbackAlert';
import { ModalDialog } from './ModalDialog';
import { MonoBadge, VolumeTagBadge } from './MonoBadge';
import { StatusPill } from './StatusChip';

interface ConfirmImpactDialogProps {
  open: boolean;
  volumeTag: string;
  poolName?: string;
  mode: 'remove' | 'delete';
  loadImpact: (signal: AbortSignal) => Promise<TapeImpactResponse>;
  onConfirm: (confirmFlag: boolean) => Promise<void>;
  onClose: () => void;
}

export function ConfirmImpactDialog({
  open,
  volumeTag,
  poolName,
  mode,
  loadImpact,
  onConfirm,
  onClose,
}: ConfirmImpactDialogProps) {
  const { t } = useI18n();
  const [submitting, setSubmitting] = useState(false);
  const [ackChecked, setAckChecked] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  const snapshot = useMemo(() => ({ volumeTag, poolName, mode }), [volumeTag, poolName, mode]);
  const shown = useRetainedValue(snapshot, open && Boolean(volumeTag));

  const {
    data: impact,
    loading,
    error: loadError,
  } = useAsyncQuery(loadImpact, { enabled: open && Boolean(volumeTag), clearDataOnFetch: true });

  useEffect(() => {
    if (open && volumeTag) {
      setAckChecked(false);
      setSubmitError(null);
    }
  }, [open, volumeTag]);

  const error = submitError ?? loadError;
  const affected = impact?.affected_files ?? [];
  const hasAffected = affected.length > 0;
  const confirmDisabled = loading || (hasAffected && !ackChecked);

  const handleSubmit = async () => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      await onConfirm(true);
      onClose();
    } catch (err: unknown) {
      setSubmitError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  const title =
    shown.mode === 'remove'
      ? t('impact.removeFromPoolTitle', { tag: shown.volumeTag, pool: shown.poolName ?? '' })
      : t('impact.deleteTapeTitle', { tag: shown.volumeTag });

  return (
    <ModalDialog
      open={open}
      title={title}
      maxWidth="md"
      busy={submitting}
      error={error}
      confirmLabel={shown.mode === 'remove' ? t('impact.confirmRemove') : t('impact.confirmDelete')}
      confirmColor="error"
      confirmDisabled={confirmDisabled}
      onClose={onClose}
      onConfirm={() => void handleSubmit()}
    >
      {loading && <LoadingSpinner label={t('impact.loading')} />}
      {!loading && impact && !hasAffected && (
        <Alert severity="info">{t('impact.noFiles', { tag: shown.volumeTag })}</Alert>
      )}
      {!loading && hasAffected && (
        <Stack spacing={2}>
          <Alert severity="warning">
            <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
              {t('impact.warningTitle', { count: affected.length })}
            </Typography>
            <Typography variant="body2">{t('impact.warningBody')}</Typography>
          </Alert>
          <Box
            sx={{
              maxHeight: 300,
              overflow: 'auto',
              border: 1,
              borderColor: 'divider',
              borderRadius: 1,
            }}
          >
            <Table size="small" stickyHeader>
              <TableHead>
                <TableRow>
                  <TableCell>{t('impact.col.objectKey')}</TableCell>
                  <TableCell align="right">{t('impact.col.size')}</TableCell>
                  <TableCell>{t('impact.col.tapes')}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {affected.map((file) => {
                  const spanned = file.fragment_count > 1 || file.volume_tags.length > 1;
                  return (
                    <TableRow key={file.id}>
                      <TableCell>
                        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
                          <MonoBadge value={file.object_key} />
                          {spanned && (
                            <StatusPill
                              tone="warning"
                              dot={false}
                              label={t('impact.spannedBadge', {
                                count: Math.max(file.volume_tags.length, file.fragment_count),
                              })}
                            />
                          )}
                        </Stack>
                      </TableCell>
                      <TableCell
                        align="right"
                        sx={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}
                      >
                        {formatBytes(file.size_bytes)}
                      </TableCell>
                      <TableCell>
                        <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                          {file.volume_tags.map((tag) => (
                            <VolumeTagBadge
                              key={tag}
                              value={tag}
                              tone={tag === shown.volumeTag ? 'error' : 'neutral'}
                            />
                          ))}
                        </Stack>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </Box>
          <FormControlLabel
            control={
              <Checkbox checked={ackChecked} onChange={(e) => setAckChecked(e.target.checked)} />
            }
            label={t('impact.confirmCheckbox', { count: affected.length })}
          />
        </Stack>
      )}
    </ModalDialog>
  );
}
