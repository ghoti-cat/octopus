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
    expect(screen.getByText('Slot 2')).toBeInTheDocument();
    expect(screen.getByText('Empty Slot').closest('.MuiChip-colorSecondary')).toBeTruthy();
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
    const freeEl = screen.getByText(/Free/i);
    const reclaimableEl = screen.getByText(/Reclaimable/i);
    expect(freeEl).toBeInTheDocument();
    expect(reclaimableEl).toBeInTheDocument();
    expect(
      Boolean(freeEl.compareDocumentPosition(reclaimableEl) & Node.DOCUMENT_POSITION_FOLLOWING),
    ).toBe(true);

    await user.click(screen.getByRole('button', { name: 'Load' }));

    await waitFor(() => {
      expect(loadPayload).toEqual({ slot: 1 });
    });
    expect(await screen.findByLabelText('Tracked tasks')).toBeInTheDocument();
    expect(screen.getByText('M0009KL5 → drive-0')).toBeInTheDocument();

    // Sync Hardware should also enqueue into the tracked task dock.
    await user.click(screen.getByRole('button', { name: 'Sync Hardware' }));
    expect(await screen.findByText('/dev/sg2')).toBeInTheDocument();
  });

  it('renders operation logs on /logs with enqueued status and localized system actor', async () => {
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
                status: 'enqueued',
                detail: 'slot=1 tape=M0009KL5',
                created_at: '2026-12-08T00:00:00Z',
              },
              {
                id: 2,
                actor_id: '',
                actor_name: 'system',
                action: 'task.archive',
                target_type: 'task',
                target_id: 'task-1',
                status: 'failed',
                detail: 'tape full',
                created_at: '2026-12-08T00:01:00Z',
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/logs');

    expect(await screen.findByText('Queue Load Tape')).toBeInTheDocument();
    expect(screen.getByText('Enqueued')).toBeInTheDocument();
    expect(screen.getByText('System')).toBeInTheDocument();
    expect(screen.getByText('slot=1 tape=M0009KL5')).toBeInTheDocument();
  });

  it('hides Delete for online damaged tapes, confirms Mark Damaged, and restores full on Clear Damaged', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_superadmin');
    const user = userEvent.setup();
    const patchedStatuses: Array<{ tag: string; status: string }> = [];

    const hwWithDamaged = {
      ...hardwareFixture,
      slots: [
        {
          address: 1,
          full: true,
          import_export: false,
          volume_tag: 'ONLINE01L6',
          media_type: 'L6',
          unsupported: false,
          capacity_bytes: 1_000_000,
        },
        {
          address: 2,
          full: true,
          import_export: false,
          volume_tag: 'ONLINE02L6',
          media_type: 'L6',
          unsupported: false,
          capacity_bytes: 1_000_000,
        },
      ],
      tapes: [
        {
          volume_tag: 'ONLINE01L6',
          pool_id: 'p1',
          pool_name: 'vm-backups',
          pool_seq: 1,
          media_type: 'L6',
          status: 'damaged',
          capacity_bytes: 1_000_000,
          used_bytes: 1_000_000,
          live_bytes: 1_000_000,
          dead_bytes: 0,
          next_file_number: 4,
          location_type: 'slot',
          location_address: 1,
          available: false,
          last_seen_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
        },
        {
          volume_tag: 'ONLINE02L6',
          pool_id: 'p1',
          pool_name: 'vm-backups',
          pool_seq: 2,
          media_type: 'L6',
          status: 'writable',
          capacity_bytes: 1_000_000,
          used_bytes: 200_000,
          live_bytes: 200_000,
          dead_bytes: 0,
          next_file_number: 2,
          location_type: 'slot',
          location_address: 2,
          available: true,
          last_seen_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
        },
        {
          volume_tag: 'OFFLINE9L6',
          pool_id: 'p1',
          pool_name: 'vm-backups',
          pool_seq: 3,
          media_type: 'L6',
          status: 'offline',
          capacity_bytes: 1_000_000,
          used_bytes: 500_000,
          live_bytes: 500_000,
          dead_bytes: 0,
          next_file_number: 3,
          location_type: 'offline',
          location_address: 0,
          available: false,
          last_seen_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
        },
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(superadminMe));
      if (url.endsWith('/api/v1/hardware')) return Promise.resolve(jsonResponse(hwWithDamaged));
      if (method === 'PATCH' && url.includes('/api/v1/tapes/')) {
        const tag = url.split('/').pop() ?? '';
        const body = JSON.parse(String(init?.body ?? '{}')) as { status: string };
        patchedStatuses.push({ tag, status: body.status });
        return Promise.resolve(jsonResponse({ volume_tag: tag, status: body.status }));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/hardware');

    expect(await screen.findByText('ONLINE01L6')).toBeInTheDocument();
    // All tapes in this fixture have dead_bytes === 0, so Reclaimable must be hidden.
    expect(screen.queryByText(/Reclaimable/i)).not.toBeInTheDocument();
    const actionButtons = screen.getAllByRole('button', { name: 'More tape actions' });
    expect(actionButtons).toHaveLength(3);

    // 1. Online damaged tape: Delete must NOT be shown; Clear Damaged restores 'full'.
    await user.click(actionButtons[0]!);
    expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
    await user.click(await screen.findByRole('menuitem', { name: 'Clear Damaged' }));
    await waitFor(() => {
      expect(patchedStatuses).toContainEqual({ tag: 'ONLINE01L6', status: 'full' });
    });

    // 2. Assigned writable tape: Mark Damaged must ask for confirmation first.
    await user.click(actionButtons[1]!);
    await user.click(await screen.findByRole('menuitem', { name: 'Mark Damaged' }));
    expect(await screen.findByText('Mark Cartridge ONLINE02L6 as Damaged?')).toBeInTheDocument();
    expect(patchedStatuses).not.toContainEqual({ tag: 'ONLINE02L6', status: 'damaged' });
    await user.click(screen.getByRole('button', { name: 'Mark Damaged' }));
    await waitFor(() => {
      expect(patchedStatuses).toContainEqual({ tag: 'ONLINE02L6', status: 'damaged' });
    });

    // 3. Offline tape: Delete IS available in the overflow menu.
    await user.click(actionButtons[2]!);
    expect(await screen.findByRole('menuitem', { name: 'Delete' })).toBeInTheDocument();
  });
});
