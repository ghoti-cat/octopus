import { useCallback, useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Breadcrumbs from '@mui/material/Breadcrumbs';
import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import Link from '@mui/material/Link';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import TablePagination from '@mui/material/TablePagination';
import Typography from '@mui/material/Typography';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import { api } from '../../api/client';
import type { FileRecord, Task } from '../../api/types';
import { useAuth } from '../../auth/context';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { FeedbackAlert } from '../../components/FeedbackAlert';
import { RefreshButton } from '../../components/RefreshButton';
import { SearchTextField } from '../../components/SearchTextField';
import { useI18n } from '../../i18n/context';
import { useOnTaskFinished, useTaskTracker } from '../../tasks/context';
import { MONO_FONT_FAMILY } from '../../theme/palette';
import {
  errorMessage,
  formatBytes,
  formatPercent,
  formatSpeed,
  splitBreadcrumbs,
} from '../../utils/format';
import { renderWithCode } from '../../utils/renderWithCode';
import { useDebouncedValue } from '../../utils/useDebouncedValue';
import { useAsyncQuery } from '../../utils/usePollingQuery';
import { FileBrowserTable, type DeleteTarget } from './FileBrowserTable';
import { FragmentDrawer } from './FragmentDrawer';
import { UploadFileDialog } from './UploadFileDialog';
import { useFileSelection } from './useFileSelection';
import { usePoolUpload } from './usePoolUpload';

interface PoolFileBrowserProps {
  poolName: string;
  onChanged: () => void;
  onNotify: (message: ReactNode, showTaskLink?: boolean) => void;
}

const FILES_PER_PAGE = 50;

function normalizeFolderPrefix(raw: string | null): string {
  if (!raw) return '';
  const segments = raw.split('/').filter((part) => part.length > 0);
  return segments.length > 0 ? `${segments.join('/')}/` : '';
}

function useFileListing(poolName: string, prefix: string, search: string) {
  const scopeKey = `${poolName}\0${prefix}\0${search}`;
  const [pagination, setPagination] = useState({ scopeKey, page: 0 });
  const page = pagination.scopeKey === scopeKey ? pagination.page : 0;

  const setPage = useCallback(
    (next: number) => {
      setPagination({ scopeKey, page: next });
    },
    [scopeKey],
  );

  const fetchFiles = useCallback(
    async (signal: AbortSignal) => {
      const response = await api.listPoolFiles(
        poolName,
        {
          prefix,
          delimiter: search ? '' : '/',
          q: search || undefined,
          limit: FILES_PER_PAGE,
          offset: page * FILES_PER_PAGE,
        },
        signal,
      );
      return { poolName, response };
    },
    [poolName, prefix, search, page],
  );

  const query = useAsyncQuery(fetchFiles);
  const listing = query.data?.poolName === poolName ? query.data.response : null;

  useEffect(() => {
    if (listing && page > 0 && page * FILES_PER_PAGE >= listing.total) {
      setPagination({
        scopeKey,
        page: Math.max(0, Math.ceil(listing.total / FILES_PER_PAGE) - 1),
      });
    }
  }, [listing, page, scopeKey]);

  return {
    listing,
    loading: query.loading,
    error: query.error,
    clearError: query.clearError,
    reload: query.reload,
    page,
    setPage,
    selectionScopeKey: `${scopeKey}\0${page}`,
  };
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
  const debouncedSearch = useDebouncedValue(search.trim(), 250);
  const [actionError, setActionError] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [inspectFileId, setInspectFileId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [batchDeleteOpen, setBatchDeleteOpen] = useState(false);
  const [batchDeleting, setBatchDeleting] = useState(false);
  const [draggingOver, setDraggingOver] = useState(false);
  const dragDepthRef = useRef(0);

  const {
    uploading: dropUploading,
    activeUpload: dropUpload,
    uploadError: dropUploadError,
    clearUploadError: clearDropUploadError,
    cancelUpload: handleCancelDropUpload,
    uploadFiles,
  } = usePoolUpload(poolName);

  const {
    listing,
    loading,
    error: queryError,
    clearError,
    reload,
    page,
    setPage,
    selectionScopeKey,
  } = useFileListing(poolName, prefix, debouncedSearch);

  const folders = listing?.folders ?? [];
  const files = listing?.files ?? [];
  const selection = useFileSelection(folders, files, selectionScopeKey);

  const error = actionError ?? dropUploadError ?? queryError;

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
    if (!canWrite || dropped.length === 0 || dropUploading) return;
    setActionError(null);

    const completed = await uploadFiles(
      dropped.map((file) => ({ file, objectKey: `${prefix}${file.name}` })),
      (item) => {
        trackTask(item.task, item.objectKey);
      },
    );

    if (completed.length > 0) {
      const lastKey = completed.at(-1)?.objectKey ?? '';
      const msg =
        completed.length === 1
          ? renderWithCode(t('upload.queued'), { key: lastKey })
          : t('upload.queuedMultiple', { count: completed.length });
      onNotify(msg, true);
      reload();
      onChanged();
    }
  };

  const hasDraggedFiles = (event: DragEvent<HTMLDivElement>): boolean =>
    Array.from(event.dataTransfer.types).includes('Files');

  const handleDragEnter = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite || dropUploading || !hasDraggedFiles(event)) return;
    event.preventDefault();
    dragDepthRef.current += 1;
    setDraggingOver(true);
  };

  const handleDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!canWrite || dropUploading || !hasDraggedFiles(event)) return;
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
        selection.removeFile(deleteTarget.file.id);
      } else {
        const res = await api.deleteFolderPrefix(poolName, deleteTarget.folder.prefix);
        selection.removeFolder(deleteTarget.folder.prefix);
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
    if (selection.selectedCount === 0) return;
    setBatchDeleting(true);
    try {
      const res = await api.batchDeleteFiles(poolName, {
        file_ids: selection.visibleFileIds,
        prefixes: selection.visiblePrefixes,
      });
      selection.clearSelection();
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
  const currentFolderLabel = prefix ? `/${prefix}` : t('files.root');

  const paginationFooter =
    listing && listing.total > FILES_PER_PAGE ? (
      <TablePagination
        component="div"
        count={listing.total}
        page={page}
        rowsPerPage={FILES_PER_PAGE}
        rowsPerPageOptions={[]}
        showFirstButton
        showLastButton
        onPageChange={(_, next) => setPage(next)}
        labelDisplayedRows={({ from, to, count }) => t('files.range', { from, to, count })}
        getItemAriaLabel={(type) => t(`files.page.${type}`)}
        sx={{
          '& .MuiTablePagination-toolbar': {
            flexWrap: 'wrap',
            justifyContent: 'flex-end',
            gap: 0.5,
            px: { xs: 1, sm: 2 },
            minHeight: 44,
          },
          '& .MuiTablePagination-spacer': {
            display: { xs: 'none', sm: 'block' },
          },
          '& .MuiTablePagination-actions': {
            ml: { xs: 0.5, sm: 2.5 },
          },
          '& .MuiTablePagination-displayedRows': {
            fontVariantNumeric: 'tabular-nums',
          },
        }}
      />
    ) : undefined;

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
        sx={{ minHeight: 38, mb: 2 }}
      >
        <Breadcrumbs
          aria-label={t('files.breadcrumbsAria')}
          sx={{
            minWidth: 0,
            lineHeight: 1.4,
            fontFamily: MONO_FONT_FAMILY,
            fontSize: '0.8125rem',
            '& .MuiBreadcrumbs-ol': { minWidth: 0 },
            '& .MuiBreadcrumbs-li': { minWidth: 0, overflowWrap: 'anywhere' },
          }}
        >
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
          {canWrite && selection.selectedCount > 0 && (
            <>
              <Button
                size="small"
                variant="contained"
                color="error"
                startIcon={<DeleteOutlineIcon fontSize="small" />}
                onClick={() => setBatchDeleteOpen(true)}
                sx={{ height: 34 }}
              >
                {t('files.batchDeleteButton', { count: selection.selectedCount })}
              </Button>
              <Button
                size="small"
                variant="text"
                onClick={selection.clearSelection}
                sx={{ height: 34 }}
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
              width: { xs: '100%', sm: 230 },
              '& .MuiInputBase-root': { height: 34 },
            }}
          />
          <RefreshButton onClick={reload} disabled={loading} sx={{ height: 34 }} />
          {canWrite && (
            <Button
              variant="contained"
              startIcon={<CloudUploadOutlinedIcon />}
              disabled={dropUploading}
              onClick={() => setUploadOpen(true)}
              sx={{ height: 34 }}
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
          clearDropUploadError();
          clearError();
        }}
      />

      {dropUpload && (
        <Paper
          variant="outlined"
          sx={{ p: 1.5, mb: 2, borderColor: 'info.main', borderRadius: '6px' }}
        >
          <Stack spacing={1}>
            <Stack
              direction="row"
              justifyContent="space-between"
              alignItems="center"
              spacing={1}
              flexWrap="wrap"
              useFlexGap
            >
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
                sx={{
                  flexShrink: 0,
                  fontFamily: MONO_FONT_FAMILY,
                  fontVariantNumeric: 'tabular-nums',
                }}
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
              color="info"
              value={formatPercent(dropUpload.progress.loaded, dropUpload.progress.total)}
              sx={{ height: 5, borderRadius: '3px' }}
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
              borderRadius: '8px',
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

        <FileBrowserTable
          view={{
            loading: listing === null && loading,
            refreshing: listing !== null && loading,
            folders,
            files,
            prefix,
            search: debouncedSearch,
          }}
          selection={selection}
          actions={{
            canWrite,
            onOpenFolder: navigateToPrefix,
            onInspect: setInspectFileId,
            onRestore: (file) => void handleRestore(file),
            onDelete: setDeleteTarget,
          }}
          footer={paginationFooter}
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
        title={t('files.batchDeleteTitle', { count: selection.selectedCount })}
        description={t('files.batchDeleteConfirm', {
          files: selection.visibleFileIds.length,
          folders: selection.visiblePrefixes.length,
        })}
        confirmLabel={t('common.delete')}
        loading={batchDeleting}
        onCancel={() => setBatchDeleteOpen(false)}
        onConfirm={() => void handleConfirmBatchDelete()}
      />
    </Box>
  );
}
