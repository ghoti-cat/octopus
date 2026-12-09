import { useCallback, useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Breadcrumbs from '@mui/material/Breadcrumbs';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import Checkbox from '@mui/material/Checkbox';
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
import InfoOutlinedIcon from '@mui/icons-material/InfoOutlined';
import InsertDriveFileOutlinedIcon from '@mui/icons-material/InsertDriveFileOutlined';
import RefreshIcon from '@mui/icons-material/Refresh';
import { api, uploadPoolFile, type UploadHandle, type UploadProgress } from '../../api/client';
import type { FileListResponse, FileRecord, FolderEntry, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { EmptyState, FeedbackAlert, LoadingSpinner } from '../../components/FeedbackAlert';
import { AvailabilityBadge } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { useBlockNavigation } from '../../navigation/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import {
  basenameOfKey,
  errorMessage,
  formatBytes,
  formatDateTime,
  formatPercent,
  formatSpeed,
  isEffectivelyCompressed,
  splitBreadcrumbs,
} from '../../utils/format';
import { isAbortedError, localizedErrorMessage } from '../../utils/labels';
import { renderWithCode } from '../../utils/renderWithCode';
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
  onNotify: (message: ReactNode, showTaskLink?: boolean) => void;
}

interface FileBrowserTableProps {
  folders: FolderEntry[];
  files: FileRecord[];
  prefix: string;
  search: string;
  canWrite: boolean;
  selectedPrefixes: Set<string>;
  selectedFileIds: Set<string>;
  allSelected: boolean;
  someSelected: boolean;
  hasSelectable: boolean;
  onToggleAll: () => void;
  onToggleFolder: (folderPrefix: string) => void;
  onToggleFile: (fileId: string) => void;
  onOpenFolder: (folderPrefix: string) => void;
  onInspect: (fileId: string) => void;
  onRestore: (file: FileRecord) => void;
  onDelete: (target: DeleteTarget) => void;
}

