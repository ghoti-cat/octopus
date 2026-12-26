import { Navigate, type RouteObject } from 'react-router-dom';
import { RequireFullAccess, RootLayout } from './components/RouteLayout';
import { ApiKeysPage } from './pages/ApiKeysPage';
import { HardwarePage } from './pages/hardware/HardwarePage';
import { OperationLogsPage } from './pages/OperationLogsPage';
import { OverviewPage } from './pages/OverviewPage';
import { PoolsPage } from './pages/PoolsPage';
import { PoolDetailPage } from './pages/pool/PoolDetailPage';
import { TasksPage } from './pages/TasksPage';

export const octopusRoutes: RouteObject[] = [
  {
    path: '/',
    element: <RootLayout />,
    children: [
      { index: true, element: <OverviewPage /> },
      { path: 'pools', element: <PoolsPage /> },
      { path: 'pools/:poolName', element: <PoolDetailPage /> },
      { path: 'tasks', element: <TasksPage /> },
      {
        path: 'hardware',
        element: (
          <RequireFullAccess>
            <HardwarePage />
          </RequireFullAccess>
        ),
      },
      {
        path: 'logs',
        element: (
          <RequireFullAccess>
            <OperationLogsPage />
          </RequireFullAccess>
        ),
      },
      {
        path: 'keys',
        element: (
          <RequireFullAccess>
            <ApiKeysPage />
          </RequireFullAccess>
        ),
      },
      { path: '*', element: <Navigate to="/" replace /> },
    ],
  },
];
