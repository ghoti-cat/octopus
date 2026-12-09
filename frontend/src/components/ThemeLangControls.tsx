import Stack from '@mui/material/Stack';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import Tooltip from '@mui/material/Tooltip';
import DarkModeOutlinedIcon from '@mui/icons-material/DarkModeOutlined';
import LightModeOutlinedIcon from '@mui/icons-material/LightModeOutlined';
import SettingsBrightnessOutlinedIcon from '@mui/icons-material/SettingsBrightnessOutlined';
import { useI18n, type Locale } from '../i18n/context';
import { useThemeMode, type ThemeMode } from '../theme/context';

export function ThemeLangControls() {
  const { locale, setLocale, t } = useI18n();
  const { mode, setMode } = useThemeMode();

  const onThemeChange = (_: unknown, next: ThemeMode | null) => {
    if (next) {
      setMode(next);
    }
  };

  const onLocaleChange = (_: unknown, next: Locale | null) => {
    if (next) {
      setLocale(next);
    }
  };

  return (
    <Stack direction="row" spacing={1} alignItems="center">
      <ToggleButtonGroup
        size="small"
        exclusive
        value={mode}
        onChange={onThemeChange}
        aria-label={t('theme.label')}
      >
        <ToggleButton value="light" aria-label={t('theme.light')}>
          <Tooltip title={t('theme.light')}>
            <LightModeOutlinedIcon fontSize="small" />
          </Tooltip>
        </ToggleButton>
        <ToggleButton value="system" aria-label={t('theme.system')}>
          <Tooltip title={t('theme.system')}>
            <SettingsBrightnessOutlinedIcon fontSize="small" />
          </Tooltip>
        </ToggleButton>
        <ToggleButton value="dark" aria-label={t('theme.dark')}>
          <Tooltip title={t('theme.dark')}>
            <DarkModeOutlinedIcon fontSize="small" />
          </Tooltip>
        </ToggleButton>
      </ToggleButtonGroup>

      <ToggleButtonGroup
        size="small"
        exclusive
        value={locale}
        onChange={onLocaleChange}
        aria-label={t('lang.label')}
      >
        <ToggleButton value="en" aria-label={t('lang.en')} sx={{ px: 1.1, py: 0.5 }}>
          {t('lang.shortEn')}
        </ToggleButton>
        <ToggleButton value="zh" aria-label={t('lang.zh')} sx={{ px: 1.1, py: 0.5 }}>
          {t('lang.shortZh')}
        </ToggleButton>
      </ToggleButtonGroup>
    </Stack>
  );
}
