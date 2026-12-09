import { useEffect, useState, type FormEvent } from 'react';
import Alert from '@mui/material/Alert';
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
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';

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
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName(editing?.name ?? '');
    setDescription(editing?.description ?? '');
    setCompression(editing?.compression ?? true);
    setAutoEvict(editing?.auto_evict_oldest ?? false);
    setError(null);
  }, [open, editing]);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setSaving(true);
    setError(null);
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
          });
      onSaved(saved);
      onClose();
    } catch (err: unknown) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onClose={saving ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{editing ? t('pools.form.editTitle') : t('pools.form.createTitle')}</DialogTitle>
      <form onSubmit={(e) => void handleSubmit(e)}>
        <DialogContent dividers>
          <Stack spacing={2.5}>
            {error && <Alert severity="error">{error}</Alert>}
            <TextField
              label={t('pools.form.nameLabel')}
              helperText={t('pools.form.nameHelper')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={Boolean(editing) || saving}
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
            <div>
              <FormControlLabel
                control={
                  <Switch
                    checked={compression}
                    onChange={(e) => setCompression(e.target.checked)}
                    disabled={saving}
                  />
                }
                label={t('pools.form.compressionLabel')}
              />
              <Typography variant="caption" color="text.secondary" display="block" sx={{ pl: 1 }}>
                {t('pools.form.compressionHelp')}
              </Typography>
            </div>
            <div>
              <FormControlLabel
                control={
                  <Switch
                    checked={autoEvict}
                    onChange={(e) => setAutoEvict(e.target.checked)}
                    disabled={saving}
                  />
                }
                label={t('pools.form.evictLabel')}
              />
              <Typography variant="caption" color="text.secondary" display="block" sx={{ pl: 1 }}>
                {t('pools.form.evictHelp')}
              </Typography>
            </div>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={saving}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" variant="contained" disabled={saving || (!editing && !name.trim())}>
            {editing ? t('common.save') : t('common.create')}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
