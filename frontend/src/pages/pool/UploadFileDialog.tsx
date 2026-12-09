import { useEffect, useRef, useState, type ChangeEvent, type DragEvent } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import { uploadPoolFile, type UploadHandle, type UploadProgress } from '../../api/client';
import type { Task } from '../../api/types';
import { useI18n } from '../../i18n/context';
import { useBlockNavigation } from '../../navigation/context';
import { formatBytes, formatPercent, formatSpeed } from '../../utils/format';
import { isAbortedError, localizedErrorMessage } from '../../utils/labels';
import { renderWithCode } from '../../utils/renderWithCode';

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
  const [uploading, setUploading] = useState(false);
  const [progress, setProgress] = useState<UploadProgress | null>(null);
  const [error, setError] = useState<string | null>(null);
  const handleRef = useRef<UploadHandle | null>(null);

  useBlockNavigation(uploading);

  useEffect(
    () => () => {
      handleRef.current?.abort();
    },
    [],
  );

  useEffect(() => {
    if (!open) return;
    setSelectedFile(null);
    setObjectKey(currentPrefix);
    setDragging(false);
    setUploading(false);
    setProgress(null);
    setError(null);
    handleRef.current = null;
  }, [open, currentPrefix]);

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
    setUploading(true);
    setError(null);
    setProgress({ loaded: 0, total: selectedFile.size, speedBps: 0 });
    const handle = uploadPoolFile(poolName, trimmedKey, selectedFile, (next) => {
      setProgress(next);
    });
    handleRef.current = handle;
    try {
      const res = await handle.promise;
      onUploaded(trimmedKey, res.task);
      onClose();
    } catch (err: unknown) {
      if (!isAbortedError(err)) {
        setError(localizedErrorMessage(err, t));
      }
    } finally {
      handleRef.current = null;
      setUploading(false);
    }
  };

  const pct = progress ? formatPercent(progress.loaded, progress.total) : 0;

  return (
    <Dialog open={open} onClose={uploading ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{t('upload.title', { pool: poolName })}</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          <Typography variant="caption" color="text.secondary">
            {t('upload.note')}
          </Typography>
          {error && <Alert severity="error">{error}</Alert>}

          <Box
            onDragOver={onDragOver}
            onDragLeave={onDragLeave}
            onDrop={onDrop}
            sx={{
              p: 2.5,
              border: '2px dashed',
              borderColor: dragging ? 'primary.main' : 'divider',
              borderRadius: 1.5,
              bgcolor: dragging ? 'action.hover' : 'transparent',
              textAlign: 'center',
              transition: 'border-color 150ms ease, background-color 150ms ease',
            }}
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
                sx={{ overflowWrap: 'anywhere', wordBreak: 'break-word', maxWidth: '100%' }}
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
          />

          {uploading && progress && (
            <Box>
              <LinearProgress
                variant="determinate"
                value={pct}
                sx={{ height: 8, borderRadius: 99, mb: 0.75 }}
              />
              <Typography variant="caption" color="text.secondary">
                {t('upload.uploading', {
                  loaded: formatBytes(progress.loaded),
                  total: formatBytes(progress.total),
                  speed: formatSpeed(progress.speedBps),
                })}
              </Typography>
            </Box>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        {uploading ? (
          <Button color="warning" onClick={() => handleRef.current?.abort()}>
            {t('upload.cancelUpload')}
          </Button>
        ) : (
          <Button onClick={onClose}>{t('common.cancel')}</Button>
        )}
        <Button
          variant="contained"
          onClick={() => void handleStart()}
          disabled={uploading || !selectedFile || !objectKey.trim()}
        >
          {t('upload.startButton')}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
