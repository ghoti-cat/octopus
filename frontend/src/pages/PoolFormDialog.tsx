import { useEffect, useState, type FormEvent } from 'react';
import Stack from '@mui/material/Stack';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { api } from '../api/client';
import type { Pool } from '../api/types';
import { ModalDialog } from '../components/ModalDialog';
import { OptionControlLabel } from '../components/OptionControlLabel';
import { TapePickerList } from '../components/TapePickerList';
import { useI18n } from '../i18n/context';
import { errorMessage } from '../utils/format';
import { useAvailableTapes } from '../utils/useAvailableTapes';
import { useRetainedValue } from '../utils/useRetainedValue';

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
  const displayEditing = useRetainedValue(editing, open);

  const {
    candidates,
    selected: selectedTapes,
    loading: loadingTapes,
    loadError,
    toggleTag: toggleTape,
  } = useAvailableTapes(open && !editing);
  const error = submitError ?? loadError;

  const editingId = editing?.id ?? null;

  useEffect(() => {
    if (!open) return;
    setName(editing?.name ?? '');
    setDescription(editing?.description ?? '');
    setCompression(editing?.compression ?? true);
    setAutoEvict(editing?.auto_evict_oldest ?? false);
    setSubmitError(null);
    // Re-initialize only when the dialog opens or switches to a different pool.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingId]);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setSaving(true);
    setSubmitError(null);
    try {
      const saved = editing
        ? await api.updatePool(editing.name, {
            description: description.trim(),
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
    <ModalDialog
      open={open}
      title={displayEditing ? t('pools.form.editTitle') : t('pools.form.createTitle')}
      busy={saving}
      error={error}
      confirmLabel={displayEditing ? t('common.save') : t('common.create')}
      confirmDisabled={!displayEditing && !name.trim()}
      onClose={onClose}
      onSubmit={(e) => void handleSubmit(e)}
    >
      <Stack spacing={2.5}>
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
        <OptionControlLabel
          control={
            <Switch
              checked={compression}
              onChange={(e) => setCompression(e.target.checked)}
              disabled={saving}
              sx={{ mt: -0.5 }}
            />
          }
          title={t('pools.form.compressionLabel')}
          description={t('pools.form.compressionHelp')}
        />
        <OptionControlLabel
          control={
            <Switch
              checked={autoEvict}
              onChange={(e) => setAutoEvict(e.target.checked)}
              disabled={saving}
              sx={{ mt: -0.5 }}
            />
          }
          title={t('pools.form.evictLabel')}
          description={t('pools.form.evictHelp')}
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
    </ModalDialog>
  );
}
