import type { ReactNode } from 'react';
import { act, renderHook, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { TaskStatus } from '../api/types';
import { AuthProvider } from '../auth/AuthProvider';
import { API_KEY_STORAGE_KEY } from '../auth/context';
import { TRACKED_TASKS_STORAGE_KEY, type TrackedTaskItem, useTaskTracker } from '../tasks/context';
import { TaskTrackerProvider } from '../tasks/TaskTrackerProvider';
import { usePollingQuery } from '../utils/usePollingQuery';
import { jsonResponse, renderApp } from './testUtils';

const emptyOverview = {
  pools: [],
  drives: [],
  active_task_count: 0,
  recent_tasks: [],
  staging: {
    path: '/var/lib/octopus/staging',
    free_bytes: 1000,
    total_bytes: 2000,
    staged_bytes: 0,
  },
  tape_counts: { total: 2, usable: 2, assigned: 1, idle: 1, unsupported: 0, offline: 0 },
};

function TrackerTestWrapper({ children }: { children: ReactNode }) {
  return (
    <AuthProvider>
      <TaskTrackerProvider>{children}</TaskTrackerProvider>
    </AuthProvider>
  );
}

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

    renderApp('/');

    await waitFor(() => {
      expect(screen.getByText('Tape Library')).toBeInTheDocument();
    });
    expect(screen.getByRole('link', { name: 'Operation Logs' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'API Keys' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Storage Pools' })).toBeInTheDocument();
    expect(screen.getByText('Admin Key')).toBeInTheDocument();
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

    renderApp('/');

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Storage Pools' })).toBeInTheDocument();
    });
    expect(screen.queryByText('Tape Library')).not.toBeInTheDocument();
    expect(screen.queryByText('Operation Logs')).not.toBeInTheDocument();
    expect(screen.queryByText('API Keys')).not.toBeInTheDocument();
    // Drive Bays card is hidden for pool_scoped keys when drives list is empty.
    expect(screen.queryByText('Drive Bays')).not.toBeInTheDocument();
  });

  it('shows pool capacity above drives and summarizes the cartridge distribution', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');

    const richOverview = {
      pools: [
        {
          id: 'p1',
          name: 'vm-backups',
          description: '',
          compression: true,
          auto_evict_oldest: false,
          created_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
          tape_count: 2,
          file_count: 10,
          total_capacity_bytes: 2_000_000_000,
          used_bytes: 500_000_000,
          live_bytes: 400_000_000,
          logical_live_bytes: 1_073_741_824, // 1.0 GiB
          dead_bytes: 100_000_000,
        },
        {
          id: 'p2',
          name: 'cctv',
          description: '',
          compression: false,
          auto_evict_oldest: true,
          created_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
          tape_count: 1,
          file_count: 5,
          total_capacity_bytes: 1_000_000_000,
          used_bytes: 1_073_741_824,
          live_bytes: 1_073_741_824, // 1.0 GiB
          dead_bytes: 0,
        },
      ],
      drives: [
        {
          id: 'drive-0',
          changer_address: 0,
          device: '/dev/nst0',
          supported_media: ['L6'],
          loaded: true,
          volume_tag: 'OCT001L6',
          source_slot: 1,
          busy: false,
          task_id: '',
        },
      ],
      active_task_count: 27,
      recent_tasks: [],
      staging: {
        path: '/var/lib/octopus/staging',
        free_bytes: 1000,
        total_bytes: 2000,
        staged_bytes: 0,
      },
      tape_counts: { total: 5, usable: 4, assigned: 3, idle: 1, unsupported: 1, offline: 2 },
    };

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
        return Promise.resolve(jsonResponse(richOverview));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/');

    const poolsHeading = await screen.findByText('Pool Capacity Summary');
    const drivesHeading = screen.getByText('Drive Bays');
    expect(
      Boolean(
        poolsHeading.compareDocumentPosition(drivesHeading) & Node.DOCUMENT_POSITION_FOLLOWING,
      ),
    ).toBe(true);

    expect(screen.getByText('15 files · 2.0 GiB')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '27' })).toBeInTheDocument();
    expect(screen.getByText('4 usable · 1 idle · 1 unsupported')).toBeInTheDocument();

    const bar = screen.getByTestId('tape-counts-bar');
    const segKinds = Array.from(bar.querySelectorAll('[data-segment-kind]')).map((el) =>
      el.getAttribute('data-segment-kind'),
    );
    expect(segKinds).toEqual(['assigned', 'idle', 'unsupported']);
    expect(screen.getByText('2 tapes · 10 files')).toBeInTheDocument();
    expect(screen.getByText('/dev/nst0')).toBeInTheDocument();
    expect(screen.getByText('OCT001L6')).toBeInTheDocument();
    expect(screen.getByText('From Slot #1')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View all tapes' })).toHaveAttribute(
      'href',
      '/hardware',
    );
  });

  it('shows active tracked tasks oldest first above finished tasks after refresh', async () => {
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');
    const tracked = (id: string, status: TaskStatus, created_at: string): TrackedTaskItem => ({
      id,
      label: id,
      task: {
        id,
        type: 'archive',
        status,
        stage: status,
        progress_bytes: 0,
        total_bytes: 100,
        speed_bps: 0,
        created_at,
        updated_at: status === 'running' ? '2026-12-08T12:10:00Z' : created_at,
      },
    });
    window.localStorage.setItem(
      TRACKED_TASKS_STORAGE_KEY,
      JSON.stringify([
        tracked('latest.zip', 'queued', '2026-12-08T12:02:00.123456789Z'),
        tracked('failed.zip', 'failed', '2026-12-08T12:00:00Z'),
        tracked('running.zip', 'running', '2026-12-08T12:01:00Z'),
        tracked('next.zip', 'queued', '2026-12-08T12:02:00.1234Z'),
      ]),
    );
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) =>
      String(input).endsWith('/auth/me')
        ? jsonResponse({ role: 'full_access', name: 'Admin', permissions: [] })
        : jsonResponse(emptyOverview),
    );

    renderApp('/');
    const labels = await screen.findAllByTitle(/\.zip$/);
    expect(labels.map((label) => label.textContent)).toEqual([
      'running.zip',
      'next.zip',
      'latest.zip',
      'failed.zip',
    ]);
    expect(screen.getByTestId('nav-active-tasks-badge')).toHaveTextContent('3');
  });

  it('preserves tracked tasks across refresh while auth validates, supports dock collapse and history view', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_scoped_key');
    window.localStorage.setItem(
      TRACKED_TASKS_STORAGE_KEY,
      JSON.stringify([
        {
          id: 'task-failed-1',
          label: 'pve/broken.vma.zst',
          task: {
            id: 'task-failed-1',
            type: 'archive',
            object_key: 'pve/broken.vma.zst',
            status: 'failed',
            stage: 'failed',
            progress_bytes: 0,
            total_bytes: 100,
            speed_bps: 0,
            error_message: 'no writable tape',
            created_at: '2026-12-08T00:00:00Z',
            updated_at: '2026-12-08T00:00:00Z',
          },
        },
      ]),
    );

    const user = userEvent.setup();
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
              { pool_id: 'p1', pool_name: 'vm-backups', can_read: true, can_write: true },
            ],
            created_at: '2026-12-08T00:00:00Z',
          }),
        );
      }
      if (url.includes('/api/v1/tasks')) {
        return Promise.resolve(
          jsonResponse({
            tasks: [
              {
                id: 'task-failed-1',
                type: 'archive',
                object_key: 'pve/broken.vma.zst',
                status: 'failed',
                stage: 'failed',
                progress_bytes: 0,
                total_bytes: 100,
                speed_bps: 0,
                error_message: 'no writable tape',
                created_at: '2026-12-08T00:00:00Z',
                updated_at: '2026-12-08T00:00:00Z',
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/tasks');

    // Tracked task must survive refresh while AuthProvider validates!
    expect(await screen.findByLabelText('Tracked tasks')).toBeInTheDocument();
    expect(screen.getByText('pve/broken.vma.zst')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'History' })).toHaveAttribute(
      'href',
      '/tasks?view=history',
    );

    // Collapse hides cards without dropping tracked items from localStorage.
    await user.click(screen.getByRole('button', { name: 'Collapse' }));
    expect(screen.queryByText('pve/broken.vma.zst')).not.toBeInTheDocument();
    expect(window.localStorage.getItem(TRACKED_TASKS_STORAGE_KEY)).toContain('task-failed-1');

    // Switch TasksPage to Recent History to inspect failed tasks.
    await user.click(screen.getByRole('button', { name: 'Recent History' }));
    expect(await screen.findByText('pve/broken.vma.zst')).toBeInTheDocument();
    expect(screen.getByText('no writable tape')).toBeInTheDocument();
  });

  it('shows accurate Delete Pool confirmation copy and requires >=1 permission for pool_scoped API keys', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');
    const user = userEvent.setup();

    const poolFixture = {
      id: 'p1',
      name: 'vm-backups',
      description: 'Nightly backups',
      compression: true,
      auto_evict_oldest: false,
      created_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
      tape_count: 1,
      file_count: 0,
      total_capacity_bytes: 1_000_000,
      used_bytes: 0,
      live_bytes: 0,
      dead_bytes: 0,
    };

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
      if (url.endsWith('/api/v1/pools')) {
        return Promise.resolve(jsonResponse({ pools: [poolFixture] }));
      }
      if (url.endsWith('/api/v1/keys')) {
        return Promise.resolve(
          jsonResponse({
            keys: [
              {
                id: 'k1',
                name: 'Admin Key',
                key_prefix: 'oct_admi',
                role: 'full_access',
                permissions: [],
                created_at: '2026-12-08T00:00:00Z',
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools');
    expect(await screen.findByText('HW Compression')).toBeInTheDocument();
    expect(screen.queryByText('Auto-Evict FIFO')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    const deleteMsg = await screen.findByText(/All active files must be deleted first/i);
    expect(deleteMsg).toBeInTheDocument();
    expect(deleteMsg.querySelector('code')?.textContent).toBe('vm-backups');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));

    // Navigate to API Keys and verify prefix trailing ellipsis and zero-permission guard.
    await user.click(await screen.findByRole('link', { name: 'API Keys' }));
    expect(await screen.findByText('oct_admi...')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Create API Key' }));
    await user.type(screen.getByLabelText(/Key Name/i), 'ci-bot');
    expect(screen.getByRole('button', { name: 'Create' })).toBeDisabled();
    await user.click(screen.getByLabelText('vm-backups Read'));
    expect(screen.getByRole('button', { name: 'Create' })).toBeEnabled();
  });

  it('shows the sign-in page when no API key is stored', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    renderApp('/');

    expect(await screen.findByText('Sign in to Octopus')).toBeInTheDocument();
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

  it('pauses background polling while document is hidden and refreshes when visible', async () => {
    vi.useFakeTimers();
    try {
      let calls = 0;
      const fetcher = () => {
        calls += 1;
        return Promise.resolve(calls);
      };

      const { unmount } = renderHook(() => usePollingQuery(fetcher, 1000));
      await act(async () => {
        await Promise.resolve();
      });
      expect(calls).toBe(1);

      vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
      document.dispatchEvent(new Event('visibilitychange'));

      await act(async () => {
        await vi.advanceTimersByTimeAsync(4000);
      });
      expect(calls).toBe(1);

      vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'));
        await Promise.resolve();
      });
      expect(calls).toBe(2);
      unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  it('batches multiple active tracked task polls through listTasks', async () => {
    vi.useFakeTimers();
    try {
      window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');
      const requestedUrls: string[] = [];

      vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
        const url = String(input);
        requestedUrls.push(url);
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
        if (url.includes('/api/v1/tasks?limit=50')) {
          return Promise.resolve(
            jsonResponse({
              tasks: [
                {
                  id: 't1',
                  type: 'archive',
                  status: 'succeeded',
                  stage: 'completed',
                  progress_bytes: 10,
                  total_bytes: 10,
                  speed_bps: 0,
                  created_at: '2026-12-08T12:00:00Z',
                  updated_at: '2026-12-08T12:01:00Z',
                },
                {
                  id: 't2',
                  type: 'archive',
                  status: 'running',
                  stage: 'writing',
                  progress_bytes: 5,
                  total_bytes: 10,
                  speed_bps: 100,
                  created_at: '2026-12-08T12:00:00Z',
                  updated_at: '2026-12-08T12:01:00Z',
                },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({}, 404));
      });

      const { result, unmount } = renderHook(() => useTaskTracker(), {
        wrapper: TrackerTestWrapper,
      });
      await act(async () => {
        await Promise.resolve();
      });

      act(() => {
        for (const id of ['t1', 't2']) {
          result.current.trackTask({
            id,
            type: 'archive',
            status: 'running',
            stage: 'writing',
            progress_bytes: 0,
            total_bytes: 10,
            speed_bps: 0,
            created_at: '2026-12-08T12:00:00Z',
            updated_at: '2026-12-08T12:00:00Z',
          });
        }
      });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(1500);
      });

      expect(requestedUrls.some((u) => u.includes('/api/v1/tasks?limit=50'))).toBe(true);
      expect(requestedUrls.some((u) => u.endsWith('/api/v1/tasks/t1'))).toBe(false);
      expect(result.current.items.find((i) => i.id === 't1')?.task.status).toBe('succeeded');
      unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  it('auto-dismisses succeeded non-download and cancelled tracked tasks after 30s while keeping download_ready and failed tasks pinned', async () => {
    vi.useFakeTimers();
    try {
      const baseNow = new Date('2026-12-08T12:00:00Z').getTime();
      vi.setSystemTime(baseNow);
      window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin_key');

      // Pre-seed one already-expired succeeded task to verify mount pruning.
      window.localStorage.setItem(
        TRACKED_TASKS_STORAGE_KEY,
        JSON.stringify([
          {
            id: 'expired-1',
            label: 'old-sync',
            finishedAtMs: baseNow - 35_000,
            task: {
              id: 'expired-1',
              type: 'sync_hardware',
              status: 'succeeded',
              stage: 'completed',
              progress_bytes: 0,
              total_bytes: 0,
              speed_bps: 0,
              created_at: '2026-12-08T00:00:00Z',
              updated_at: '2026-12-08T00:00:00Z',
            },
          },
        ]),
      );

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
        return Promise.resolve(jsonResponse({}, 404));
      });

      const { result } = renderHook(() => useTaskTracker(), { wrapper: TrackerTestWrapper });
      await act(async () => {
        await Promise.resolve();
      });

      // Expired task must have been pruned on mount.
      expect(result.current.items).toHaveLength(0);

      const baseTask = {
        progress_bytes: 0,
        total_bytes: 0,
        speed_bps: 0,
        created_at: '2026-12-08T12:00:00Z',
        updated_at: '2026-12-08T12:00:00Z',
      };

      act(() => {
        result.current.trackTask({
          ...baseTask,
          id: 'done-sync',
          type: 'sync_hardware',
          status: 'succeeded',
          stage: 'completed',
        });
        result.current.trackTask({
          ...baseTask,
          id: 'cancelled-scan',
          type: 'scan_tape',
          status: 'cancelled',
          stage: 'cancelled',
        });
        result.current.trackTask({
          ...baseTask,
          id: 'ready-restore',
          type: 'restore',
          status: 'succeeded',
          stage: 'completed',
          download_ready: true,
        });
        result.current.trackTask({
          ...baseTask,
          id: 'failed-archive',
          type: 'archive',
          status: 'failed',
          stage: 'failed',
          error_message: 'tape full',
        });
      });

      expect(result.current.items.map((i) => i.id)).toEqual([
        'failed-archive',
        'ready-restore',
        'cancelled-scan',
        'done-sync',
      ]);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(29_999);
      });
      expect(result.current.items).toHaveLength(4);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(1);
      });
      expect(result.current.items.map((i) => i.id)).toEqual(['failed-archive', 'ready-restore']);
      const stored = window.localStorage.getItem(TRACKED_TASKS_STORAGE_KEY) ?? '';
      expect(stored).not.toContain('done-sync');
      expect(stored).not.toContain('cancelled-scan');
      expect(stored).toContain('ready-restore');
      expect(stored).toContain('failed-archive');
      // Dismissing 1 of 2 tasks keeps the remaining task and updated header count visible.
      act(() => {
        result.current.setAutoDismissPaused(true);
        result.current.trackTask({
          ...baseTask,
          id: 'paused-sync',
          type: 'sync_hardware',
          status: 'succeeded',
          stage: 'completed',
        });
      });

      // While paused, advancing past 30s does NOT dismiss.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(35_000);
      });
      expect(result.current.items.map((i) => i.id)).toContain('paused-sync');

      // Dismissing one sibling strictly removes only that item.
      act(() => {
        result.current.dismissTask('ready-restore');
      });
      expect(result.current.items.map((i) => i.id)).toEqual(['paused-sync', 'failed-archive']);

      // Resuming auto-dismiss grants a 3s grace period before removing expired item.
      act(() => {
        result.current.setAutoDismissPaused(false);
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(2_999);
      });
      expect(result.current.items.map((i) => i.id)).toEqual(['paused-sync', 'failed-archive']);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1);
      });
      expect(result.current.items.map((i) => i.id)).toEqual(['failed-archive']);
    } finally {
      vi.useRealTimers();
    }
  });
});
