import { useEffect, useState, type ChangeEvent, type DragEvent } from 'react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import type { Task } from '../../api/types';
import { ModalDialog } from '../../components/ModalDialog';
import { useI18n } from '../../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../../theme/palette';
import { formatBytes, formatPercent, formatSpeed } from '../../utils/format';
import { renderWithCode } from '../../utils/renderWithCode';
import { usePoolUpload } from './usePoolUpload';

interface UploadFileDialogProps {
  open: boolean;
  poolName: string;
  currentPrefix: string;
  onClose: () => void;
  onUploaded: (objectKey: string, task: Task) => void;
}

export function UploadFileDialog({
  open,
  poolName,
  currentPrefix,
  onClose,
  onUploaded,
}: UploadFileDialogProps) {
  const { t } = useI18n();
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [objectKey, setObjectKey] = useState('');
  const [dragging, setDragging] = useState(false);

  const { uploading, activeUpload, uploadError, clearUploadError, cancelUpload, uploadFiles } =
    usePoolUpload(poolName);

  useEffect(() => {
    if (!open) return;
    setSelectedFile(null);
    setObjectKey(currentPrefix);
    setDragging(false);
    clearUploadError();
  }, [open, currentPrefix, clearUploadError]);

  const applyFile = (file: File | null) => {
    setSelectedFile(file);
    if (file) {
      setObjectKey(`${currentPrefix}${file.name}`);
    }
  };

  const onFilePick = (event: ChangeEvent<HTMLInputElement>) => {
    applyFile(event.target.files?.[0] ?? null);
  };

  const onDragOver = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    if (!uploading) setDragging(true);
  };

  const onDragLeave = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    setDragging(false);
  };

  const onDrop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    setDragging(false);
    if (uploading) return;
    applyFile(event.dataTransfer.files?.[0] ?? null);
  };

  const handleStart = async () => {
    const trimmedKey = objectKey.trim();
    if (!selectedFile || !trimmedKey) return;
    const completed = await uploadFiles([{ file: selectedFile, objectKey: trimmedKey }]);
    const first = completed[0];
    if (first) {
      onUploaded(first.objectKey, first.task);
      onClose();
    }
  };

  const progress = activeUpload?.progress ?? null;
  const pct = progress ? formatPercent(progress.loaded, progress.total) : 0;

  return (
    <ModalDialog
      open={open}
      title={t('upload.title', { pool: poolName })}
      busy={uploading}
      error={uploadError}
      onClose={onClose}
      actions={
        <>
          {uploading ? (
            <Button color="warning" onClick={cancelUpload}>
              {t('upload.cancelUpload')}
            </Button>
          ) : (
            <Button onClick={onClose}>{t('common.cancel')}</Button>
          )}
          <Button
            variant="contained"
            loading={uploading}
            onClick={() => void handleStart()}
            disabled={!selectedFile || !objectKey.trim()}
          >
            {t('upload.startButton')}
          </Button>
        </>
      }
    >
      <Stack spacing={2}>
        <Typography variant="caption" color="text.secondary">
          {t('upload.note')}
        </Typography>

        <Box
          onDragOver={onDragOver}
          onDragLeave={onDragLeave}
          onDrop={onDrop}
          sx={(theme) => ({
            p: 2.5,
            border: '1px dashed',
            borderColor: dragging ? 'primary.main' : getOctopusSurfaces(theme).borderStrong,
            borderRadius: '6px',
            bgcolor: dragging ? 'action.hover' : getOctopusSurfaces(theme).recessed,
            textAlign: 'center',
            transition: 'border-color 150ms ease, background-color 150ms ease',
          })}
        >
          <Stack spacing={1} alignItems="center">
            <Button
              component="label"
              variant="outlined"
              startIcon={<CloudUploadOutlinedIcon />}
              disabled={uploading}
            >
              {t('upload.chooseFile')}
              <input type="file" hidden onChange={onFilePick} />
            </Button>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{
                overflowWrap: 'anywhere',
                wordBreak: 'break-word',
                maxWidth: '100%',
                fontVariantNumeric: 'tabular-nums',
              }}
            >
              {selectedFile
                ? `${selectedFile.name} · ${formatBytes(selectedFile.size)}`
                : t('upload.dropHint')}
            </Typography>
          </Stack>
        </Box>

        <TextField
          label={t('upload.objectKeyLabel')}
          helperText={renderWithCode(t('upload.objectKeyHelper'), {
            sep: '/',
            example: 'pve/node1/vm-101.vma.zst',
          })}
          value={objectKey}
          onChange={(e) => setObjectKey(e.target.value)}
          disabled={uploading}
          fullWidth
          required
          sx={{ '& .MuiInputBase-input': { fontFamily: MONO_FONT_FAMILY, fontSize: '0.84rem' } }}
        />

        {uploading && progress && (
          <Box>
            <LinearProgress
              variant="determinate"
              value={pct}
              color="info"
              sx={{ height: 5, borderRadius: '3px', mb: 0.75 }}
            />
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ fontVariantNumeric: 'tabular-nums' }}
            >
              {t('upload.uploading', {
                loaded: formatBytes(progress.loaded),
                total: formatBytes(progress.total),
                speed: formatSpeed(progress.speedBps),
              })}
            </Typography>
          </Box>
        )}
      </Stack>
    </ModalDialog>
  );
}
