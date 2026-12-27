import type { ReactNode } from 'react';
import AppBar from '@mui/material/AppBar';
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Toolbar from '@mui/material/Toolbar';
import Typography from '@mui/material/Typography';
import { useI18n } from '../i18n/context';
import { getOctopusSurfaces } from '../theme/palette';
import { ThemeLangControls } from './ThemeLangControls';

// Align desktop brand logo consistently across LoginPage and AppShell.
export const SIDEBAR_BRAND_INSET = '20px';

export function BrandHeader({
  compact = false,
  hideTitleOnUltraNarrow = false,
}: {
  compact?: boolean;
  hideTitleOnUltraNarrow?: boolean;
}) {
  const { t } = useI18n();
  const iconSize = compact ? 22 : 24;
  return (
    <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
      <Box
        component="img"
        src="/favicon.svg"
        alt=""
        sx={{ width: iconSize, height: iconSize, flexShrink: 0, display: 'block' }}
      />
      <Typography
        variant={compact ? 'subtitle1' : 'h6'}
        color="text.primary"
        noWrap
        sx={{
          fontWeight: 700,
          letterSpacing: '-0.025em',
          lineHeight: 1,
          ...(hideTitleOnUltraNarrow && {
            '@media (max-width: 359px)': {
              display: 'none',
            },
          }),
        }}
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
      sx={(theme) => ({
        borderBottom: 1,
        borderColor: 'divider',
        bgcolor: getOctopusSurfaces(theme).chrome,
      })}
    >
      <Toolbar
        variant="dense"
        disableGutters
        sx={{
          height: 52,
          minHeight: 52,
          pl: { xs: leading ? 1 : 1.5, sm: leading ? 1.5 : 2, md: SIDEBAR_BRAND_INSET },
          pr: { xs: 1, sm: 1.5, md: 2.5 },
          justifyContent: 'space-between',
          gap: { xs: 0.75, sm: 1.5 },
          minWidth: 0,
        }}
      >
        <Stack
          direction="row"
          spacing={{ xs: 0.75, sm: 1 }}
          useFlexGap
          alignItems="center"
          sx={{ minWidth: 0 }}
        >
          {leading}
          <BrandHeader hideTitleOnUltraNarrow={Boolean(leading)} />
        </Stack>

        <Stack
          direction="row"
          spacing={{ xs: 0.5, sm: 1 }}
          alignItems="center"
          sx={{ flexShrink: 0 }}
        >
          <ThemeLangControls />
          {trailing}
        </Stack>
      </Toolbar>
    </AppBar>
  );
}
