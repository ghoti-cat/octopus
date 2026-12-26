import type { ReactNode } from 'react';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Link from '@mui/material/Link';
import Stack from '@mui/material/Stack';
import TableCell from '@mui/material/TableCell';
import TableRow from '@mui/material/TableRow';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import CloudDownloadOutlinedIcon from '@mui/icons-material/CloudDownloadOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import FolderOutlinedIcon from '@mui/icons-material/FolderOutlined';
import InsertDriveFileOutlinedIcon from '@mui/icons-material/InsertDriveFileOutlined';
import type { FileRecord, FolderEntry } from '../../api/types';
import { DataTableCard } from '../../components/DataTableCard';
import { AvailabilityBadge } from '../../components/StatusChip';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../../theme/palette';
import { basenameOfKey, formatBytes, formatDateTime } from '../../utils/format';
import { formatCompressionSummary } from '../../utils/labels';
import type { FileSelectionModel } from './useFileSelection';

export type DeleteTarget =
  { kind: 'file'; file: FileRecord } | { kind: 'folder'; folder: FolderEntry };

interface FileBrowserViewState {
  loading: boolean;
  refreshing: boolean;
  folders: FolderEntry[];
  files: FileRecord[];
  prefix: string;
  search: string;
}

interface FileBrowserRowActions {
  canWrite: boolean;
  onOpenFolder: (folderPrefix: string) => void;
  onInspect: (fileId: string) => void;
  onRestore: (file: FileRecord) => void;
  onDelete: (target: DeleteTarget) => void;
}

interface FileBrowserTableProps {
  view: FileBrowserViewState;
  selection: FileSelectionModel;
  actions: FileBrowserRowActions;
  footer?: ReactNode;
}

const ROW_ACTION_BTN_SX = {
  height: 26,
  px: 0.875,
  py: 0,
  fontSize: '0.73rem',
  minWidth: 0,
} as const;

function SubtleInlineTag({ label }: { label: string }) {
  return (
    <Box
      component="span"
      sx={(theme) => ({
        display: 'inline-flex',
        alignItems: 'center',
        height: 19,
        px: 0.625,
        borderRadius: '4px',
        border: '1px solid',
        borderColor: getOctopusSurfaces(theme).border,
        bgcolor: getOctopusSurfaces(theme).recessed,
        color: 'text.secondary',
        fontSize: '0.6875rem',
        fontWeight: 600,
        fontVariantNumeric: 'tabular-nums',
        whiteSpace: 'nowrap',
        flexShrink: 0,
      })}
    >
      {label}
    </Box>
  );
}

