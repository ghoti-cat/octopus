import type { ReactNode } from 'react';
import AppBar from '@mui/material/AppBar';
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Toolbar from '@mui/material/Toolbar';
import Typography from '@mui/material/Typography';
import { useI18n } from '../i18n/context';
import { ThemeLangControls } from './ThemeLangControls';

export function BrandHeader({ compact = false }: { compact?: boolean }) {
  const { t } = useI18n();
  const iconSize = compact ? 24 : 26;
  return (
    <Stack direction="row" spacing={0.75} alignItems="center">
      <Box
        component="img"
        src="/favicon.svg"
        alt=""
        sx={{ width: iconSize, height: iconSize, flexShrink: 0, display: 'block' }}
      />
      <Typography
        variant={compact ? 'subtitle1' : 'h6'}
        color="primary"
        sx={{ fontWeight: 800, letterSpacing: '-0.02em', lineHeight: 1 }}
      >
        {t('app.name')}
      </Typography>
    </Stack>
  );
}

interface TopBarProps {
  leading?: ReactNode;
  trailing?: ReactNode;
}

export function TopBar({ leading, trailing }: TopBarProps) {
  return (
    <AppBar
      position="sticky"
      color="inherit"
      elevation={0}
      sx={{
        borderBottom: 1,
        borderColor: 'divider',
        bgcolor: 'background.paper',
      }}
    >
      <Toolbar
        variant="dense"
        disableGutters
        sx={{
          height: 56,
          minHeight: 56,
          pl: 1.5,
          pr: { xs: 2, md: 2.5 },
          justifyContent: 'space-between',
          gap: 1.5,
        }}
      >
        <Stack direction="row" spacing={1} alignItems="center">
          {leading}
          <BrandHeader />
        </Stack>

        <Stack direction="row" spacing={1.25} alignItems="center">
          <ThemeLangControls />
          {trailing}
        </Stack>
      </Toolbar>
    </AppBar>
  );
}
