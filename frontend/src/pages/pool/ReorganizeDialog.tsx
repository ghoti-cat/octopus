import { useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Switch from '@mui/material/Switch';
import Typography from '@mui/material/Typography';
import { api } from '../../api/client';
import type { ReorganizePlan, Task } from '../../api/types';
import { MonoBadge } from '../../components/MonoBadge';
import { useI18n } from '../../i18n/context';
import { errorMessage, formatBytes } from '../../utils/format';
import { formatStrategyLabel } from '../../utils/labels';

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
  tone?: 'neutral' | 'primary' | 'warning';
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
            <MonoBadge key={tag} value={tag} tone={tone} />
          ))}
        </Stack>
      )}
    </Box>
  );
}

export function ReorganizeDialog({ open, poolName, onClose, onStarted }: ReorganizeDialogProps) {
  const { t } = useI18n();
  const [force, setForce] = useState(false);
  const [plan, setPlan] = useState<ReorganizePlan | null>(null);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setLoading(true);
    setError(null);
    api
      .getReorganizePlan(poolName, force)
      .then((res) => {
        if (active) setPlan(res);
      })
      .catch((err: unknown) => {
        if (active) setError(errorMessage(err));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, poolName, force]);

  const handleStart = async () => {
    setSubmitting(true);
    setError(null);
    try {
      const res = await api.startReorganize(poolName, force);
      onStarted(res.task);
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onClose={submitting ? undefined : onClose} maxWidth="md" fullWidth>
      <DialogTitle>{t('reorg.title', { pool: poolName })}</DialogTitle>
      <DialogContent dividers>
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

          {error && <Alert severity="error">{error}</Alert>}

          {loading && (
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 2 }}>
              <CircularProgress size={20} />
              <Typography variant="body2">{t('reorg.loading')}</Typography>
            </Stack>
          )}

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
                  <Box
                    key={metric.label}
                    sx={{ p: 1.5, border: 1, borderColor: 'divider', borderRadius: 1, minWidth: 0 }}
                  >
                    <Typography variant="caption" color="text.secondary">
                      {metric.label}
                    </Typography>
                    <Typography
                      variant="subtitle2"
                      sx={(theme) => {
                        let color: string | undefined;
                        if (metric.tone === 'success') {
                          color =
                            theme.palette.mode === 'light'
                              ? theme.palette.success.dark
                              : theme.palette.success.main;
                        } else if (metric.tone === 'primary') {
                          color = theme.palette.primary.main;
                        }
                        return { mt: 0.25, color };
                      }}
                    >
                      {metric.value}
                    </Typography>
                  </Box>
                ))}
              </Box>

              <TapeTagList
                label={t('reorg.zeroIoTapes')}
                tags={plan.zero_io_tapes}
                tone="primary"
              />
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
                      <Chip
                        key={tag}
                        size="small"
                        variant="outlined"
                        label={`#${idx + 1} ${tag}`}
                      />
                    ))}
                  </Stack>
                </Box>
              )}
            </Stack>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={submitting}>
          {t('common.cancel')}
        </Button>
        <Button
          variant="contained"
          onClick={() => void handleStart()}
          disabled={loading || submitting || !plan?.can_reorganize}
        >
          {t('reorg.startButton')}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
