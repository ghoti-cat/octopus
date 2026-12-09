import { useEffect, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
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
import type { FileRecord } from '../../api/types';
import { MonoBadge } from '../../components/MonoBadge';
import { FileStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { errorMessage, formatBytes, shortHash } from '../../utils/format';

interface FragmentDrawerProps {
  poolName: string;
  fileId: string | null;
  onClose: () => void;
}

export function FragmentDrawer({ poolName, fileId, onClose }: FragmentDrawerProps) {
  const { t } = useI18n();
  const [detail, setDetail] = useState<FileRecord | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!fileId) {
      setDetail(null);
      setError(null);
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    setDetail(null);
    setError(null);
    api
      .getFileDetail(poolName, fileId)
      .then((res) => {
        if (active) setDetail(res);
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
  }, [poolName, fileId]);

  const renderAvailabilityChip = (rec: FileRecord) => {
    if (rec.available) {
      return <Chip size="small" color="success" label={t('files.available')} />;
    }
    if (rec.status === 'staging' || rec.status === 'archiving') {
      return <Chip size="small" color="info" label={t('files.pendingArchive')} />;
    }
    return <Chip size="small" color="error" label={t('files.unavailable')} />;
  };

  return (
    <Drawer
      anchor="right"
      open={Boolean(fileId)}
      onClose={onClose}
      PaperProps={{ sx: { width: { xs: '100%', sm: 620 }, p: 3 } }}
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
      {loading && (
        <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 3 }}>
          <CircularProgress size={20} />
          <Typography variant="body2">{t('common.loading')}</Typography>
        </Stack>
      )}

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

          <Stack direction="row" spacing={2} flexWrap="wrap" useFlexGap>
            <Box>
              <Typography variant="caption" color="text.secondary" display="block">
                {t('common.status')}
              </Typography>
              <Box sx={{ mt: 0.5 }}>
                <FileStatusChip status={detail.status} />
              </Box>
            </Box>
            <Box>
              <Typography variant="caption" color="text.secondary" display="block">
                {t('common.size')}
              </Typography>
              <Typography variant="body2" sx={{ mt: 0.5 }}>
                {formatBytes(detail.size_bytes)}
              </Typography>
            </Box>
            {detail.compression &&
              detail.status === 'stored' &&
              detail.stored_size_bytes !== undefined &&
              detail.stored_size_bytes > 0 && (
                <Box>
                  <Typography variant="caption" color="text.secondary" display="block">
                    {t('fragments.storedSize')}
                  </Typography>
                  <Typography variant="body2" sx={{ mt: 0.5 }}>
                    {formatBytes(detail.stored_size_bytes)}
                    {detail.size_bytes > 0 && detail.stored_size_bytes < detail.size_bytes
                      ? ` · ${(detail.size_bytes / detail.stored_size_bytes).toFixed(2)}x`
                      : ''}
                  </Typography>
                </Box>
              )}
            {detail.content_type && (
              <Box>
                <Typography variant="caption" color="text.secondary" display="block">
                  {t('fragments.contentType')}
                </Typography>
                <Typography variant="body2" sx={{ mt: 0.5 }}>
                  {detail.content_type}
                </Typography>
              </Box>
            )}
            <Box>
              <Typography variant="caption" color="text.secondary" display="block">
                {t('fragments.compression')}
              </Typography>
              <Typography variant="body2" sx={{ mt: 0.5 }}>
                {detail.compression ? t('common.enabled') : t('common.disabled')}
              </Typography>
            </Box>
            <Box>
              <Typography variant="caption" color="text.secondary" display="block">
                {t('fragments.availability')}
              </Typography>
              <Box sx={{ mt: 0.5 }}>{renderAvailabilityChip(detail)}</Box>
            </Box>
          </Stack>

          {!detail.available && detail.missing_volumes.length > 0 && (
            <Alert severity="warning">
              {t('files.unavailableTooltip', { volumes: detail.missing_volumes.join(', ') })}
            </Alert>
          )}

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
              <Chip size="small" variant="outlined" label={detail.fragments?.length ?? 0} />
            </Stack>
            <TableContainer sx={{ overflowX: 'auto' }}>
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell>{t('fragments.col.index')}</TableCell>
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
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>{frag.fragment_index}</TableCell>
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        <MonoBadge
                          value={frag.volume_tag}
                          tone={
                            detail.missing_volumes.includes(frag.volume_tag) ? 'error' : 'neutral'
                          }
                        />
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {frag.tape_file_number}
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {formatBytes(frag.fragment_offset)}
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {formatBytes(frag.size_bytes)}
                      </TableCell>
                      {detail.compression && (
                        <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                          {formatBytes(frag.compressed_size_bytes ?? frag.size_bytes)}
                        </TableCell>
                      )}
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        <MonoBadge
                          value={frag.fragment_sha256}
                          display={shortHash(frag.fragment_sha256)}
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
