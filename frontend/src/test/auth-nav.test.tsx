import { act, render, renderHook, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { OctopusRoutes } from '../App';
import { AuthProvider } from '../auth/AuthProvider';
import { API_KEY_STORAGE_KEY } from '../auth/context';
import { I18nProvider } from '../i18n/I18nProvider';
import { TaskTrackerProvider } from '../tasks/TaskTrackerProvider';
import { ThemeModeProvider } from '../theme/ThemeModeProvider';
import { usePollingQuery } from '../utils/usePollingQuery';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function renderWithAuth(initialPath = '/') {
  return render(
    <I18nProvider>
      <ThemeModeProvider>
        <AuthProvider>
          <TaskTrackerProvider>
            <MemoryRouter initialEntries={[initialPath]}>
              <OctopusRoutes />
            </MemoryRouter>
          </TaskTrackerProvider>
        </AuthProvider>
      </ThemeModeProvider>
    </I18nProvider>,
  );
}

const emptyOverview = {
  pools: [],
  drives: [],
  recent_tasks: [],
  staging: {
    path: '/var/lib/octopus/staging',
    free_bytes: 1000,
    total_bytes: 2000,
    staged_bytes: 0,
  },
  tape_counts: { total: 2, usable: 2, unsupported: 0, offline: 0 },
};

describe('role-based navigation', () => {
  it('shows Hardware & Tapes and API Keys links for full_access keys', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) {
        return Promise.resolve(
          jsonResponse({
            id: 'k1',
            name: 'Admin Key',
            key_prefix: 'oct_admi',
            role: 'full_access',
            permissions: [],
            created_at: '2026-12-08T00:00:00Z',
          }),
        );
      }
      if (url.endsWith('/api/v1/overview')) {
        return Promise.resolve(jsonResponse(emptyOverview));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderWithAuth('/');

    await waitFor(() => {
      expect(screen.getByText('Hardware & Tapes')).toBeInTheDocument();
    });
    expect(screen.getByRole('link', { name: 'Operation Logs' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'API Keys' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Storage Pools' })).toBeInTheDocument();
    expect(screen.getByText('Admin Key')).toBeInTheDocument();
    expect(screen.queryByText('oct_admi')).not.toBeInTheDocument();
    expect(screen.queryByText('Tape Library Management Console')).not.toBeInTheDocument();
  });

  it('hides admin navigation items for pool_scoped keys', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_scoped_key');

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) {
        return Promise.resolve(
          jsonResponse({
            id: 'k2',
            name: 'Backup Agent',
            key_prefix: 'oct_scop',
            role: 'pool_scoped',
            permissions: [
              { pool_id: 'p1', pool_name: 'vm-backups', can_read: true, can_write: false },
            ],
            created_at: '2026-12-08T00:00:00Z',
          }),
        );
      }
      if (url.endsWith('/api/v1/overview')) {
        return Promise.resolve(jsonResponse(emptyOverview));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderWithAuth('/');

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Storage Pools' })).toBeInTheDocument();
    });
    expect(screen.queryByText('Hardware & Tapes')).not.toBeInTheDocument();
    expect(screen.queryByText('Operation Logs')).not.toBeInTheDocument();
    expect(screen.queryByText('API Keys')).not.toBeInTheDocument();
  });

  it('omits the Full-access keys hint block on the login page', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    renderWithAuth('/');

    expect(await screen.findByText('Sign in to Octopus')).toBeInTheDocument();
    expect(screen.queryByText(/Full-access keys can manage hardware/i)).not.toBeInTheDocument();
  });

  it('polls sequentially without overlapping slow requests and aborts on unmount', async () => {
    vi.useFakeTimers();
    try {
      let inFlight = 0;
      let maxInFlight = 0;
      let calls = 0;
      let lastSignal: AbortSignal | null = null;
      let resolvePending: ((v: number) => void) | null = null;

      const fetcher = (signal: AbortSignal) => {
        calls += 1;
        inFlight += 1;
        maxInFlight = Math.max(maxInFlight, inFlight);
        lastSignal = signal;
        return new Promise<number>((resolve) => {
          resolvePending = (val: number) => {
            inFlight -= 1;
            resolve(val);
          };
        });
      };

      const { result, unmount } = renderHook(() => usePollingQuery(fetcher, 1000));
      expect(calls).toBe(1);

      // Advancing past several intervals while call #1 is still in-flight must not start call #2.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
      expect(calls).toBe(1);
      expect(maxInFlight).toBe(1);

      await act(async () => {
        resolvePending?.(42);
        await Promise.resolve();
      });
      expect(result.current.data).toBe(42);

      // Next poll schedules 1000ms after completion of call #1.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000);
      });
      expect(calls).toBe(2);

      unmount();
      expect(lastSignal).not.toBeNull();
      expect((lastSignal as AbortSignal | null)?.aborted).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });
});
