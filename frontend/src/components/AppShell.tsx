import { useState, type ReactNode } from 'react';
import { NavLink } from 'react-router-dom';
import { alpha } from '@mui/material/styles';
import Box from '@mui/material/Box';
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
import { useTaskTracker } from '../tasks/context';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';
import { isActiveTaskStatus } from '../utils/format';
import { StatusPill } from './StatusChip';
import { TaskToastStack } from './TaskToastStack';
import { BrandHeader, SIDEBAR_BRAND_INSET, TopBar } from './TopBar';

interface NavEntry {
  to: string;
  labelKey: TranslationKey;
  icon: ReactNode;
  section: 'storage' | 'admin';
  adminOnly?: boolean;
  showActiveTasksBadge?: boolean;
}

const NAV_ENTRIES: NavEntry[] = [
  {
    to: '/',
    labelKey: 'nav.overview',
    icon: <DashboardOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'storage',
  },
  {
    to: '/pools',
    labelKey: 'nav.pools',
    icon: <FolderCopyOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'storage',
  },
  {
    to: '/tasks',
    labelKey: 'nav.tasks',
    icon: <SyncAltOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'storage',
    showActiveTasksBadge: true,
  },
  {
    to: '/hardware',
    labelKey: 'nav.hardware',
    icon: <MemoryOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'admin',
    adminOnly: true,
  },
  {
    to: '/logs',
    labelKey: 'nav.logs',
    icon: <HistoryOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'admin',
    adminOnly: true,
  },
  {
    to: '/keys',
    labelKey: 'nav.keys',
    icon: <KeyOutlinedIcon sx={{ fontSize: 18 }} />,
    section: 'admin',
    adminOnly: true,
  },
];

