import { useCallback, useState } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Chip from '@mui/material/Chip';
import IconButton from '@mui/material/IconButton';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import AddIcon from '@mui/icons-material/Add';
import AutoFixHighOutlinedIcon from '@mui/icons-material/AutoFixHighOutlined';
import RemoveCircleOutlineIcon from '@mui/icons-material/RemoveCircleOutline';
import { api } from '../../api/client';
import type { Tape, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { CapacityBar } from '../../components/CapacityBar';
import { ConfirmImpactDialog } from '../../components/ConfirmImpactDialog';
import { EmptyState } from '../../components/FeedbackAlert';
import { MonoBadge } from '../../components/MonoBadge';
import { TapeStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { useTaskTracker } from '../../tasks/context';
import { formatLocationLabel, formatMediaType } from '../../utils/labels';
import { AddTapesDialog } from './AddTapesDialog';
import { ReorganizeDialog } from './ReorganizeDialog';

interface PoolTapeSetProps {
  poolName: string;
  tapes: Tape[];
  onChanged: () => void;
  onNotify: (message: string, showTaskLink?: boolean) => void;
}

export function PoolTapeSet({ poolName, tapes, onChanged, onNotify }: PoolTapeSetProps) {
  const { t } = useI18n();
  const { isFullAccess } = useAuth();
  const { trackTask } = useTaskTracker();
  const [addOpen, setAddOpen] = useState(false);
  const [reorgOpen, setReorgOpen] = useState(false);
  const [removingTag, setRemovingTag] = useState<string | null>(null);

  const ordered = [...tapes].sort((a, b) => a.pool_seq - b.pool_seq);

  const loadRemovalImpact = useCallback(
    () => api.getTapeRemovalImpact(poolName, removingTag ?? ''),
    [poolName, removingTag],
  );

  const confirmRemoval = useCallback(
    async (confirmFlag: boolean) => {
      if (!removingTag) return;
      await api.removeTapeFromPool(poolName, removingTag, confirmFlag);
      onChanged();
    },
    [poolName, removingTag, onChanged],
  );

  const handleReorgStarted = (task: Task) => {
    trackTask(task, poolName);
    onNotify(t('reorg.started', { taskId: task.id }), true);
    onChanged();
  };

  return (
    <Box>
      <Stack
        direction={{ xs: 'column', md: 'row' }}
        justifyContent="space-between"
        alignItems={{ xs: 'stretch', md: 'center' }}
        spacing={1.5}
        sx={{ minHeight: 40, mb: 2 }}
      >
        <Typography variant="subtitle1" sx={{ lineHeight: 1.4 }}>
          {t('poolTapes.title')}
        </Typography>
        {isFullAccess && (
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Button
              variant="outlined"
              startIcon={<AutoFixHighOutlinedIcon />}
              onClick={() => setReorgOpen(true)}
              disabled={ordered.length === 0}
              sx={{ height: 36 }}
            >
              {t('poolTapes.reorganizeButton')}
            </Button>
            <Button
              variant="contained"
              startIcon={<AddIcon />}
              onClick={() => setAddOpen(true)}
              sx={{ height: 36 }}
            >
              {t('poolTapes.addButton')}
            </Button>
          </Stack>
        )}
      </Stack>

      <Card>
        <Box sx={{ px: 2, py: 1.25, borderBottom: 1, borderColor: 'divider' }}>
          <Typography variant="caption" color="text.secondary" display="block">
            {t('poolTapes.subtitle')}
          </Typography>
        </Box>
        {ordered.length === 0 ? (
          <EmptyState message={t('poolTapes.empty')} />
        ) : (
          <TableContainer sx={{ overflowX: 'auto' }}>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t('poolTapes.col.seq')}</TableCell>
                  <TableCell>{t('poolTapes.col.volumeTag')}</TableCell>
                  <TableCell>{t('common.status')}</TableCell>
                  <TableCell>{t('poolTapes.col.media')}</TableCell>
                  <TableCell>{t('poolTapes.col.location')}</TableCell>
                  <TableCell sx={{ minWidth: 240 }}>{t('poolTapes.col.usage')}</TableCell>
                  <TableCell align="right">{t('poolTapes.col.files')}</TableCell>
                  {isFullAccess && <TableCell align="right">{t('common.actions')}</TableCell>}
                </TableRow>
              </TableHead>
              <TableBody>
                {ordered.map((tape, idx) => (
                  <TableRow key={tape.volume_tag} hover>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      <Chip
                        size="small"
                        variant="outlined"
                        label={`#${tape.pool_seq || idx + 1}`}
                      />
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      <MonoBadge value={tape.volume_tag} copyable />
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      <TapeStatusChip status={tape.status} />
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      {formatMediaType(tape.media_type)}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>
                      {formatLocationLabel(t, tape.location_type, tape.location_address)}
                    </TableCell>
                    <TableCell sx={{ minWidth: 240 }}>
                      <CapacityBar
                        liveBytes={tape.live_bytes}
                        usedBytes={tape.used_bytes}
                        logicalLiveBytes={tape.logical_live_bytes}
                        deadBytes={tape.dead_bytes}
                        totalBytes={tape.capacity_bytes}
                        segments={tape.segments}
                        compact
                      />
                    </TableCell>
                    <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                      {tape.next_file_number}
                    </TableCell>
                    {isFullAccess && (
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        <Tooltip title={t('common.remove')}>
                          <IconButton
                            size="small"
                            color="error"
                            aria-label={`${t('common.remove')} ${tape.volume_tag}`}
                            onClick={() => setRemovingTag(tape.volume_tag)}
                          >
                            <RemoveCircleOutlineIcon fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      </TableCell>
                    )}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
        )}
      </Card>

      <AddTapesDialog
        open={addOpen}
        poolName={poolName}
        onClose={() => setAddOpen(false)}
        onAdded={onChanged}
      />

      <ReorganizeDialog
        open={reorgOpen}
        poolName={poolName}
        onClose={() => setReorgOpen(false)}
        onStarted={handleReorgStarted}
      />

      <ConfirmImpactDialog
        open={Boolean(removingTag)}
        volumeTag={removingTag ?? ''}
        poolName={poolName}
        mode="remove"
        loadImpact={loadRemovalImpact}
        onConfirm={confirmRemoval}
        onClose={() => setRemovingTag(null)}
      />
    </Box>
  );
}