function FileBrowserTable({
  folders,
  files,
  prefix,
  search,
  canWrite,
  selectedPrefixes,
  selectedFileIds,
  allSelected,
  someSelected,
  hasSelectable,
  onToggleAll,
  onToggleFolder,
  onToggleFile,
  onOpenFolder,
  onInspect,
  onRestore,
  onDelete,
}: FileBrowserTableProps) {
  const { locale, t } = useI18n();

  return (
    <TableContainer sx={{ overflowX: 'auto' }}>
      <Table size="small">
        <TableHead>
          <TableRow>
            {canWrite && (
              <TableCell padding="checkbox">
                <Checkbox
                  size="small"
                  checked={allSelected}
                  indeterminate={someSelected}
                  disabled={!hasSelectable}
                  inputProps={{ 'aria-label': t('files.selectAllAria') }}
                  onChange={onToggleAll}
                />
              </TableCell>
            )}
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
            <TableRow key={folder.prefix} hover selected={selectedPrefixes.has(folder.prefix)}>
              {canWrite && (
                <TableCell padding="checkbox">
                  <Checkbox
                    size="small"
                    checked={selectedPrefixes.has(folder.prefix)}
                    inputProps={{
                      'aria-label': t('files.selectItemAria', { name: folder.prefix }),
                    }}
                    onClick={(e) => e.stopPropagation()}
                    onChange={() => onToggleFolder(folder.prefix)}
                  />
                </TableCell>
              )}
              <TableCell>
                <Stack direction="row" spacing={1} alignItems="center">
                  <Link
                    component="button"
                    type="button"
                    underline="hover"
                    onClick={() => onOpenFolder(folder.prefix)}
                    sx={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 0.5,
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
                      onClick={() => onDelete({ kind: 'folder', folder })}
                    >
                      <DeleteOutlineIcon fontSize="small" />
                    </IconButton>
                  </Tooltip>
                )}
              </TableCell>
            </TableRow>
          ))}

          {files.map((file) => {
            const selectable = file.status === 'stored';
            return (
              <TableRow key={file.id} hover selected={selectedFileIds.has(file.id)}>
                {canWrite && (
                  <TableCell padding="checkbox">
                    <Checkbox
                      size="small"
                      checked={selectedFileIds.has(file.id)}
                      disabled={!selectable}
                      inputProps={{
                        'aria-label': t('files.selectItemAria', { name: file.object_key }),
                      }}
                      onChange={() => onToggleFile(file.id)}
                    />
                  </TableCell>
                )}
                <TableCell sx={{ minWidth: 220, maxWidth: 420 }}>
                  <Stack direction="row" spacing={0.5} alignItems="center">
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
                      {search.trim() ? file.object_key : basenameOfKey(file.object_key, prefix)}
                    </Typography>
                  </Stack>
                </TableCell>
                <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                  <Typography variant="body2" sx={{ fontVariantNumeric: 'tabular-nums' }}>
                    {formatBytes(file.size_bytes)}
                  </Typography>
                  {file.compression && file.status === 'stored' && (
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      sx={{ fontVariantNumeric: 'tabular-nums' }}
                    >
                      {isEffectivelyCompressed(file.size_bytes, file.stored_size_bytes) &&
                      file.stored_size_bytes !== undefined
                        ? `${t('files.compressedSize', {
                            value: formatBytes(file.stored_size_bytes),
                          })} · ${(file.size_bytes / file.stored_size_bytes).toFixed(2)}x`
                        : t('files.uncompressed')}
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
                  {formatDateTime(file.stored_at ?? file.created_at, locale)}
                </TableCell>
                <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
                  <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                    <Tooltip title={t('files.inspect')}>
                      <IconButton
                        size="small"
                        aria-label={`${t('files.inspect')} ${file.object_key}`}
                        onClick={() => onInspect(file.id)}
                      >
                        <InfoOutlinedIcon fontSize="small" />
                      </IconButton>
                    </Tooltip>
                    <Tooltip title={t('files.restoreTooltip')}>
                      <span tabIndex={!file.available || file.status !== 'stored' ? 0 : undefined}>
                        <Button
                          size="small"
                          variant="outlined"
                          startIcon={<CloudDownloadOutlinedIcon fontSize="small" />}
                          aria-label={`${t('files.restore')} ${file.object_key}`}
                          disabled={!file.available || file.status !== 'stored'}
                          onClick={() => onRestore(file)}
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
                          onClick={() => onDelete({ kind: 'file', file })}
                        >
                          <DeleteOutlineIcon fontSize="small" />
                        </IconButton>
                      </Tooltip>
                    )}
                  </Stack>
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </TableContainer>
  );
}

function normalizeFolderPrefix(raw: string | null): string {
  if (!raw) return '';
  const segments = raw.split('/').filter((part) => part.length > 0);
  return segments.length > 0 ? `${segments.join('/')}/` : '';
}

export function PoolFileBrowser({ poolName, onChanged, onNotify }: PoolFileBrowserProps) {
  const { t } = useI18n();
  const { canWritePool } = useAuth();
  const { trackTask } = useTaskTracker();
  const [searchParams, setSearchParams] = useSearchParams();
  const canWrite = canWritePool(poolName);

  const prefix = normalizeFolderPrefix(searchParams.get('path'));
  const navigateToPrefix = useCallback(
    (nextRaw: string) => {
      const normalized = normalizeFolderPrefix(nextRaw);
      if (normalized === prefix) return;
      const next = new URLSearchParams(searchParams);
      if (normalized) {
        next.set('path', normalized);
      } else {
        next.delete('path');
      }
      setSearchParams(next);
    },
    [prefix, searchParams, setSearchParams],
  );

  const [search, setSearch] = useState('');
  const [listing, setListing] = useState<FileListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [inspectFileId, setInspectFileId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [selectedFileIds, setSelectedFileIds] = useState<string[]>([]);
  const [selectedPrefixes, setSelectedPrefixes] = useState<string[]>([]);
  const [batchDeleteOpen, setBatchDeleteOpen] = useState(false);
  const [batchDeleting, setBatchDeleting] = useState(false);

  useEffect(() => {
    setSelectedFileIds([]);
    setSelectedPrefixes([]);
  }, [poolName, prefix, search]);

  const [draggingOver, setDraggingOver] = useState(false);
  const [dropUpload, setDropUpload] = useState<DropUploadState | null>(null);
  const dragDepthRef = useRef(0);
  const dropHandleRef = useRef<UploadHandle | null>(null);
  const dropCancelledRef = useRef(false);

  useBlockNavigation(Boolean(dropUpload));

  useEffect(
    () => () => {
      dropCancelledRef.current = true;
      dropHandleRef.current?.abort();
    },
    [],
  );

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
        if (!isAbortedError(err)) {
          setError(localizedErrorMessage(err, t));
        }
        break;
      } finally {
        dropHandleRef.current = null;
      }
    }

    setDropUpload(null);
    if (uploadedCount > 0) {
      const msg =
        uploadedCount === 1
          ? renderWithCode(t('upload.queued'), { key: lastKey })
          : t('upload.queuedMultiple', { count: uploadedCount });
      onNotify(msg, true);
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
      onNotify(renderWithCode(t('files.restoreQueued'), { key: file.object_key }), true);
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
          renderWithCode(t('files.folderDeleted', { count: res.deleted_count }), {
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

  const handleConfirmBatchDelete = async () => {
    if (selectedFileIds.length === 0 && selectedPrefixes.length === 0) return;
    setBatchDeleting(true);
    try {
      const res = await api.batchDeleteFiles(poolName, {
        file_ids: selectedFileIds,
        prefixes: selectedPrefixes,
      });
      setSelectedFileIds([]);
      setSelectedPrefixes([]);
      setBatchDeleteOpen(false);
      onNotify(t('files.batchDeleted', { count: res.deleted_count }));
      await loadFiles();
      onChanged();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setBatchDeleting(false);
    }
  };

  const crumbs = splitBreadcrumbs(prefix);
  const folders = listing?.folders ?? [];
  const files = listing?.files ?? [];
  const currentFolderLabel = prefix ? `/${prefix}` : t('files.root');

  const selectableFileIds = files.filter((f) => f.status === 'stored').map((f) => f.id);
  const selectablePrefixes = folders.map((f) => f.prefix);
  const totalSelectable = selectableFileIds.length + selectablePrefixes.length;
  const selectedFileSet = new Set(selectedFileIds);
  const selectedPrefixSet = new Set(selectedPrefixes);
  const visibleSelectedCount =
    selectableFileIds.filter((id) => selectedFileSet.has(id)).length +
    selectablePrefixes.filter((p) => selectedPrefixSet.has(p)).length;
  const allSelected = totalSelectable > 0 && visibleSelectedCount === totalSelectable;
  const someSelected = visibleSelectedCount > 0 && visibleSelectedCount < totalSelectable;
  const selectedCount = selectedFileIds.length + selectedPrefixes.length;

  const toggleAll = () => {
    if (allSelected) {
      setSelectedFileIds([]);
      setSelectedPrefixes([]);
      return;
    }
    setSelectedFileIds(selectableFileIds);
    setSelectedPrefixes(selectablePrefixes);
  };

  const toggleFile = (fileId: string) => {
    setSelectedFileIds((prev) =>
      prev.includes(fileId) ? prev.filter((id) => id !== fileId) : [...prev, fileId],
    );
  };

  const toggleFolder = (folderPrefix: string) => {
    setSelectedPrefixes((prev) =>
      prev.includes(folderPrefix)
        ? prev.filter((p) => p !== folderPrefix)
        : [...prev, folderPrefix],
    );
  };

  const renderBrowserCard = () => {
    if (listing === null && loading) {
      return <LoadingSpinner />;
    }
    if (folders.length === 0 && files.length === 0) {
      return <EmptyState message={t('files.empty')} />;
    }
    return (
      <FileBrowserTable
        folders={folders}
        files={files}
        prefix={prefix}
        search={search}
        canWrite={canWrite}
        selectedPrefixes={selectedPrefixSet}
        selectedFileIds={selectedFileSet}
        allSelected={allSelected}
        someSelected={someSelected}
        hasSelectable={totalSelectable > 0}
        onToggleAll={toggleAll}
        onToggleFolder={toggleFolder}
        onToggleFile={toggleFile}
        onOpenFolder={navigateToPrefix}
        onInspect={setInspectFileId}
        onRestore={(file) => void handleRestore(file)}
        onDelete={setDeleteTarget}
      />
    );
  };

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
        sx={{ minHeight: 40, mb: 2 }}
      >
        <Breadcrumbs aria-label={t('files.breadcrumbsAria')} sx={{ lineHeight: 1.4 }}>
          <Link
            component="button"
            type="button"
            underline="hover"
            color={crumbs.length === 0 ? 'text.primary' : 'inherit'}
            sx={{ fontWeight: crumbs.length === 0 ? 700 : 500 }}
            onClick={() => navigateToPrefix('')}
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
                onClick={() => navigateToPrefix(seg.prefix)}
              >
                {seg.label}
              </Link>
            );
          })}
        </Breadcrumbs>

        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          {canWrite && selectedCount > 0 && (
            <>
              <Button
                size="small"
                variant="contained"
                color="error"
                startIcon={<DeleteOutlineIcon fontSize="small" />}
                onClick={() => setBatchDeleteOpen(true)}
                sx={{ height: 36 }}
              >
                {t('files.batchDeleteButton', { count: selectedCount })}
              </Button>
              <Button
                size="small"
                variant="text"
                onClick={() => {
                  setSelectedFileIds([]);
                  setSelectedPrefixes([]);
                }}
                sx={{ height: 36 }}
              >
                {t('files.clearSelection')}
              </Button>
            </>
          )}
          <TextField
            size="small"
            placeholder={t('files.searchPlaceholder')}
            slotProps={{ htmlInput: { 'aria-label': t('files.searchAria') } }}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            sx={{
              width: { xs: '100%', sm: 220 },
              '& .MuiInputBase-root': { height: 36 },
            }}
          />
          <Button
            variant="outlined"
            startIcon={<RefreshIcon />}
            onClick={() => void loadFiles()}
            disabled={loading}
            sx={{ height: 36 }}
          >
            {t('common.refresh')}
          </Button>
          {canWrite && (
            <Button
              variant="contained"
              startIcon={<CloudUploadOutlinedIcon />}
              disabled={Boolean(dropUpload)}
              onClick={() => setUploadOpen(true)}
              sx={{ height: 36 }}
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
              <Typography
                variant="body2"
                fontWeight={600}
                noWrap
                title={dropUpload.name}
                sx={{ minWidth: 0, flex: 1 }}
              >
                {t('files.dropUploadingFile', {
                  name: dropUpload.name,
                  index: dropUpload.index,
                  total: dropUpload.total,
                })}
              </Typography>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ flexShrink: 0, fontVariantNumeric: 'tabular-nums' }}
              >
                {formatBytes(dropUpload.progress.loaded)} / {formatBytes(dropUpload.progress.total)}{' '}
                · {formatSpeed(dropUpload.progress.speedBps)}
              </Typography>
              <Button
                size="small"
                color="warning"
                onClick={handleCancelDropUpload}
                sx={{ flexShrink: 0 }}
              >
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
              {renderWithCode(t('files.dropToUpload'), { folder: currentFolderLabel })}
            </Typography>
          </Box>
        )}

        <Card>{renderBrowserCard()}</Card>
      </Box>

      <UploadFileDialog
        open={uploadOpen}
        poolName={poolName}
        currentPrefix={prefix}
        onClose={() => setUploadOpen(false)}
        onUploaded={(uploadedKey, task) => {
          trackTask(task, uploadedKey);
          onNotify(renderWithCode(t('upload.queued'), { key: uploadedKey }), true);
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
            ? renderWithCode(t('files.softDeleteTitle'), { key: deleteTarget.file.object_key })
            : renderWithCode(t('files.softDeleteFolderTitle'), {
                prefix: deleteTarget?.folder.prefix ?? '',
              })
        }
        description={
          deleteTarget?.kind === 'file'
            ? t('files.softDeleteExplain')
            : renderWithCode(t('files.softDeleteFolderExplain'), {
                prefix: deleteTarget?.folder.prefix ?? '',
              })
        }
        confirmLabel={t('common.delete')}
        loading={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleConfirmDelete()}
      />

      <ConfirmDialog
        open={batchDeleteOpen}
        title={t('files.batchDeleteTitle', { count: selectedCount })}
        description={t('files.batchDeleteConfirm', {
          files: selectedFileIds.length,
          folders: selectedPrefixes.length,
        })}
        confirmLabel={t('common.delete')}
        loading={batchDeleting}
        onCancel={() => setBatchDeleteOpen(false)}
        onConfirm={() => void handleConfirmBatchDelete()}
      />
    </Box>
  );
}
