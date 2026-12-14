import { useCallback, useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Breadcrumbs from '@mui/material/Breadcrumbs';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Chip from '@mui/material/Chip';
import LinearProgress from '@mui/material/LinearProgress';
import Link from '@mui/material/Link';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TablePagination from '@mui/material/TablePagination';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CloudDownloadOutlinedIcon from '@mui/icons-material/CloudDownloadOutlined';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import FolderOutlinedIcon from '@mui/icons-material/FolderOutlined';
import InsertDriveFileOutlinedIcon from '@mui/icons-material/InsertDriveFileOutlined';
import { api, uploadPoolFile, type UploadHandle, type UploadProgress } from '../../api/client';
import type { FileRecord, FolderEntry, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DataTableCard } from '../../components/DataTableCard';
import { FeedbackAlert } from '../../components/FeedbackAlert';
import { RefreshButton } from '../../components/RefreshButton';
import { SearchTextField } from '../../components/SearchTextField';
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
  splitBreadcrumbs,
} from '../../utils/format';
import {
  formatCompressionSummary,
  isAbortedError,
  localizedErrorMessage,
} from '../../utils/labels';
import { renderWithCode } from '../../utils/renderWithCode';
import { useAsyncQuery } from '../../utils/usePollingQuery';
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
  loading: boolean;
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
  loading,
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
    <DataTableCard
      loading={loading}
      empty={folders.length === 0 && files.length === 0}
      emptyMessage={t('files.empty')}
      head={
        <>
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
          <TableCell>{t('files.col.size')}</TableCell>
          <TableCell>{t('files.col.availability')}</TableCell>
          <TableCell>{t('files.col.storedAt')}</TableCell>
          <TableCell>{t('common.actions')}</TableCell>
        </>
      }
    >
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
          <TableCell sx={{ whiteSpace: 'nowrap' }}>{formatBytes(folder.total_bytes)}</TableCell>
          <TableCell>—</TableCell>
          <TableCell>—</TableCell>
          <TableCell sx={{ whiteSpace: 'nowrap' }}>
            {canWrite && (
              <Button
                size="small"
                color="error"
                variant="outlined"
                startIcon={<DeleteOutlineIcon fontSize="small" />}
                aria-label={`${t('common.delete')} ${folder.prefix}`}
                onClick={() => onDelete({ kind: 'folder', folder })}
              >
                {t('common.delete')}
              </Button>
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
              <Stack direction="row" spacing={1} alignItems="center">
                <Tooltip title={t('files.inspect')}>
                  <Link
                    component="button"
                    type="button"
                    underline="hover"
                    color="text.primary"
                    onClick={() => onInspect(file.id)}
                    sx={{
                      display: 'inline-flex',
                      minWidth: 0,
                      alignItems: 'center',
                      gap: 0.5,
                      fontWeight: 500,
                      textAlign: 'left',
                      overflowWrap: 'anywhere',
                      wordBreak: 'break-word',
                    }}
                  >
                    <InsertDriveFileOutlinedIcon
                      fontSize="small"
                      color="action"
                      sx={{ flexShrink: 0 }}
                    />
                    <span>
                      {search.trim() ? file.object_key : basenameOfKey(file.object_key, prefix)}
                    </span>
                  </Link>
                </Tooltip>
                {file.fragment_count > 1 && (
                  <Chip
                    size="small"
                    variant="outlined"
                    label={t('files.fragmented')}
                    sx={{ flexShrink: 0 }}
                  />
                )}
              </Stack>
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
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
                  {formatCompressionSummary(t, file, 'list')}
                </Typography>
              )}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <AvailabilityBadge file={file} />
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              {formatDateTime(file.stored_at ?? file.created_at, locale)}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <Stack direction="row" spacing={0.5} justifyContent="flex-start">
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
                  <Button
                    size="small"
                    color="error"
                    variant="outlined"
                    startIcon={<DeleteOutlineIcon fontSize="small" />}
                    aria-label={`${t('common.delete')} ${file.object_key}`}
                    onClick={() => onDelete({ kind: 'file', file })}
                  >
                    {t('common.delete')}
                  </Button>
                )}
              </Stack>
            </TableCell>
          </TableRow>
        );
      })}
    </DataTableCard>
  );
}

function normalizeFolderPrefix(raw: string | null): string {
  if (!raw) return '';
  const segments = raw.split('/').filter((part) => part.length > 0);
  return segments.length > 0 ? `${segments.join('/')}/` : '';
}

const filesPerPage = 50;

