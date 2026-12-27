import { useState, type FormEvent } from 'react';
import { alpha } from '@mui/material/styles';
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
import InfoOutlinedIcon from '@mui/icons-material/InfoOutlined';
import KeyOutlinedIcon from '@mui/icons-material/KeyOutlined';
import VisibilityOffOutlinedIcon from '@mui/icons-material/VisibilityOffOutlined';
import VisibilityOutlinedIcon from '@mui/icons-material/VisibilityOutlined';
import { ApiError } from '../api/client';
import { useAuth } from '../auth/context';
import { TopBar } from '../components/TopBar';
import { useI18n } from '../i18n/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';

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
      sx={(theme) => {
        const isDark = theme.palette.mode === 'dark';
        const gridLine = isDark ? 'rgba(148, 163, 184, 0.045)' : 'rgba(15, 23, 42, 0.035)';
        return {
          minHeight: '100dvh',
          bgcolor: 'background.default',
          backgroundImage: `radial-gradient(circle at 50% 0%, ${alpha(
            theme.palette.primary.main,
            isDark ? 0.1 : 0.06,
          )}, transparent 52%), linear-gradient(${gridLine} 1px, transparent 1px), linear-gradient(90deg, ${gridLine} 1px, transparent 1px)`,
          backgroundSize: '100% 100%, 32px 32px, 32px 32px',
          display: 'flex',
          flexDirection: 'column',
        };
      }}
    >
      <TopBar />

      <Box
        sx={{
          flex: 1,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          p: 2,
        }}
      >
        <Card
          sx={(theme) => ({
            position: 'relative',
            overflow: 'hidden',
            width: '100%',
            maxWidth: 440,
            boxShadow: getOctopusSurfaces(theme).floatingShadow,
            '&::before': {
              content: '""',
              position: 'absolute',
              top: 0,
              left: 0,
              right: 0,
              height: 2,
              background: `linear-gradient(90deg, ${theme.palette.primary.main}, ${theme.palette.info.main})`,
            },
          })}
        >
          <CardContent
            sx={{ p: { xs: 2.5, sm: 3.5 }, '&:last-child': { pb: { xs: 2.5, sm: 3.5 } } }}
          >
            <Stack spacing={2.5}>
              <Stack direction="row" spacing={1.5} alignItems="center">
                <Box
                  sx={(theme) => ({
                    width: 40,
                    height: 40,
                    borderRadius: '8px',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    flexShrink: 0,
                    border: '1px solid',
                    borderColor: alpha(theme.palette.primary.main, 0.3),
                    bgcolor: alpha(theme.palette.primary.main, 0.1),
                    color: 'primary.main',
                  })}
                >
                  <KeyOutlinedIcon fontSize="small" />
                </Box>
                <Box sx={{ minWidth: 0 }}>
                  <Typography variant="h5">{t('auth.title')}</Typography>
                  <Typography variant="body2" color="text.secondary" sx={{ mt: 0.25 }}>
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
                    sx={{
                      '& .MuiInputBase-input': {
                        fontFamily: MONO_FONT_FAMILY,
                        fontSize: '0.875rem',
                        letterSpacing: showKey ? '0.015em' : '0.08em',
                      },
                    }}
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
                    loading={submitting}
                    disabled={!keyInput.trim()}
                  >
                    {t('auth.signIn')}
                  </Button>
                </Stack>
              </Box>

              <Box
                sx={(theme) => ({
                  p: 1.5,
                  borderRadius: '6px',
                  border: '1px solid',
                  borderColor: getOctopusSurfaces(theme).border,
                  bgcolor: getOctopusSurfaces(theme).recessed,
                })}
              >
                <Stack direction="row" spacing={1} alignItems="flex-start">
                  <InfoOutlinedIcon
                    sx={{ fontSize: 16, color: 'info.main', mt: '2px', flexShrink: 0 }}
                  />
                  <Typography variant="caption" color="text.secondary" sx={{ lineHeight: 1.45 }}>
                    {t('auth.firstBootHint')}
                  </Typography>
                </Stack>
              </Box>
            </Stack>
          </CardContent>
        </Card>
      </Box>
    </Box>
  );
}
