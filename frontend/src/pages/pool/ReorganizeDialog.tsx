import { useCallback, useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Switch from '@mui/material/Switch';
import Typography from '@mui/material/Typography';
import { api } from '../../api/client';
import type { Task } from '../../api/types';
import { LoadingSpinner } from '../../components/FeedbackAlert';
import { ModalDialog } from '../../components/ModalDialog';
import { MonoBadge, VolumeTagBadge } from '../../components/MonoBadge';
import { useI18n } from '../../i18n/context';
import { accessibleToneColor } from '../../theme/palette';
import { errorMessage, formatBytes } from '../../utils/format';
import { formatStrategyLabel } from '../../utils/labels';
import { useAsyncQuery } from '../../utils/usePollingQuery';

interface ReorganizeDialogProps {
  open: boolean;
  poolName: string;
  onClose: () => void;
  onStarted: (task: Task) => void;
}

function TapeTagList({
  label,
  tags,
  tone = 'neutral',
}: {
  label: string;
  tags: string[];
  tone?: 'neutral' | 'warning';
}) {
  const { t } = useI18n();
  return (
    <Box>
      <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 0.5 }}>
        {label}
      </Typography>
      {tags.length === 0 ? (
        <Typography variant="body2" color="text.secondary">
          {t('common.none')}
        </Typography>
      ) : (
        <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
          {tags.map((tag) => (
            <VolumeTagBadge key={tag} value={tag} tone={tone} />
          ))}
        </Stack>
      )}
    </Box>
  );
}

export function ReorganizeDialog({ open, poolName, onClose, onStarted }: ReorganizeDialogProps) {
  const { t } = useI18n();
  const [force, setForce] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setForce(false);
      setSubmitError(null);
    }
  }, [open]);

  const fetchPlan = useCallback(
    (signal: AbortSignal) => api.getReorganizePlan(poolName, force, signal),
    [poolName, force],
  );
  const { data: plan, loading, error: loadError } = useAsyncQuery(fetchPlan, { enabled: open });
  const error = submitError ?? loadError;

  const handleStart = async () => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      const res = await api.startReorganize(poolName, force);
      onStarted(res.task);
      onClose();
    } catch (err: unknown) {
      setSubmitError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      title={t('reorg.title', { pool: poolName })}
      maxWidth="md"
      busy={submitting}
      error={error}
      confirmLabel={t('reorg.startButton')}
      confirmDisabled={loading || !plan?.can_reorganize}
      onClose={onClose}
      onConfirm={() => void handleStart()}
    >
      <Stack spacing={2}>
        <Typography variant="body2" color="text.secondary">
          {t('reorg.subtitle')}
        </Typography>

        <FormControlLabel
          control={
            <Switch
              checked={force}
              onChange={(e) => setForce(e.target.checked)}
              disabled={loading || submitting}
            />
          }
          label={t('reorg.forceLabel')}
        />

        {loading && <LoadingSpinner label={t('reorg.loading')} />}

        {!loading && plan && !plan.can_reorganize && (
          <Alert severity="info">{t('reorg.nothingToDo')}</Alert>
        )}

        {!loading && plan && (
          <Stack spacing={2}>
            <Box
              sx={{
                display: 'grid',
                gap: 1.5,
                gridTemplateColumns: {
                  xs: '1fr',
                  sm: 'repeat(2, minmax(0, 1fr))',
                  md: 'repeat(4, minmax(0, 1fr))',
                },
                gridAutoRows: '1fr',
              }}
            >
              {[
                {
                  label: t('reorg.strategy'),
                  value: formatStrategyLabel(t, plan.strategy),
                  tone: 'default' as const,
                },
                {
                  label: t('reorg.bytesToMove'),
                  value: formatBytes(plan.estimated_bytes_to_move),
                  tone: 'default' as const,
                },
                {
                  label: t('reorg.bytesReclaimed'),
                  value: formatBytes(plan.estimated_bytes_reclaimed),
                  tone: 'success' as const,
                },
                {
                  label: t('reorg.blankFreed'),
                  value: String(plan.blank_tapes_freed),
                  tone: 'primary' as const,
                },
              ].map((metric) => (
                <Paper
                  key={metric.label}
                  variant="outlined"
                  sx={{ p: 1.5, borderRadius: 1, minWidth: 0 }}
                >
                  <Typography variant="caption" color="text.secondary">
                    {metric.label}
                  </Typography>
                  <Typography
                    variant="subtitle2"
                    sx={(theme) => ({
                      mt: 0.25,
                      fontVariantNumeric: 'tabular-nums',
                      color:
                        metric.tone === 'default'
                          ? undefined
                          : accessibleToneColor(theme, metric.tone),
                    })}
                  >
                    {metric.value}
                  </Typography>
                </Paper>
              ))}
            </Box>

            <TapeTagList label={t('reorg.zeroIoTapes')} tags={plan.zero_io_tapes} />
            <TapeTagList label={t('reorg.sourceTapes')} tags={plan.source_tapes} tone="warning" />
            <TapeTagList label={t('reorg.targetTapes')} tags={plan.target_tapes} />

            {plan.proposed_pool_seq.length > 0 && (
              <Box>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  display="block"
                  sx={{ mb: 0.75 }}
                >
                  {t('reorg.proposedSeq')}
                </Typography>
                <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                  {plan.proposed_pool_seq.map((tag, idx) => (
                    <MonoBadge key={tag} value={`#${idx + 1} ${tag}`} />
                  ))}
                </Stack>
              </Box>
            )}
          </Stack>
        )}
      </Stack>
    </ModalDialog>
  );
}
