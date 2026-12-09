import { useState, type FormEvent } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import IconButton from '@mui/material/IconButton';
import InputAdornment from '@mui/material/InputAdornment';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import VisibilityOffOutlinedIcon from '@mui/icons-material/VisibilityOffOutlined';
import VisibilityOutlinedIcon from '@mui/icons-material/VisibilityOutlined';
import { ApiError } from '../api/client';
import { useAuth } from '../auth/context';
import { ThemeLangControls } from '../components/ThemeLangControls';
import { useI18n } from '../i18n/context';

export function LoginPage() {
  const { signIn } = useAuth();
  const { t } = useI18n();
  const [keyInput, setKeyInput] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!keyInput.trim()) return;
    setSubmitting(true);
    setError(null);
    try {
      await signIn(keyInput);
    } catch (err: unknown) {
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
        setError(t('auth.invalidKey'));
      } else {
        setError(err instanceof Error ? err.message : t('auth.invalidKey'));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Box
      sx={{
        minHeight: '100vh',
        bgcolor: 'background.default',
        display: 'flex',
        flexDirection: 'column',
      }}
    >
      <Box
        sx={{
          pl: 1.5,
          pr: 3,
          py: 2,
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
        }}
      >
        <Stack direction="row" spacing={0.75} alignItems="center">
          <Box
            component="img"
            src="/favicon.svg"
            alt=""
            sx={{ width: 28, height: 28, flexShrink: 0, display: 'block' }}
          />
          <Typography
            variant="h6"
            color="primary"
            sx={{ fontWeight: 800, letterSpacing: '-0.02em', lineHeight: 1 }}
          >
            {t('app.name')}
          </Typography>
        </Stack>
        <ThemeLangControls />
      </Box>

      <Box
        sx={{
          flex: 1,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          p: 2,
        }}
      >
        <Card sx={{ width: '100%', maxWidth: 440 }}>
          <CardContent sx={{ p: 3.5, '&:last-child': { pb: 3.5 } }}>
            <Stack spacing={2.5}>
              <Stack direction="row" spacing={1.25} alignItems="center">
                <LockOutlinedIcon color="primary" />
                <Box>
                  <Typography variant="h5">{t('auth.title')}</Typography>
                  <Typography variant="body2" color="text.secondary">
                    {t('auth.subtitle')}
                  </Typography>
                </Box>
              </Stack>

              {error && <Alert severity="error">{error}</Alert>}

              <Box component="form" onSubmit={(e) => void handleSubmit(e)}>
                <Stack spacing={2}>
                  <TextField
                    label={t('auth.apiKeyLabel')}
                    placeholder={t('auth.apiKeyPlaceholder')}
                    type={showKey ? 'text' : 'password'}
                    value={keyInput}
                    onChange={(e) => setKeyInput(e.target.value)}
                    fullWidth
                    autoFocus
                    disabled={submitting}
                    required
                    slotProps={{
                      input: {
                        endAdornment: (
                          <InputAdornment position="end">
                            <IconButton
                              edge="end"
                              size="small"
                              onClick={() => setShowKey((prev) => !prev)}
                              aria-label={showKey ? t('auth.hideKey') : t('auth.showKey')}
                            >
                              {showKey ? (
                                <VisibilityOffOutlinedIcon fontSize="small" />
                              ) : (
                                <VisibilityOutlinedIcon fontSize="small" />
                              )}
                            </IconButton>
                          </InputAdornment>
                        ),
                      },
                    }}
                  />
                  <Button
                    type="submit"
                    variant="contained"
                    size="large"
                    fullWidth
                    disabled={submitting || !keyInput.trim()}
                  >
                    {submitting ? t('auth.validating') : t('auth.signIn')}
                  </Button>
                </Stack>
              </Box>

              <Alert severity="info" variant="outlined">
                <Typography variant="caption">{t('auth.firstBootHint')}</Typography>
              </Alert>
            </Stack>
          </CardContent>
        </Card>
      </Box>
    </Box>
  );
}
