import { useState, type ReactNode } from 'react';
import { NavLink, useLocation } from 'react-router-dom';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Chip from '@mui/material/Chip';
import Divider from '@mui/material/Divider';
import Drawer from '@mui/material/Drawer';
import IconButton from '@mui/material/IconButton';
import List from '@mui/material/List';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import DashboardOutlinedIcon from '@mui/icons-material/DashboardOutlined';
import FolderCopyOutlinedIcon from '@mui/icons-material/FolderCopyOutlined';
import HistoryOutlinedIcon from '@mui/icons-material/HistoryOutlined';
import KeyOutlinedIcon from '@mui/icons-material/KeyOutlined';
import LogoutIcon from '@mui/icons-material/Logout';
import MenuIcon from '@mui/icons-material/Menu';
import MemoryOutlinedIcon from '@mui/icons-material/MemoryOutlined';
import PersonOutlineIcon from '@mui/icons-material/PersonOutline';
import SyncAltOutlinedIcon from '@mui/icons-material/SyncAltOutlined';
import { useAuth } from '../auth/context';
import { useI18n } from '../i18n/context';
import type { TranslationKey } from '../i18n/en';
import { useNavigationGuard } from '../navigation/context';
import { TaskToastStack } from './TaskToastStack';
import { ThemeLangControls } from './ThemeLangControls';

interface NavEntry {
  to: string;
  labelKey: TranslationKey;
  icon: ReactNode;
  adminOnly?: boolean;
}

const NAV_ENTRIES: NavEntry[] = [
  { to: '/', labelKey: 'nav.overview', icon: <DashboardOutlinedIcon fontSize="small" /> },
  { to: '/pools', labelKey: 'nav.pools', icon: <FolderCopyOutlinedIcon fontSize="small" /> },
  { to: '/tasks', labelKey: 'nav.tasks', icon: <SyncAltOutlinedIcon fontSize="small" /> },
  {
    to: '/hardware',
    labelKey: 'nav.hardware',
    icon: <MemoryOutlinedIcon fontSize="small" />,
    adminOnly: true,
  },
  {
    to: '/logs',
    labelKey: 'nav.logs',
    icon: <HistoryOutlinedIcon fontSize="small" />,
    adminOnly: true,
  },
  {
    to: '/keys',
    labelKey: 'nav.keys',
    icon: <KeyOutlinedIcon fontSize="small" />,
    adminOnly: true,
  },
];

function BrandHeader({ compact = false }: { compact?: boolean }) {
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

function SidebarNav({
  showBrand = false,
  onNavigate,
}: {
  showBrand?: boolean;
  onNavigate?: () => void;
}) {
  const { t } = useI18n();
  const { isFullAccess, me } = useAuth();
  const location = useLocation();

  const visibleEntries = NAV_ENTRIES.filter((item) => !item.adminOnly || isFullAccess);

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%', width: 248 }}>
      {showBrand && (
        <>
          <Box sx={{ pl: 1.5, pr: 2.5, height: 56, display: 'flex', alignItems: 'center' }}>
            <BrandHeader />
          </Box>
          <Divider />
        </>
      )}
      <List sx={{ px: 1.25, py: 1.5, flex: 1, overflowY: 'auto' }}>
        {visibleEntries.map((item) => {
          const active =
            item.to === '/'
              ? location.pathname === '/'
              : location.pathname === item.to || location.pathname.startsWith(`${item.to}/`);
          return (
            <ListItemButton
              key={item.to}
              component={NavLink}
              to={item.to}
              selected={active}
              onClick={onNavigate}
              sx={(theme) => ({
                borderRadius: 1.5,
                mb: 0.5,
                borderLeft: '3px solid transparent',
                '&.Mui-selected': {
                  bgcolor: alpha(theme.palette.primary.main, 0.14),
                  color: theme.palette.primary.main,
                  borderLeftColor: theme.palette.primary.main,
                  '& .MuiListItemIcon-root': { color: 'inherit' },
                  '&:hover': { bgcolor: alpha(theme.palette.primary.main, 0.22) },
                },
              })}
            >
              <ListItemIcon sx={{ minWidth: 27 }}>{item.icon}</ListItemIcon>
              <ListItemText
                primary={t(item.labelKey)}
                primaryTypographyProps={{ variant: 'body2', fontWeight: active ? 600 : 500 }}
              />
            </ListItemButton>
          );
        })}
      </List>
      {me && (
        <Box sx={{ px: 2, py: 1.5, borderTop: 1, borderColor: 'divider' }}>
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Stack direction="row" spacing={0.5} alignItems="center" sx={{ minWidth: 0, flex: 1 }}>
              <PersonOutlineIcon fontSize="small" color="action" sx={{ flexShrink: 0 }} />
              <Typography variant="body2" fontWeight={600} noWrap title={me.name}>
                {me.name}
              </Typography>
            </Stack>
            <Chip
              size="small"
              color={isFullAccess ? 'primary' : 'default'}
              variant="outlined"
              label={isFullAccess ? t('auth.roleFull') : t('auth.roleScoped')}
              sx={{ flexShrink: 0 }}
            />
          </Stack>
        </Box>
      )}
    </Box>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const { signOut } = useAuth();
  const { confirmNavigation } = useNavigationGuard();
  const [drawerOpen, setDrawerOpen] = useState(false);

  return (
    <Box
      sx={{
        display: 'flex',
        flexDirection: 'column',
        minHeight: '100vh',
        bgcolor: 'background.default',
      }}
    >
      <Paper
        component="header"
        square
        sx={{
          height: 56,
          pl: 1.5,
          pr: { xs: 2, md: 2.5 },
          borderBottom: 1,
          borderColor: 'divider',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 1.5,
          position: 'sticky',
          top: 0,
          zIndex: 1100,
          flexShrink: 0,
        }}
      >
        <Stack direction="row" spacing={1} alignItems="center">
          <IconButton
            size="small"
            aria-label={t('nav.openMenu')}
            onClick={() => setDrawerOpen(true)}
            sx={{ display: { xs: 'inline-flex', md: 'none' } }}
          >
            <MenuIcon />
          </IconButton>
          <BrandHeader />
        </Stack>

        <Stack direction="row" spacing={1.25} alignItems="center">
          <ThemeLangControls />
          <Tooltip title={t('auth.signOut')}>
            <IconButton
              size="small"
              onClick={() => confirmNavigation(signOut)}
              aria-label={t('auth.signOut')}
              color="inherit"
              sx={{ width: 32, height: 32 }}
            >
              <LogoutIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>
      </Paper>

      <Box sx={{ display: 'flex', flex: 1, minWidth: 0 }}>
        <Paper
          square
          sx={{
            display: { xs: 'none', md: 'block' },
            borderRight: 1,
            borderColor: 'divider',
            flexShrink: 0,
          }}
        >
          <Box sx={{ position: 'sticky', top: 56, height: 'calc(100vh - 56px)' }}>
            <SidebarNav />
          </Box>
        </Paper>

        <Drawer
          open={drawerOpen}
          onClose={() => setDrawerOpen(false)}
          sx={{ display: { xs: 'block', md: 'none' } }}
        >
          <SidebarNav showBrand onNavigate={() => setDrawerOpen(false)} />
        </Drawer>

        <Box
          component="main"
          sx={{
            p: { xs: 2, md: 3 },
            flex: 1,
            minWidth: 0,
            maxWidth: 1440,
            width: '100%',
            mx: 'auto',
          }}
        >
          {children}
        </Box>
      </Box>
      <TaskToastStack />
    </Box>
  );
}
