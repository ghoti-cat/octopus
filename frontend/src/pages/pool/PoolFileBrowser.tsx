import { useCallback, useEffect, useRef, useState, type DragEvent } from 'react';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Breadcrumbs from '@mui/material/Breadcrumbs';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Chip from '@mui/material/Chip';
import IconButton from '@mui/material/IconButton';
import LinearProgress from '@mui/material/LinearProgress';
import Link from '@mui/material/Link';
import Paper from '@mui/material/Paper';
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
import CloudDownloadOutlinedIcon from '@mui/icons-material/CloudDownloadOutlined';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import FolderOutlinedIcon from '@mui/icons-material/FolderOutlined';
import HourglassTopOutlinedIcon from '@mui/icons-material/HourglassTopOutlined';
import InfoOutlinedIcon from '@mui/icons-material/InfoOutlined';
import InsertDriveFileOutlinedIcon from '@mui/icons-material/InsertDriveFileOutlined';
import RefreshIcon from '@mui/icons-material/Refresh';
import WarningAmberIcon from '@mui/icons-material/WarningAmber';
import { api, uploadPoolFile, type UploadHandle, type UploadProgress } from '../../api/client';
import type { FileListResponse, FileRecord, FolderEntry, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { EmptyState, FeedbackAlert } from '../../components/FeedbackAlert';
import { FileStatusChip } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import {
  basenameOfKey,
  errorMessage,
  formatBytes,
  formatDateTime,
  formatPercent,
  formatSpeed,
  splitBreadcrumbs,
} from '../../utils/format';
import { FragmentDrawer } from './FragmentDrawer';
import { UploadFileDialog } from './UploadFileDialog';

type DeleteTarget = { kind: 'file'; file: FileRecord } | { kind: 'folder'; folder: FolderEntry };

interface DropUploadState {
  name: string;
  index: number;
  total: number;
  progress: UploadProgress;
}

interface PoolFileBrowserProps {
  poolName: string;
  onChanged: () => void;
  onNotify: (message: string, showTaskLink?: boolean) => void;
}

function AvailabilityBadge({ file }: { file: FileRecord }) {
  const { t } = useI18n();
  if (file.available) {
    return <Chip size="small" color="success" variant="outlined" label={t('files.available')} />;
  }
  if (file.status === 'staging' || file.status === 'archiving') {
    return (
      <Tooltip title={t('files.pendingArchiveTooltip')}>
        <Chip
          size="small"
          color="info"
          variant="outlined"
          icon={<HourglassTopOutlinedIcon />}
          label={t('files.pendingArchive')}
        />
      </Tooltip>
    );
  }
  if (file.status === 'failed') {
    return (
      <Tooltip title={t('files.archiveFailedTooltip')}>
        <Chip
          size="small"
          color="error"
          variant="outlined"
          icon={<WarningAmberIcon />}
          label={t('files.archiveFailed')}
        />
      </Tooltip>
    );
  }
  const missingList = file.missing_volumes.join(', ');
  const tooltip =
    file.unavailable_reason === 'missing_fragments'
      ? t('files.incompleteTooltip')
      : t('files.unavailableTooltip', { volumes: missingList || '—' });
  return (
    <Tooltip title={tooltip}>
      <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap">
        <Chip
          size="small"
          color="error"
          icon={<WarningAmberIcon />}
          label={t('files.unavailable')}
        />
        {missingList && (
          <Typography variant="caption" color="error.main">
            {missingList}
          </Typography>
        )}
      </Stack>
    </Tooltip>
  );
}

export function PoolFileBrowser({ poolName, onChanged, onNotify }: PoolFileBrowserProps) {
  const { t } = useI18n();
  const { canWritePool } = useAuth();
  const { trackTask } = useTaskTracker();
  const canWrite = canWritePool(poolName);

  const [prefix, setPrefix] = useState('');
  const [search, setSearch] = useState('');
  const [listing, setListing] = useState<FileListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [inspectFileId, setInspectFileId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [draggingOver, setDraggingOver] = useState(false);
  const [dropUpload, setDropUpload] = useState<DropUploadState | null>(null);
  const dragDepthRef = useRef(0);
  const dropHandleRef = useRef<UploadHandle | null>(null);
  const dropCancelledRef = useRef(false);

  const loadFiles = useCallback(async () => {
    setLoading(true);
    try {
      const trimmedQuery = search.trim();
      const res = await api.listPoolFiles(poolName, {
        prefix,
        delimiter: trimmedQuery ? '' : '/',
        q: trimmedQuery || undefined,
        limit: 200,
      });
      setListing(res);
      setError(null);
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, [poolName, prefix, search]);

  useEffect(() => {
    void loadFiles();
  }, [loadFiles]);

  const handleTaskFinished = useCallback(
    (task: Task) => {
      if (task.pool_name === poolName && task.type === 'archive') {
        void loadFiles();
      }
    },
    [poolName, loadFiles],
  );
  useOnTaskFinished(handleTaskFinished);

  const uploadDroppedFiles = async (dropped: File[]) => {
    if (!canWrite || dropped.length === 0 || dropUpload) return;
    dropCancelledRef.current = false;
    setError(null);

    let uploadedCount = 0;
    let lastKey = '';
    for (let i = 0; i < dropped.length; i += 1) {
      const file = dropped[i];
      if (!file || dropCancelledRef.current) break;
      const objectKey = `${prefix}${file.name}`;
      setDropUpload({
        name: file.name,
        index: i + 1,
        total: dropped.length,
        progress: { loaded: 0, total: file.size, speedBps: 0 },
      });
      const handle = uploadPoolFile(poolName, objectKey, file, (progress) => {
        setDropUpload((prev) => (prev ? { ...prev, progress } : prev));
      });
      dropHandleRef.current = handle;
      try {
        const res = await handle.promise;
        trackTask(res.task, objectKey);
        uploadedCount += 1;
        lastKey = objectKey;
      } catch (err: unknown) {
        setError(errorMessage(err));
        break;
      } finally {
        dropHandleRef.current = null;
      }
    }

    setDropUpload(null);
    if (uploadedCount > 0) {
      onNotify(t('upload.queued', { key: lastKey }), true);
      await loadFiles();
      onChanged();
    }
  };

  const hasDraggedFiles = (event: DragEvent<HTMLDivElement>): boolean =>
    Array.from(event.dataTransfer.types).includes('Files');

  const handleDragEnter = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite || dropUpload || !hasDraggedFiles(event)) return;
    event.preventDefault();
    dragDepthRef.current += 1;
    setDraggingOver(true);
  };

  const handleDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite || dropUpload || !hasDraggedFiles(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
  };

  const handleDragLeave = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite || !draggingOver) return;
    event.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setDraggingOver(false);
    }
  };

  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite) return;
    event.preventDefault();
    dragDepthRef.current = 0;
    setDraggingOver(false);
    const dropped = Array.from(event.dataTransfer.files);
    if (dropped.length > 0) {
      void uploadDroppedFiles(dropped);
    }
  };

  const handleCancelDropUpload = () => {
    dropCancelledRef.current = true;
    dropHandleRef.current?.abort();
  };

  const handleRestore = async (file: FileRecord) => {
    try {
      const { task } = await api.restoreFile(poolName, file.id);
      trackTask(task, file.object_key);
      onNotify(t('files.restoreQueued', { key: file.object_key }), true);
    } catch (err: unknown) {
      setError(errorMessage(err));
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      if (deleteTarget.kind === 'file') {
        await api.deleteFile(poolName, deleteTarget.file.id);
      } else {
        const res = await api.deleteFolderPrefix(poolName, deleteTarget.folder.prefix);
        onNotify(
          t('files.folderDeleted', {
            count: res.deleted_count,
            prefix: deleteTarget.folder.prefix,
          }),
        );
      }
      setDeleteTarget(null);
      await loadFiles();
      onChanged();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  const crumbs = splitBreadcrumbs(prefix);
  const folders = listing?.folders ?? [];
  const files = listing?.files ?? [];
  const currentFolderLabel = prefix ? `/${prefix}` : t('files.root');

  return (
    <Box
      data-testid="file-browser-dropzone"
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDrop}
      sx={{ position: 'relative' }}
    >
      <Stack
        direction={{ xs: 'column', md: 'row' }}
        justifyContent="space-between"
        alignItems={{ xs: 'stretch', md: 'center' }}
        spacing={1.5}
        sx={{ mb: 2 }}
      >
        <Breadcrumbs aria-label="folder-breadcrumbs">
          <Link
            component="button"
            type="button"
            underline="hover"
            color={crumbs.length === 0 ? 'text.primary' : 'inherit'}
            sx={{ fontWeight: crumbs.length === 0 ? 700 : 500 }}
            onClick={() => setPrefix('')}
          >
            {t('files.root')}
          </Link>
          {crumbs.map((seg, idx) => {
            const isLast = idx === crumbs.length - 1;
            return (
              <Link
                key={seg.prefix}
                component="button"
                type="button"
                underline="hover"
                color={isLast ? 'text.primary' : 'inherit'}
                sx={{ fontWeight: isLast ? 700 : 500 }}
                onClick={() => setPrefix(seg.prefix)}
              >
                {seg.label}
              </Link>
            );
          })}
        </Breadcrumbs>

        <Stack direction="row" spacing={1} alignItems="center">
          <TextField
            size="small"
            placeholder={t('files.searchPlaceholder')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            sx={{ minWidth: 220 }}
          />
          <Button
            variant="outlined"
            startIcon={<RefreshIcon />}
            onClick={() => void loadFiles()}
            disabled={loading}
          >
            {t('common.refresh')}
          </Button>
          {canWrite && (
            <Button
              variant="contained"
              startIcon={<CloudUploadOutlinedIcon />}
              disabled={Boolean(dropUpload)}
              onClick={() => setUploadOpen(true)}
            >
              {t('files.uploadButton')}
            </Button>
          )}
        </Stack>
      </Stack>

      <FeedbackAlert error={error} onClearError={() => setError(null)} />

      {dropUpload && (
        <Paper
          variant="outlined"
          sx={{ p: 1.5, mb: 2, borderColor: 'primary.main', borderRadius: 1.5 }}
        >
          <Stack spacing={1}>
            <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
              <Typography variant="body2" fontWeight={600} noWrap>
                {t('files.dropUploading', {
                  name: dropUpload.name,
                  index: dropUpload.index,
                  total: dropUpload.total,
                  loaded: formatBytes(dropUpload.progress.loaded),
                  totalBytes: formatBytes(dropUpload.progress.total),
                  speed: formatSpeed(dropUpload.progress.speedBps),
                })}
              </Typography>
              <Button size="small" color="warning" onClick={handleCancelDropUpload}>
                {t('upload.cancelUpload')}
              </Button>
            </Stack>
            <LinearProgress
              variant="determinate"
              value={formatPercent(dropUpload.progress.loaded, dropUpload.progress.total)}
              sx={{ height: 6, borderRadius: 99 }}
            />
          </Stack>
        </Paper>
      )}

      <Box sx={{ position: 'relative' }}>
        {draggingOver && (
          <Box
            sx={(theme) => ({
              position: 'absolute',
              inset: 0,
              zIndex: 5,
              border: '2px dashed',
              borderColor: 'primary.main',
              borderRadius: 1.5,
              bgcolor: alpha(theme.palette.primary.main, 0.1),
              backdropFilter: 'blur(2px)',
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'center',
              justifyContent: 'center',
              gap: 1,
              pointerEvents: 'none',
            })}
          >
            <CloudUploadOutlinedIcon color="primary" sx={{ fontSize: 36 }} />
            <Typography variant="subtitle1" color="primary" fontWeight={700}>
              {t('files.dropToUpload', { folder: currentFolderLabel })}
            </Typography>
          </Box>
        )}

        <Card>
          {!loading && folders.length === 0 && files.length === 0 ? (
            <EmptyState message={t('files.empty')} />
          ) : (
            <TableContainer sx={{ overflowX: 'auto' }}>
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell>{t('files.col.name')}</TableCell>
                    <TableCell align="right">{t('files.col.size')}</TableCell>
                    <TableCell align="right">{t('files.col.fragments')}</TableCell>
                    <TableCell>{t('files.col.availability')}</TableCell>
                    <TableCell>{t('files.col.storedAt')}</TableCell>
                    <TableCell align="right">{t('common.actions')}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {folders.map((folder) => (
                    <TableRow key={folder.prefix} hover>
                      <TableCell>
                        <Stack direction="row" spacing={1} alignItems="center">
                          <Link
                            component="button"
                            type="button"
                            underline="hover"
                            onClick={() => setPrefix(folder.prefix)}
                            sx={{
                              display: 'inline-flex',
                              alignItems: 'center',
                              gap: 1,
                              fontWeight: 600,
                              textAlign: 'left',
                              overflowWrap: 'anywhere',
                            }}
                          >
                            <FolderOutlinedIcon fontSize="small" color="primary" />
                            <span>{folder.name}/</span>
                          </Link>
                          <Chip
                            size="small"
                            variant="outlined"
                            label={t('files.folderSummary', { count: folder.file_count })}
                          />
                        </Stack>
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {formatBytes(folder.total_bytes)}
                      </TableCell>
                      <TableCell align="right">—</TableCell>
                      <TableCell>—</TableCell>
                      <TableCell>—</TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {canWrite && (
                          <Tooltip title={t('common.delete')}>
                            <IconButton
                              size="small"
                              color="error"
                              aria-label={`${t('common.delete')} ${folder.prefix}`}
                              onClick={() => setDeleteTarget({ kind: 'folder', folder })}
                            >
                              <DeleteOutlineIcon fontSize="small" />
                            </IconButton>
                          </Tooltip>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}

                  {files.map((file) => (
                    <TableRow key={file.id} hover>
                      <TableCell sx={{ maxWidth: 420 }}>
                        <Stack direction="row" spacing={1} alignItems="center">
                          <InsertDriveFileOutlinedIcon
                            fontSize="small"
                            color="action"
                            sx={{ flexShrink: 0 }}
                          />
                          <Typography
                            variant="body2"
                            sx={{
                              fontWeight: 500,
                              overflowWrap: 'anywhere',
                              wordBreak: 'break-word',
                            }}
                          >
                            {search.trim()
                              ? file.object_key
                              : basenameOfKey(file.object_key, prefix)}
                          </Typography>
                          <FileStatusChip status={file.status} />
                        </Stack>
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        <Typography variant="body2" sx={{ fontVariantNumeric: 'tabular-nums' }}>
                          {formatBytes(file.size_bytes)}
                        </Typography>
                        {file.compression &&
                          file.status === 'stored' &&
                          file.stored_size_bytes !== undefined &&
                          file.stored_size_bytes > 0 && (
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              display="block"
                              sx={{ fontVariantNumeric: 'tabular-nums' }}
                            >
                              {t('files.compressedSize', {
                                value: formatBytes(file.stored_size_bytes),
                              })}
                              {file.size_bytes > 0 && file.stored_size_bytes < file.size_bytes
                                ? ` · ${(file.size_bytes / file.stored_size_bytes).toFixed(2)}x`
                                : ''}
                            </Typography>
                          )}
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        {file.fragment_count}
                      </TableCell>
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        <AvailabilityBadge file={file} />
                      </TableCell>
                      <TableCell sx={{ whiteSpace: 'nowrap' }}>
                        {formatDateTime(file.stored_at ?? file.created_at)}
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                        <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                          <Tooltip title={t('files.inspect')}>
                            <IconButton
                              size="small"
                              aria-label={`${t('files.inspect')} ${file.object_key}`}
                              onClick={() => setInspectFileId(file.id)}
                            >
                              <InfoOutlinedIcon fontSize="small" />
                            </IconButton>
                          </Tooltip>
                          <Tooltip title={t('files.restoreTooltip')}>
                            <span>
                              <Button
                                size="small"
                                variant="outlined"
                                startIcon={<CloudDownloadOutlinedIcon fontSize="small" />}
                                aria-label={`${t('files.restore')} ${file.object_key}`}
                                disabled={!file.available || file.status !== 'stored'}
                                onClick={() => void handleRestore(file)}
                              >
                                {t('files.restore')}
                              </Button>
                            </span>
                          </Tooltip>
                          {canWrite && (
                            <Tooltip title={t('common.delete')}>
                              <IconButton
                                size="small"
                                color="error"
                                aria-label={`${t('common.delete')} ${file.object_key}`}
                                onClick={() => setDeleteTarget({ kind: 'file', file })}
                              >
                                <DeleteOutlineIcon fontSize="small" />
                              </IconButton>
                            </Tooltip>
                          )}
                        </Stack>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableContainer>
          )}
        </Card>
      </Box>

      <UploadFileDialog
        open={uploadOpen}
        poolName={poolName}
        currentPrefix={prefix}
        onClose={() => setUploadOpen(false)}
        onUploaded={(uploadedKey, task) => {
          trackTask(task, uploadedKey);
          onNotify(t('upload.queued', { key: uploadedKey }), true);
          void loadFiles();
          onChanged();
        }}
      />

      <FragmentDrawer
        poolName={poolName}
        fileId={inspectFileId}
        onClose={() => setInspectFileId(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={
          deleteTarget?.kind === 'file'
            ? t('files.softDeleteTitle', { key: deleteTarget.file.object_key })
            : t('files.softDeleteFolderTitle', { prefix: deleteTarget?.folder.prefix ?? '' })
        }
        description={
          deleteTarget?.kind === 'file'
            ? t('files.softDeleteExplain')
            : t('files.softDeleteFolderExplain', { prefix: deleteTarget?.folder.prefix ?? '' })
        }
        confirmLabel={t('common.delete')}
        loading={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleConfirmDelete()}
      />
    </Box>
  );
}
