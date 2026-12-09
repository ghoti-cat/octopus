import { useCallback, useState } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Chip, { type ChipProps } from '@mui/material/Chip';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import TextField from '@mui/material/TextField';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api } from '../api/client';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../components/FeedbackAlert';
import { MonoBadge } from '../components/MonoBadge';
import { PageHeader } from '../components/PageHeader';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY } from '../theme/palette';
import { formatDateTime } from '../utils/format';
import { formatLogAction } from '../utils/labels';
import { usePollingQuery } from '../utils/usePollingQuery';

type LogStatus = 'enqueued' | 'succeeded' | 'failed' | 'cancelled';

const LOG_STATUSES: LogStatus[] = ['enqueued', 'succeeded', 'failed', 'cancelled'];

const LOG_STATUS_COLORS: Record<string, ChipProps['color']> = {
  enqueued: 'info',
  queued: 'info',
  running: 'info',
  succeeded: 'success',
  failed: 'error',
  cancelled: 'warning',
};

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
    return (
      <Box
        component="code"
        sx={{
          fontFamily: MONO_FONT_FAMILY,
          fontSize: '0.8125rem',
          overflowWrap: 'anywhere',
          wordBreak: 'break-word',
        }}
      >
        {targetId}
      </Box>
    );
  };

  const renderTableCard = () => {
    if (logs === null) {
      return <LoadingSpinner />;
    }
    if (logs.length === 0) {
      return <EmptyState message={t('logs.empty')} />;
    }
    return (
      <TableContainer sx={{ overflowX: 'auto' }}>
        <Table size="small">
          <TableHead>
            <TableRow>
              <TableCell>{t('logs.col.time')}</TableCell>
              <TableCell>{t('logs.col.actor')}</TableCell>
              <TableCell>{t('logs.col.action')}</TableCell>
              <TableCell>{t('logs.col.target')}</TableCell>
              <TableCell>{t('logs.col.status')}</TableCell>
              <TableCell>{t('logs.col.detail')}</TableCell>
            </TableRow>
          </TableHead>
          <TableBody>
            {logs.map((entry) => {
              let actorLabel = entry.actor_name || '—';
              if (entry.actor_name === 'system') {
                actorLabel = t('logs.actorSystem');
              }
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
                    <Chip
                      size="small"
                      variant="outlined"
                      label={formatLogAction(t, entry.action)}
                    />
                  </TableCell>
                  <TableCell sx={{ maxWidth: 280 }}>
                    {renderTarget(entry.target_type, entry.target_id)}
                  </TableCell>
                  <TableCell sx={{ whiteSpace: 'nowrap' }}>
                    <Chip
                      size="small"
                      color={LOG_STATUS_COLORS[entry.status] ?? 'default'}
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
          </TableBody>
        </Table>
      </TableContainer>
    );
  };

  return (
    <Box>
      <PageHeader
        title={t('logs.title')}
        subtitle={t('logs.subtitle')}
        actions={
          <Button
            variant="outlined"
            startIcon={<RefreshIcon />}
            onClick={reload}
            disabled={loading}
          >
            {t('common.refresh')}
          </Button>
        }
      />

      <FeedbackAlert error={error} onClearError={clearError} />

      <Stack
        direction="row"
        spacing={2}
        alignItems="center"
        sx={{ mb: 2, flexWrap: 'wrap' }}
        useFlexGap
      >
        <TextField
          size="small"
          placeholder={t('logs.searchPlaceholder')}
          slotProps={{ htmlInput: { 'aria-label': t('logs.searchAria') } }}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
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

      <Card>{renderTableCard()}</Card>
    </Box>
  );
}
