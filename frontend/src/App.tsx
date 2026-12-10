import type { ReactNode } from 'react';
import { createBrowserRouter, RouterProvider } from 'react-router-dom';
import { AuthProvider } from './auth/AuthProvider';
import { I18nProvider } from './i18n/I18nProvider';
import { octopusRoutes } from './routes';
import { TaskTrackerProvider } from './tasks/TaskTrackerProvider';
import { ThemeModeProvider } from './theme/ThemeModeProvider';

export function AppProviders({ children }: { children: ReactNode }) {
  return (
    <I18nProvider>
      <ThemeModeProvider>
        <AuthProvider>
          <TaskTrackerProvider>{children}</TaskTrackerProvider>
        </AuthProvider>
      </ThemeModeProvider>
    </I18nProvider>
  );
}

const browserRouter = createBrowserRouter(octopusRoutes);

export function App() {
  return (
    <AppProviders>
      <RouterProvider router={browserRouter} />
    </AppProviders>
  );
}