export function FileBrowserTable({ view, selection, actions, footer }: FileBrowserTableProps) {
  const { locale, t } = useI18n();
  const { loading, refreshing, folders, files, prefix, search } = view;
  const { canWrite, onOpenFolder, onInspect, onRestore, onDelete } = actions;

  return (
    <DataTableCard
      loading={loading}
      refreshing={refreshing}
      empty={folders.length === 0 && files.length === 0}
      emptyMessage={t('files.empty')}
      footer={footer}
      head={
        <>
          {canWrite && (
            <TableCell padding="checkbox">
              <Checkbox
                size="small"
                checked={selection.allSelected}
                indeterminate={selection.someSelected}
                disabled={!selection.hasSelectable}
                inputProps={{ 'aria-label': t('files.selectAllAria') }}
                onChange={selection.toggleAll}
              />
            </TableCell>
          )}
          <TableCell>{t('files.col.name')}</TableCell>
          <TableCell align="right">{t('files.col.size')}</TableCell>
          <TableCell>{t('files.col.availability')}</TableCell>
          <TableCell>{t('files.col.storedAt')}</TableCell>
          <TableCell align="right">{t('common.actions')}</TableCell>
        </>
      }
    >
      {folders.map((folder) => (
        <TableRow
          key={folder.prefix}
          hover
          selected={selection.selectedPrefixSet.has(folder.prefix)}
        >
          {canWrite && (
            <TableCell padding="checkbox">
              <Checkbox
                size="small"
                checked={selection.selectedPrefixSet.has(folder.prefix)}
                inputProps={{
                  'aria-label': t('files.selectItemAria', { name: folder.prefix }),
                }}
                onClick={(e) => e.stopPropagation()}
                onChange={() => selection.toggleFolder(folder.prefix)}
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
                  gap: 0.625,
                  fontWeight: 600,
                  textAlign: 'left',
                  overflowWrap: 'anywhere',
                }}
              >
                <FolderOutlinedIcon sx={{ fontSize: 17 }} color="primary" />
                <span>{folder.name}/</span>
              </Link>
              <SubtleInlineTag label={t('files.folderSummary', { count: folder.file_count })} />
            </Stack>
          </TableCell>
          <TableCell
            align="right"
            sx={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}
          >
            {formatBytes(folder.total_bytes)}
          </TableCell>
          <TableCell sx={{ color: 'text.disabled' }}>—</TableCell>
          <TableCell sx={{ color: 'text.disabled' }}>—</TableCell>
          <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
            {canWrite && (
              <Button
                size="small"
                color="inherit"
                variant="outlined"
                startIcon={<DeleteOutlineIcon sx={{ fontSize: 14 }} />}
                aria-label={`${t('common.delete')} ${folder.prefix}`}
                onClick={() => onDelete({ kind: 'folder', folder })}
                sx={(theme) => ({
                  ...ROW_ACTION_BTN_SX,
                  color: 'text.secondary',
                  '&:hover': {
                    color: 'error.main',
                    borderColor: alpha(theme.palette.error.main, 0.5),
                    bgcolor: alpha(theme.palette.error.main, 0.08),
                  },
                })}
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
          <TableRow key={file.id} hover selected={selection.selectedFileSet.has(file.id)}>
            {canWrite && (
              <TableCell padding="checkbox">
                <Checkbox
                  size="small"
                  checked={selection.selectedFileSet.has(file.id)}
                  disabled={!selectable}
                  inputProps={{
                    'aria-label': t('files.selectItemAria', { name: file.object_key }),
                  }}
                  onChange={() => selection.toggleFile(file.id)}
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
                      gap: 0.625,
                      fontWeight: 500,
                      textAlign: 'left',
                      overflowWrap: 'anywhere',
                      wordBreak: 'break-word',
                    }}
                  >
                    <InsertDriveFileOutlinedIcon
                      sx={{ fontSize: 16, flexShrink: 0, color: 'text.secondary' }}
                    />
                    <span>{search ? file.object_key : basenameOfKey(file.object_key, prefix)}</span>
                  </Link>
                </Tooltip>
                {file.fragment_count > 1 && <SubtleInlineTag label={t('files.fragmented')} />}
              </Stack>
            </TableCell>
            <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
              <Typography
                variant="body2"
                sx={{ fontVariantNumeric: 'tabular-nums', fontSize: '0.8125rem' }}
              >
                {formatBytes(file.size_bytes)}
              </Typography>
              {file.compression && file.status === 'stored' && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  display="block"
                  sx={{ fontVariantNumeric: 'tabular-nums', fontSize: '0.7rem' }}
                >
                  {formatCompressionSummary(t, file, 'list')}
                </Typography>
              )}
            </TableCell>
            <TableCell sx={{ whiteSpace: 'nowrap' }}>
              <AvailabilityBadge file={file} />
            </TableCell>
            <TableCell
              sx={{
                whiteSpace: 'nowrap',
                fontFamily: MONO_FONT_FAMILY,
                fontVariantNumeric: 'tabular-nums',
                fontSize: '0.75rem',
                color: 'text.secondary',
              }}
            >
              {formatDateTime(file.stored_at ?? file.created_at, locale)}
            </TableCell>
            <TableCell align="right" sx={{ whiteSpace: 'nowrap' }}>
              <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                <Tooltip title={t('files.restoreTooltip')}>
                  <span tabIndex={!file.available || file.status !== 'stored' ? 0 : undefined}>
                    <Button
                      size="small"
                      color="inherit"
                      variant="outlined"
                      startIcon={<CloudDownloadOutlinedIcon sx={{ fontSize: 14 }} />}
                      aria-label={`${t('files.restore')} ${file.object_key}`}
                      disabled={!file.available || file.status !== 'stored'}
                      onClick={() => onRestore(file)}
                      sx={(theme) => ({
                        ...ROW_ACTION_BTN_SX,
                        color: 'text.primary',
                        '&:hover': {
                          color: 'primary.main',
                          borderColor: alpha(theme.palette.primary.main, 0.5),
                          bgcolor: alpha(theme.palette.primary.main, 0.08),
                        },
                      })}
                    >
                      {t('files.restore')}
                    </Button>
                  </span>
                </Tooltip>
                {canWrite && (
                  <Button
                    size="small"
                    color="inherit"
                    variant="outlined"
                    startIcon={<DeleteOutlineIcon sx={{ fontSize: 14 }} />}
                    aria-label={`${t('common.delete')} ${file.object_key}`}
                    onClick={() => onDelete({ kind: 'file', file })}
                    sx={(theme) => ({
                      ...ROW_ACTION_BTN_SX,
                      color: 'text.secondary',
                      '&:hover': {
                        color: 'error.main',
                        borderColor: alpha(theme.palette.error.main, 0.5),
                        bgcolor: alpha(theme.palette.error.main, 0.08),
                      },
                    })}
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
