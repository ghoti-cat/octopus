import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { OctopusRoutes } from '../App';
import { AuthProvider } from '../auth/AuthProvider';
import { API_KEY_STORAGE_KEY } from '../auth/context';
import { I18nProvider } from '../i18n/I18nProvider';
import { TaskTrackerProvider } from '../tasks/TaskTrackerProvider';
import { ThemeModeProvider } from '../theme/ThemeModeProvider';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function renderApp(initialPath: string) {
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

const superadminMe = {
  id: 'k1',
  name: 'superadmin',
  key_prefix: 'oct_supe',
  role: 'full_access',
  permissions: [],
  created_at: '2026-12-08T00:00:00Z',
};

const hardwareFixture = {
  driver: 'linux',
  changer_device: '/dev/sg2',
  drives: [
    {
      id: 'drive-0',
      changer_address: 0,
      device: '/dev/nst0',
      supported_media: ['L6', 'L5'],
      loaded: false,
      volume_tag: '',
      source_slot: 0,
      busy: false,
      task_id: '',
    },
  ],
  slots: [
    {
      address: 1,
      full: true,
      import_export: false,
      volume_tag: 'M0009KL5',
      media_type: 'L5',
      unsupported: false,
      capacity_bytes: 1_500_000_000_000,
    },
    {
      address: 2,
      full: false,
      import_export: false,
      volume_tag: '',
      media_type: '',
      unsupported: false,
      capacity_bytes: 0,
    },
  ],
  tapes: [
    {
      volume_tag: 'M0009KL5',
      pool_id: '',
      pool_name: '',
      pool_seq: 0,
      media_type: 'L5',
      status: 'blank',
      capacity_bytes: 1_500_000_000_000,
      used_bytes: 300_000_000_000,
      live_bytes: 200_000_000_000,
      logical_live_bytes: 400_000_000_000,
      dead_bytes: 100_000_000_000,
      segments: [
        { kind: 'live', bytes: 100_000_000_000 },
        { kind: 'reclaimable', bytes: 100_000_000_000 },
        { kind: 'live', bytes: 100_000_000_000 },
      ],
      next_file_number: 3,
      location_type: 'slot',
      location_address: 1,
      available: true,
      last_seen_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
    },
  ],
};

describe('hardware slot actions, task tracker dock, and operation logs', () => {
  it('displays LTO-x media labels and queues async load into the bottom-right toast stack', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_superadmin');
    const user = userEvent.setup();
    let loadPayload: unknown = null;

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(superadminMe));
      if (url.endsWith('/api/v1/hardware')) return Promise.resolve(jsonResponse(hardwareFixture));
      if (method === 'POST' && url.endsWith('/api/v1/hardware/sync')) {
        return Promise.resolve(
          jsonResponse(
            {
              task: {
                id: 'task-sync-1',
                type: 'sync_hardware',
                status: 'queued',
                stage: 'queued',
                progress_bytes: 0,
                total_bytes: 0,
                speed_bps: 0,
                created_at: '2026-12-08T00:00:00Z',
                updated_at: '2026-12-08T00:00:00Z',
              },
            },
            202,
          ),
        );
      }
      if (method === 'POST' && url.endsWith('/api/v1/hardware/drives/drive-0/load')) {
        loadPayload = JSON.parse(String(init?.body ?? '{}'));
        return Promise.resolve(
          jsonResponse(
            {
              task: {
                id: 'task-load-1',
                type: 'load_tape',
                target_volume_tag: 'M0009KL5',
                volume_tag: 'M0009KL5',
                drive_id: 'drive-0',
                target_slot: 1,
                status: 'queued',
                stage: 'queued',
                progress_bytes: 0,
                total_bytes: 0,
                speed_bps: 0,
                created_at: '2026-12-08T00:00:00Z',
                updated_at: '2026-12-08T00:00:00Z',
              },
            },
            202,
          ),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/hardware');

    expect(await screen.findByText('Tape Slots')).toBeInTheDocument();
    expect(screen.getByText('Slot 1')).toBeInTheDocument();
    expect(screen.getByText('SN:')).toBeInTheDocument();
    expect(screen.getByText('M0009KL5')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Copy' })).not.toBeInTheDocument();
    expect(screen.getByText('LTO-6')).toBeInTheDocument();
    expect(screen.getAllByText('LTO-5').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('Blank')).toBeInTheDocument();

    // Scan and Mark Damaged live inside the overflow menu.
    expect(screen.queryByRole('button', { name: 'Scan' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'More tape actions' }));
    expect(await screen.findByRole('menuitem', { name: 'Scan' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Mark Damaged' })).toBeInTheDocument();
    await user.keyboard('{Escape}');

    // Verify physical segment distribution (live -> reclaimable -> live) & compression ratio.
    const track = screen.getByTestId('capacity-bar-track');
    const kinds = Array.from(track.querySelectorAll('[data-segment-kind]')).map((el) =>
      el.getAttribute('data-segment-kind'),
    );
    expect(kinds).toEqual(['live', 'reclaimable', 'live']);
    expect(screen.getByText(/Original/i)).toBeInTheDocument();
    expect(screen.getByText(/Reclaimable/i)).toBeInTheDocument();
    expect(screen.getByText(/Free/i)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Load' }));

    await waitFor(() => {
      expect(loadPayload).toEqual({ slot: 1 });
    });
    expect(await screen.findByLabelText('tracked-tasks-dock')).toBeInTheDocument();
    expect(screen.getByText('M0009KL5 → drive-0')).toBeInTheDocument();

    // Sync Hardware should also enqueue into the tracked task dock.
    await user.click(screen.getByRole('button', { name: 'Sync Hardware' }));
    expect(await screen.findByText('/dev/sg2')).toBeInTheDocument();
  });

  it('renders operation logs on /logs', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_superadmin');

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(superadminMe));
      if (url.includes('/api/v1/logs')) {
        return Promise.resolve(
          jsonResponse({
            logs: [
              {
                id: 1,
                actor_id: 'k1',
                actor_name: 'superadmin',
                action: 'hardware.load',
                target_type: 'drive',
                target_id: 'drive-0',
                status: 'succeeded',
                detail: 'slot=1 tape=M0009KL5',
                created_at: '2026-12-08T00:00:00Z',
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/logs');

    expect(await screen.findByText('Queue Load Tape')).toBeInTheDocument();
    expect(screen.getByText('slot=1 tape=M0009KL5')).toBeInTheDocument();
  });
});
