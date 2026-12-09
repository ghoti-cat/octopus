import { useEffect, useRef, useState, type FormEvent } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import type { Pool } from '../api/types';
import { TapePickerList } from '../components/TapePickerList';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { useAvailableTapes } from '../utils/useAvailableTapes';

interface PoolFormDialogProps {
  open: boolean;
  editing: Pool | null;
  onClose: () => void;
  onSaved: (pool: Pool) => void;
}

export function PoolFormDialog({ open, editing, onClose, onSaved }: PoolFormDialogProps) {
  const { t } = useI18n();
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [compression, setCompression] = useState(true);
  const [autoEvict, setAutoEvict] = useState(false);
  const [saving, setSaving] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const editingSnapshotRef = useRef<Pool | null>(editing);
  if (open) {
    editingSnapshotRef.current = editing;
  }
  const displayEditing = open ? editing : editingSnapshotRef.current;
  const {
    candidates,
    selected: selectedTapes,
    loading: loadingTapes,
    loadError,
    toggleTag: toggleTape,
  } = useAvailableTapes(open && !editing);
  const error = submitError ?? loadError;

  useEffect(() => {
    if (!open) return;
    setName(editing?.name ?? '');
    setDescription(editing?.description ?? '');
    setCompression(editing?.compression ?? true);
    setAutoEvict(editing?.auto_evict_oldest ?? false);
    setSubmitError(null);
  }, [open, editing]);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setSaving(true);
    setSubmitError(null);
    try {
      const saved = editing
        ? await api.updatePool(editing.name, {
            description,
            compression,
            auto_evict_oldest: autoEvict,
          })
        : await api.createPool({
            name: name.trim(),
            description: description.trim(),
            compression,
            auto_evict_oldest: autoEvict,
            volume_tags: selectedTapes.length > 0 ? selectedTapes : undefined,
          });
      onSaved(saved);
      onClose();
    } catch (err: unknown) {
      setSubmitError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onClose={saving ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>
        {displayEditing ? t('pools.form.editTitle') : t('pools.form.createTitle')}
      </DialogTitle>
      <form onSubmit={(e) => void handleSubmit(e)}>
        <DialogContent dividers>
          <Stack spacing={2.5}>
            {error && <Alert severity="error">{error}</Alert>}
            <TextField
              label={t('pools.form.nameLabel')}
              helperText={t('pools.form.nameHelper')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={Boolean(displayEditing) || saving}
              required
              fullWidth
            />
            <TextField
              label={t('pools.form.descLabel')}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              disabled={saving}
              multiline
              minRows={2}
              fullWidth
            />
            <FormControlLabel
              sx={{ alignItems: 'flex-start', m: 0 }}
              control={
                <Switch
                  checked={compression}
                  onChange={(e) => setCompression(e.target.checked)}
                  disabled={saving}
                  sx={{ mt: -0.5 }}
                />
              }
              label={
                <Box>
                  <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.35 }}>
                    {t('pools.form.compressionLabel')}
                  </Typography>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    display="block"
                    sx={{ mt: 0.25, lineHeight: 1.4 }}
                  >
                    {t('pools.form.compressionHelp')}
                  </Typography>
                </Box>
              }
            />
            <FormControlLabel
              sx={{ alignItems: 'flex-start', m: 0 }}
              control={
                <Switch
                  checked={autoEvict}
                  onChange={(e) => setAutoEvict(e.target.checked)}
                  disabled={saving}
                  sx={{ mt: -0.5 }}
                />
              }
              label={
                <Box>
                  <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.35 }}>
                    {t('pools.form.evictLabel')}
                  </Typography>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    display="block"
                    sx={{ mt: 0.25, lineHeight: 1.4 }}
                  >
                    {t('pools.form.evictHelp')}
                  </Typography>
                </Box>
              }
            />
            {!displayEditing && (
              <div>
                <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
                  {t('pools.form.tapesLabel')}
                </Typography>
                <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 1 }}>
                  {t('pools.form.tapesHelp')}
                </Typography>
                <TapePickerList
                  candidates={candidates}
                  selected={selectedTapes}
                  loading={loadingTapes}
                  disabled={saving}
                  maxHeight={220}
                  onToggle={toggleTape}
                />
              </div>
            )}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={saving}>
            {t('common.cancel')}
          </Button>
          <Button
            type="submit"
            variant="contained"
            disabled={saving || (!displayEditing && !name.trim())}
          >
            {displayEditing ? t('common.save') : t('common.create')}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
