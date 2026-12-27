import { useCallback, useState } from 'react';
import Box from '@mui/material/Box';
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
import { InlineCode, MonoBadge, VolumeTagBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { RefreshButton } from '../components/RefreshButton';
import { SearchTextField } from '../components/SearchTextField';
import { StatusPill } from '../components/StatusChip';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';
import { formatDateTime } from '../utils/format';
import { formatLogAction, statusTone } from '../utils/labels';
import { useDebouncedValue } from '../utils/useDebouncedValue';
import { usePollingQuery } from '../utils/usePollingQuery';

type LogStatus = 'enqueued' | 'succeeded' | 'failed' | 'cancelled';

const LOG_STATUSES: LogStatus[] = ['enqueued', 'succeeded', 'failed', 'cancelled'];

export function OperationLogsPage() {
  const { locale, t } = useI18n();
  const [statusFilter, setStatusFilter] = useState('');
  const [query, setQuery] = useState('');
  const debouncedQuery = useDebouncedValue(query.trim(), 250);

  const fetchLogs = useCallback(
    (signal: AbortSignal) =>
      api.listLogs(
        {
          status: statusFilter || undefined,
          q: debouncedQuery || undefined,
          limit: 200,
        },
        signal,
      ),
    [statusFilter, debouncedQuery],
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
    if (targetType === 'tape') return <VolumeTagBadge prefix="SN:" value={targetId} />;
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
        direction={{ xs: 'column', sm: 'row' }}
        spacing={{ xs: 1.5, sm: 2 }}
        alignItems={{ xs: 'stretch', sm: 'center' }}
        sx={{ mb: 2, flexWrap: 'wrap' }}
        useFlexGap
      >
        <SearchTextField
          placeholder={t('logs.searchPlaceholder')}
          ariaLabel={t('logs.searchAria')}
          value={query}
          onChange={setQuery}
          sx={{
            minWidth: { xs: 0, sm: 310 },
            width: { xs: '100%', sm: 'auto' },
            flex: { sm: '0 1 310px' },
          }}
        />
        <FormControl
          size="small"
          sx={{ minWidth: { xs: 0, sm: 160 }, width: { xs: '100%', sm: 'auto' } }}
        >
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
        loading={logs === null && loading}
        refreshing={logs !== null && loading}
        empty={logs !== null && logs.length === 0}
        emptyMessage={t('logs.empty')}
        head={
          <>
            <TableCell>{t('logs.col.time')}</TableCell>
            <TableCell>{t('logs.col.actor')}</TableCell>
            <TableCell>{t('logs.col.action')}</TableCell>
            <TableCell sx={{ minWidth: 160 }}>{t('logs.col.target')}</TableCell>
            <TableCell>{t('logs.col.status')}</TableCell>
            <TableCell sx={{ minWidth: 200 }}>{t('logs.col.detail')}</TableCell>
          </>
        }
      >
        {(logs ?? []).map((entry) => {
          const actorLabel =
            entry.actor_name === 'system' ? t('logs.actorSystem') : entry.actor_name || '—';
          return (
            <TableRow key={entry.id} hover>
              <TableCell
                sx={{
                  whiteSpace: 'nowrap',
                  fontFamily: MONO_FONT_FAMILY,
                  fontVariantNumeric: 'tabular-nums',
                  fontSize: '0.75rem',
                  color: 'text.secondary',
                }}
              >
                {formatDateTime(entry.created_at, locale)}
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Typography variant="body2" fontWeight={600}>
                  {actorLabel}
                </Typography>
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <Box
                  component="span"
                  sx={(theme) => ({
                    display: 'inline-flex',
                    alignItems: 'center',
                    height: 21,
                    px: 0.75,
                    borderRadius: '5px',
                    border: '1px solid',
                    borderColor: getOctopusSurfaces(theme).border,
                    fontSize: '0.72rem',
                    fontWeight: 600,
                    whiteSpace: 'nowrap',
                  })}
                >
                  {formatLogAction(t, entry.action)}
                </Box>
              </TableCell>
              <TableCell sx={{ minWidth: 160, maxWidth: 280 }}>
                {renderTarget(entry.target_type, entry.target_id)}
              </TableCell>
              <TableCell sx={{ whiteSpace: 'nowrap' }}>
                <StatusPill
                  tone={statusTone(entry.status === 'queued' ? 'enqueued' : entry.status)}
                  label={formatLogStatus(entry.status)}
                />
              </TableCell>
              <TableCell sx={{ minWidth: 200, maxWidth: 320 }}>
                {entry.detail ? (
                  <Tooltip title={entry.detail}>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      noWrap
                      display="block"
                      sx={{ fontFamily: MONO_FONT_FAMILY, fontSize: '0.73rem' }}
                    >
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
