import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { AuthProvider } from './auth/AuthProvider';
import { useAuth } from './auth/context';
import { AppShell } from './components/AppShell';
import { I18nProvider } from './i18n/I18nProvider';
import { NavigationGuardProvider } from './navigation/NavigationGuardProvider';
import { ApiKeysPage } from './pages/ApiKeysPage';
import { HardwarePage } from './pages/HardwarePage';
import { LoginPage } from './pages/LoginPage';
import { OperationLogsPage } from './pages/OperationLogsPage';
import { OverviewPage } from './pages/OverviewPage';
import { PoolsPage } from './pages/PoolsPage';
import { PoolDetailPage } from './pages/pool/PoolDetailPage';
import { TasksPage } from './pages/TasksPage';
import { TaskTrackerProvider } from './tasks/TaskTrackerProvider';
import { ThemeModeProvider } from './theme/ThemeModeProvider';

export function OctopusRoutes() {
  const { me, loading, isFullAccess } = useAuth();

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
        <Routes>
          <Route path="/" element={<OverviewPage />} />
          <Route path="/pools" element={<PoolsPage />} />
          <Route path="/pools/:poolName" element={<PoolDetailPage />} />
          <Route path="/tasks" element={<TasksPage />} />
          <Route
            path="/hardware"
            element={isFullAccess ? <HardwarePage /> : <Navigate to="/" replace />}
          />
          <Route
            path="/logs"
            element={isFullAccess ? <OperationLogsPage /> : <Navigate to="/" replace />}
          />
          <Route
            path="/keys"
            element={isFullAccess ? <ApiKeysPage /> : <Navigate to="/" replace />}
          />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </AppShell>
    </NavigationGuardProvider>
  );
}

export function App() {
  return (
    <I18nProvider>
      <ThemeModeProvider>
        <AuthProvider>
          <TaskTrackerProvider>
            <BrowserRouter>
              <OctopusRoutes />
            </BrowserRouter>
          </TaskTrackerProvider>
        </AuthProvider>
      </ThemeModeProvider>
    </I18nProvider>
  );
}
