import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import { Navigate, Outlet } from 'react-router-dom';
import { useAuth } from '../auth/context';
import { NavigationGuardProvider } from '../navigation/NavigationGuardProvider';
import { LoginPage } from '../pages/LoginPage';
import { AppShell } from './AppShell';

export function RootLayout() {
  const { me, loading } = useAuth();

  if (loading) {
    return (
      <Box
        sx={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
        }}
      >
        <CircularProgress />
      </Box>
    );
  }

  if (!me) {
    return <LoginPage />;
  }

  return (
    <NavigationGuardProvider>
      <AppShell>
        <Outlet />
      </AppShell>
    </NavigationGuardProvider>
  );
}

export function RequireFullAccess({ children }: { children: ReactNode }) {
  const { isFullAccess } = useAuth();
  return isFullAccess ? <>{children}</> : <Navigate to="/" replace />;
}