function NavSectionHeader({ label, first = false }: { label: string; first?: boolean }) {
  return (
    <Typography
      variant="caption"
      color="text.disabled"
      sx={{
        display: 'block',
        px: 1.25,
        pt: first ? 0.5 : 1.25,
        pb: 0.5,
        fontSize: '0.675rem',
        fontWeight: 700,
        letterSpacing: '0.06em',
        textTransform: 'uppercase',
        userSelect: 'none',
      }}
    >
      {label}
    </Typography>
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
  const { items } = useTaskTracker();

  const activeTaskCount = items.filter((item) => isActiveTaskStatus(item.task.status)).length;
  const storageEntries = NAV_ENTRIES.filter((item) => item.section === 'storage');
  const adminEntries = isFullAccess ? NAV_ENTRIES.filter((item) => item.section === 'admin') : [];

  const renderEntry = (item: NavEntry) => (
    <ListItemButton
      key={item.to}
      component={NavLink}
      to={item.to}
      end={item.to === '/'}
      onClick={onNavigate}
      sx={(theme) => ({
        position: 'relative',
        borderRadius: '6px',
        minHeight: 36,
        py: 0.625,
        px: 1.25,
        mb: 0.375,
        color: 'text.secondary',
        '& .MuiListItemIcon-root': { color: 'text.secondary' },
        '& .MuiListItemText-primary': { fontWeight: 500, fontSize: '0.84375rem' },
        '&.active': {
          bgcolor: alpha(theme.palette.primary.main, theme.palette.mode === 'dark' ? 0.14 : 0.09),
          color: theme.palette.mode === 'dark' ? '#f8fafc' : theme.palette.primary.dark,
          '& .MuiListItemIcon-root': { color: theme.palette.primary.main },
          '& .MuiListItemText-primary': { fontWeight: 600 },
          '&::before': {
            content: '""',
            position: 'absolute',
            left: 0,
            top: 7,
            bottom: 7,
            width: 3,
            borderRadius: '0 2px 2px 0',
            bgcolor: theme.palette.primary.main,
          },
          '&:hover': {
            bgcolor: alpha(theme.palette.primary.main, theme.palette.mode === 'dark' ? 0.2 : 0.13),
          },
        },
      })}
    >
      <ListItemIcon sx={{ minWidth: 28 }}>{item.icon}</ListItemIcon>
      <ListItemText primary={t(item.labelKey)} />
      {item.showActiveTasksBadge && activeTaskCount > 0 && (
        <Box
          component="span"
          aria-hidden="true"
          data-testid="nav-active-tasks-badge"
          sx={(theme) => ({
            display: 'inline-flex',
            alignItems: 'center',
            justifyContent: 'center',
            minWidth: 20,
            height: 18,
            px: 0.625,
            ml: 0.75,
            borderRadius: '99px',
            bgcolor: alpha(theme.palette.info.main, theme.palette.mode === 'dark' ? 0.2 : 0.12),
            border: '1px solid',
            borderColor: alpha(theme.palette.info.main, 0.35),
            color:
              theme.palette.mode === 'dark' ? theme.palette.info.light : theme.palette.info.dark,
            fontFamily: MONO_FONT_FAMILY,
            fontVariantNumeric: 'tabular-nums',
            fontSize: '0.6875rem',
            fontWeight: 700,
            lineHeight: 1,
          })}
        >
          {activeTaskCount}
        </Box>
      )}
    </ListItemButton>
  );

  return (
    <Box
      sx={(theme) => ({
        display: 'flex',
        flexDirection: 'column',
        height: '100%',
        width: 240,
        bgcolor: getOctopusSurfaces(theme).chrome,
      })}
    >
      {showBrand && (
        <>
          <Box
            sx={{
              pl: SIDEBAR_BRAND_INSET,
              pr: 2,
              height: 56,
              display: 'flex',
              alignItems: 'center',
            }}
          >
            <BrandHeader />
          </Box>
          <Divider />
        </>
      )}

      <List sx={{ px: 1.25, py: 1.25, flex: 1, overflowY: 'auto' }}>
        <NavSectionHeader label={t('nav.section.storage')} first />
        {storageEntries.map(renderEntry)}

        {adminEntries.length > 0 && (
          <>
            <Box sx={{ mt: 1 }} />
            <NavSectionHeader label={t('nav.section.admin')} />
            {adminEntries.map(renderEntry)}
          </>
        )}
      </List>

      {me && (
        <Box
          sx={(theme) => ({
            px: 1.5,
            pt: 1.25,
            pb: 'calc(10px + env(safe-area-inset-bottom, 0px))',
            borderTop: 1,
            borderColor: 'divider',
            bgcolor: getOctopusSurfaces(theme).recessed,
          })}
        >
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0, flex: 1 }}>
              <PersonOutlineIcon sx={{ fontSize: 17, color: 'text.secondary', flexShrink: 0 }} />
              <Box sx={{ minWidth: 0 }}>
                <Typography variant="body2" fontWeight={600} noWrap title={me.name}>
                  {me.name}
                </Typography>
                {me.key_prefix && (
                  <Typography
                    variant="caption"
                    color="text.disabled"
                    display="block"
                    noWrap
                    sx={{ fontFamily: MONO_FONT_FAMILY, fontSize: '0.68rem', lineHeight: 1.2 }}
                  >
                    {me.key_prefix}…
                  </Typography>
                )}
              </Box>
            </Stack>
            <StatusPill
              tone={isFullAccess ? 'primary' : 'neutral'}
              dot={false}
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
        minHeight: '100dvh',
        bgcolor: 'background.default',
      }}
    >
      <TopBar
        leading={
          <IconButton
            size="small"
            aria-label={t('nav.openMenu')}
            onClick={() => setDrawerOpen(true)}
            sx={{ display: { xs: 'inline-flex', md: 'none' } }}
          >
            <MenuIcon fontSize="small" />
          </IconButton>
        }
        trailing={
          <Tooltip title={t('auth.signOut')}>
            <IconButton
              size="small"
              onClick={() => confirmNavigation(signOut)}
              aria-label={t('auth.signOut')}
              color="inherit"
              sx={(theme) => ({
                width: 28,
                height: 28,
                borderRadius: '6px',
                border: '1px solid',
                borderColor: getOctopusSurfaces(theme).border,
              })}
            >
              <LogoutIcon sx={{ fontSize: 16 }} />
            </IconButton>
          </Tooltip>
        }
      />

      <Box sx={{ display: 'flex', flex: 1, minWidth: 0 }}>
        <Paper
          square
          sx={(theme) => ({
            display: { xs: 'none', md: 'block' },
            borderRight: 1,
            borderColor: 'divider',
            bgcolor: getOctopusSurfaces(theme).chrome,
            flexShrink: 0,
          })}
        >
          <Box sx={{ position: 'sticky', top: 56, height: 'calc(100dvh - 56px)' }}>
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
            pt: { xs: 2, md: 3 },
            px: { xs: 2, md: 3 },
            pb: { xs: 'calc(16px + env(safe-area-inset-bottom, 0px))', md: 3 },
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
