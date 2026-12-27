import { useCallback, type ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Divider from '@mui/material/Divider';
import Drawer from '@mui/material/Drawer';
import IconButton from '@mui/material/IconButton';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import CloseIcon from '@mui/icons-material/Close';
import { api } from '../../api/client';
import { LoadingSpinner } from '../../components/FeedbackAlert';
import { MonoBadge, VolumeTagBadge } from '../../components/MonoBadge';
import { AvailabilityBadge } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY } from '../../theme/palette';
import { formatBytes, shortHash } from '../../utils/format';
import { formatCompressionSummary } from '../../utils/labels';
import { useAsyncQuery } from '../../utils/usePollingQuery';

interface FragmentDrawerProps {
  poolName: string;
  fileId: string | null;
  onClose: () => void;
}

function MetaField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Box>
      <Typography variant="caption" color="text.secondary" display="block">
        {label}
      </Typography>
      <Box sx={{ mt: 0.5, minHeight: 24, display: 'flex', alignItems: 'center' }}>{children}</Box>
    </Box>
  );
}

export function FragmentDrawer({ poolName, fileId, onClose }: FragmentDrawerProps) {
  const { t } = useI18n();
  const fetchDetail = useCallback(
    (signal: AbortSignal) => api.getFileDetail(poolName, fileId ?? '', signal),
    [poolName, fileId],
  );
  const {
    data: detail,
    loading,
    error,
  } = useAsyncQuery(fetchDetail, { enabled: Boolean(fileId), clearDataOnFetch: true });

  const unavailableWarning = (() => {
    if (!detail || detail.available) return null;
    if (detail.unavailable_reason === 'missing_fragments') {
      return t('files.incompleteTooltip');
    }
    if (detail.missing_volumes.length > 0) {
      return t('files.unavailableTooltip', { volumes: detail.missing_volumes.join(', ') });
    }
    return null;
  })();

  return (
    <Drawer
      anchor="right"
      open={Boolean(fileId)}
      onClose={onClose}
      slotProps={{
        paper: {
          sx: {
            width: { xs: '100%', sm: 620 },
            maxWidth: '100vw',
            p: { xs: 2, sm: 3 },
            pb: { xs: 'calc(16px + env(safe-area-inset-bottom, 0px))', sm: 3 },
          },
        },
      }}
    >
      <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 2 }}>
        <Typography variant="h6">{t('fragments.title')}</Typography>
        <IconButton onClick={onClose} aria-label={t('common.close')}>
          <CloseIcon />
        </IconButton>
      </Stack>
      <Divider sx={{ mb: 2 }} />

      {error && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {error}
        </Alert>
      )}
      {loading && <LoadingSpinner label={t('common.loading')} />}

      {!loading && detail && (
        <Stack spacing={2.5}>
          <Box>
            <Typography variant="caption" color="text.secondary" display="block">
              {t('fragments.objectKey')}
            </Typography>
            <Box sx={{ mt: 0.5 }}>
              <MonoBadge value={detail.object_key} copyable />
            </Box>
          </Box>

          <Stack direction="row" spacing={2.5} flexWrap="wrap" useFlexGap>
            <MetaField label={t('common.size')}>
              <Typography variant="body2" sx={{ fontVariantNumeric: 'tabular-nums' }}>
                {formatBytes(detail.size_bytes)}
              </Typography>
            </MetaField>
            {detail.compression && detail.status === 'stored' && (
              <MetaField label={t('fragments.storedSize')}>
                <Typography variant="body2" sx={{ fontVariantNumeric: 'tabular-nums' }}>
                  {formatCompressionSummary(t, detail, 'detail')}
                </Typography>
              </MetaField>
            )}
            {detail.content_type && (
              <MetaField label={t('fragments.contentType')}>
                <Typography variant="body2">{detail.content_type}</Typography>
              </MetaField>
            )}
            <MetaField label={t('fragments.compression')}>
              <Typography variant="body2">
                {detail.compression ? t('common.enabled') : t('common.disabled')}
              </Typography>
            </MetaField>
            <MetaField label={t('fragments.availability')}>
              <AvailabilityBadge file={detail} showMissingVolumes={false} />
            </MetaField>
          </Stack>

          {unavailableWarning && <Alert severity="warning">{unavailableWarning}</Alert>}

          <Box>
            <Typography variant="caption" color="text.secondary" display="block">
              {t('fragments.sha256')}
            </Typography>
            <Box sx={{ mt: 0.5 }}>
              <MonoBadge value={detail.sha256 || '—'} copyable={Boolean(detail.sha256)} />
            </Box>
          </Box>

          <Box>
            <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 1 }}>
              <Typography variant="subtitle2">{t('fragments.tableTitle')}</Typography>
              <MonoBadge value={String(detail.fragments?.length ?? 0)} />
            </Stack>
            <TableContainer
              sx={{ overflowX: 'auto', border: 1, borderColor: 'divider', borderRadius: 1 }}
            >
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell align="right">{t('fragments.col.index')}</TableCell>
                    <TableCell>{t('fragments.col.volumeTag')}</TableCell>
                    <TableCell align="right">{t('fragments.col.tapeFile')}</TableCell>
                    <TableCell align="right">{t('fragments.col.offset')}</TableCell>
                    <TableCell align="right">{t('fragments.col.size')}</TableCell>
                    {detail.compression && (
                      <TableCell align="right">{t('fragments.col.compressedSize')}</TableCell>
                    )}
                    <TableCell>{t('fragments.col.sha256')}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {(detail.fragments ?? []).map((frag) => (
                    <TableRow key={frag.id}>
                      <TableCell
                        align="right"
                        sx={{
                          whiteSpace: 'nowrap',
                          fontFamily: MONO_FONT_FAMILY,
                          fontVariantNumeric: 'tabular-nums',
                        }}
                      >
                        {frag.fragment_index}
                      </TableCell>
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        <VolumeTagBadge
                          value={frag.volume_tag}
                          tone={
                            detail.missing_volumes.includes(frag.volume_tag) ? 'error' : 'neutral'
                          }
                        />
                      </TableCell>
                      <TableCell
                        align="right"
                        sx={{
                          whiteSpace: 'nowrap',
                          fontFamily: MONO_FONT_FAMILY,
                          fontVariantNumeric: 'tabular-nums',
                        }}
                      >
                        {frag.tape_file_number}
                      </TableCell>
                      <TableCell
                        align="right"
                        sx={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}
                      >
                        {formatBytes(frag.fragment_offset)}
                      </TableCell>
                      <TableCell
                        align="right"
                        sx={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}
                      >
                        {formatBytes(frag.size_bytes)}
                      </TableCell>
                      {detail.compression && (
                        <TableCell
                          align="right"
                          sx={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}
                        >
                          {formatCompressionSummary(t, frag, 'detail')}
                        </TableCell>
                      )}
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        <MonoBadge
                          value={frag.fragment_sha256}
                          display={shortHash(frag.fragment_sha256)}
                          copyable={Boolean(frag.fragment_sha256)}
                        />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableContainer>
          </Box>
        </Stack>
      )}
    </Drawer>
  );
}
