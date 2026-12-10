import { useCallback, useState } from 'react';
import Box from '@mui/material/Box';
import Chip from '@mui/material/Chip';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import { DataTableCard } from '../components/DataTableCard';
import { FeedbackAlert } from '../components/FeedbackAlert';
import { InlineCode, MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { SearchTextField } from '../components/SearchTextField';
import { useI18n } from '../i18n/context';
import { formatDateTime } from '../utils/format';
import { formatLogAction, statusChipColor } from '../utils/labels';
import { usePollingQuery } from '../utils/usePollingQuery';

type LogStatus = 'enqueued' | 'succeeded' | 'failed' | 'cancelled';

const LOG_STATUSES: LogStatus[] = ['enqueued', 'succeeded', 'failed', 'cancelled'];

export function OperationLogsPage() {
  const { locale, t } = useI18n();
  const [statusFilter, setStatusFilter] = useState('');
  const [query, setQuery] = useState('');

  const fetchLogs = useCallback(
    (signal: AbortSignal) =>
      api.listLogs(
        {
          status: statusFilter || undefined,
          q: query.trim() || undefined,
          limit: 200,
        },
        signal,
      ),
    [statusFilter, query],
  );

  const { data: logs, loading, error, clearError, reload } = usePollingQuery(fetchLogs, 5000);

  const formatLogStatus = (status: string): string => {
    if (status === 'enqueued' || status === 'queued') return t('logs.status.enqueued');
    if (status === 'succeeded') return t('logs.status.succeeded');
    if (status === 'failed') return t('logs.status.failed');
    if (status === 'cancelled') return t('logs.status.cancelled');
    return status;
  };

  const renderTarget = (targetType: string, targetId: string) => {
    if (!targetId) return '—';
    if (targetType === 'tape') return <MonoBadge prefix="SN:" value={targetId} />;
    if (targetType === 'drive') return <MonoBadge value={targetId} tone="primary" />;
    return <InlineCode value={targetId} />;
  };

  return (
    <Box>
      <PageHeader
        title={t('logs.title')}
        subtitle={t('logs.subtitle')}
        actions={<RefreshButton onClick={reload} disabled={loading} />}
      />

      <FeedbackAlert error={error} onClearError={clearError} />

      <Stack
        direction="row"
        spacing={2}
        alignItems="center"
        sx={{ mb: 2, flexWrap: 'wrap' }}
        useFlexGap
      >
        <SearchTextField
          placeholder={t('logs.searchPlaceholder')}
          ariaLabel={t('logs.searchAria')}
          value={query}
          onChange={setQuery}
          sx={{ minWidth: 260 }}
        />
        <FormControl size="small" sx={{ minWidth: 160 }}>
          <InputLabel>{t('logs.filterStatus')}</InputLabel>
          <Select
            label={t('logs.filterStatus')}
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <MenuItem value="">{t('common.all')}</MenuItem>
            {LOG_STATUSES.map((st) => (
              <MenuItem key={st} value={st}>
                {t(`logs.status.${st}`)}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      </Stack>

      <DataTableCard
        loading={logs === null}
        empty={logs !== null && logs.length === 0}
        emptyMessage={t('logs.empty')}
        head={
          <>
            <TableCell>{t('logs.col.time')}</TableCell>
            <TableCell>{t('logs.col.actor')}</TableCell>
            <TableCell>{t('logs.col.action')}</TableCell>
            <TableCell>{t('logs.col.target')}</TableCell>
            <TableCell>{t('logs.col.status')}</TableCell>
            <TableCell>{t('logs.col.detail')}</TableCell>
          </>
        }
      >
        {(logs ?? []).map((entry) => {
          const actorLabel =
            entry.actor_name === 'system' ? t('logs.actorSystem') : entry.actor_name || '—';
          return (
            <TableRow key={entry.id} hover>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                {formatDateTime(entry.created_at, locale)}
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Typography variant="body2" fontWeight={600}>
                  {actorLabel}
                </Typography>
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Chip size="small" variant="outlined" label={formatLogAction(t, entry.action)} />
              </TableCell>
              <TableCell sx={{ maxWidth: 280 }}>
                {renderTarget(entry.target_type, entry.target_id)}
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Chip
                  size="small"
                  color={statusChipColor(entry.status === 'queued' ? 'enqueued' : entry.status)}
                  label={formatLogStatus(entry.status)}
                />
              </TableCell>
              <TableCell sx={{ maxWidth: 320 }}>
                {entry.detail ? (
                  <Tooltip title={entry.detail}>
                    <Typography variant="caption" color="text.secondary" noWrap display="block">
                      {entry.detail}
                    </Typography>
                  </Tooltip>
                ) : (
                  '—'
                )}
              </TableCell>
            </TableRow>
          );
        })}
      </DataTableCard>
    </Box>
  );
}