function useFileListing(poolName: string, prefix: string, search: string) {
  const [position, setPosition] = useState({ poolName, prefix, search, page: 0 });
  const { page } = position;
  const setPage = (next: number) => setPosition({ poolName, prefix, search, page: next });

  const fetchFiles = useCallback(
    (signal: AbortSignal) =>
      api.listPoolFiles(
        poolName,
        {
          prefix,
          delimiter: search ? '' : '/',
          q: search || undefined,
          limit: filesPerPage,
          offset: page * filesPerPage,
        },
        signal,
      ),
    [poolName, prefix, search, page],
  );
  const query = useAsyncQuery(fetchFiles, { clearDataOnFetch: true });

  // Reset before fetching so a new folder or search never requests the previous offset.
  if (position.poolName !== poolName || position.prefix !== prefix || position.search !== search) {
    setPage(0);
  } else if (query.data && page > 0 && page * filesPerPage >= query.data.total) {
    // Deleting the last file on a page can shrink the result set.
    setPage(Math.max(0, Math.ceil(query.data.total / filesPerPage) - 1));
  }

  return { ...query, page, setPage };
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
  const [actionError, setActionError] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [inspectFileId, setInspectFileId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [selectedFileIds, setSelectedFileIds] = useState<string[]>([]);
  const [selectedPrefixes, setSelectedPrefixes] = useState<string[]>([]);
  const [batchDeleteOpen, setBatchDeleteOpen] = useState(false);
  const [batchDeleting, setBatchDeleting] = useState(false);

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

  const {
    data: listing,
    loading,
    error: queryError,
    clearError,
    reload,
    page,
    setPage,
  } = useFileListing(poolName, prefix, search.trim());
  const error = actionError ?? queryError;

  useEffect(() => {
    setSelectedFileIds([]);
    setSelectedPrefixes([]);
  }, [poolName, prefix, search, page]);

  const handleTaskFinished = useCallback(
    (task: Task) => {
      if (task.pool_name === poolName && task.type === 'archive') {
        reload();
      }
    },
    [poolName, reload],
  );
  useOnTaskFinished(handleTaskFinished);

  const uploadDroppedFiles = async (dropped: File[]) => {
    if (!canWrite || dropped.length === 0 || dropUpload) return;
    dropCancelledRef.current = false;
    setActionError(null);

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
          setActionError(localizedErrorMessage(err, t));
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
      reload();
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
      setActionError(errorMessage(err));
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      if (deleteTarget.kind === 'file') {
        await api.deleteFile(poolName, deleteTarget.file.id);
        setSelectedFileIds((ids) => ids.filter((id) => id !== deleteTarget.file.id));
      } else {
        const res = await api.deleteFolderPrefix(poolName, deleteTarget.folder.prefix);
        setSelectedPrefixes((items) => items.filter((item) => item !== deleteTarget.folder.prefix));
        onNotify(
          renderWithCode(t('files.folderDeleted', { count: res.deleted_count }), {
            prefix: deleteTarget.folder.prefix,
          }),
        );
      }
      setDeleteTarget(null);
      reload();
      onChanged();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
    } finally {
      setDeleting(false);
    }
  };

  const handleConfirmBatchDelete = async () => {
    if (selectedCount === 0) return;
    setBatchDeleting(true);
    try {
      const res = await api.batchDeleteFiles(poolName, {
        file_ids: visibleFileIds,
        prefixes: visiblePrefixes,
      });
      setSelectedFileIds([]);
      setSelectedPrefixes([]);
      setBatchDeleteOpen(false);
      onNotify(t('files.batchDeleted', { count: res.deleted_count }));
      reload();
      onChanged();
    } catch (err: unknown) {
      setActionError(errorMessage(err));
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
  const visibleFileIds = selectableFileIds.filter((id) => selectedFileSet.has(id));
  const visiblePrefixes = selectablePrefixes.filter((p) => selectedPrefixSet.has(p));
  const selectedCount = visibleFileIds.length + visiblePrefixes.length;
  const allSelected = totalSelectable > 0 && selectedCount === totalSelectable;
  const someSelected = selectedCount > 0 && selectedCount < totalSelectable;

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
          <SearchTextField
            placeholder={t('files.searchPlaceholder')}
            ariaLabel={t('files.searchAria')}
            value={search}
            onChange={setSearch}
            sx={{
              width: { xs: '100%', sm: 220 },
              '& .MuiInputBase-root': { height: 36 },
            }}
          />
          <RefreshButton onClick={reload} disabled={loading} sx={{ height: 36 }} />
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

      <FeedbackAlert
        error={error}
        onClearError={() => {
          setActionError(null);
          clearError();
        }}
      />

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

        {listing && listing.total > filesPerPage && (
          <TablePagination
            component="div"
            count={listing.total}
            page={page}
            rowsPerPage={filesPerPage}
            rowsPerPageOptions={[]}
            showFirstButton
            showLastButton
            onPageChange={(_, next) => setPage(next)}
            labelDisplayedRows={({ from, to, count }) => t('files.range', { from, to, count })}
            getItemAriaLabel={(type) => t(`files.page.${type}`)}
          />
        )}

        <FileBrowserTable
          loading={listing === null && loading}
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
      </Box>

      <UploadFileDialog
        open={uploadOpen}
        poolName={poolName}
        currentPrefix={prefix}
        onClose={() => setUploadOpen(false)}
        onUploaded={(uploadedKey, task) => {
          trackTask(task, uploadedKey);
          onNotify(renderWithCode(t('upload.queued'), { key: uploadedKey }), true);
          reload();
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
          files: visibleFileIds.length,
          folders: visiblePrefixes.length,
        })}
        confirmLabel={t('common.delete')}
        loading={batchDeleting}
        onCancel={() => setBatchDeleteOpen(false)}
        onConfirm={() => void handleConfirmBatchDelete()}
      />
    </Box>
  );
}
