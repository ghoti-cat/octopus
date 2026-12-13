import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import * as apiClient from '../api/client';
import { API_KEY_STORAGE_KEY } from '../auth/context';
import { jsonResponse, renderApp } from './testUtils';

const adminMe = {
  id: 'k1',
  name: 'Admin',
  key_prefix: 'oct_admi',
  role: 'full_access',
  permissions: [],
  created_at: '2026-12-08T00:00:00Z',
};

const poolDetailFixture = {
  pool: {
    id: 'p1',
    name: 'vm-backups',
    description: 'Proxmox VE nightly backups',
    compression: false,
    auto_evict_oldest: true,
    created_at: '2026-12-08T00:00:00Z',
    updated_at: '2026-12-08T00:00:00Z',
    tape_count: 2,
    file_count: 2,
    total_capacity_bytes: 200_000_000,
    used_bytes: 120_000_000,
    live_bytes: 70_000_000,
    dead_bytes: 50_000_000,
  },
  tapes: [
    {
      volume_tag: 'OCT001L6',
      pool_id: 'p1',
      pool_seq: 1,
      media_type: 'L6',
      status: 'full',
      capacity_bytes: 100_000_000,
      used_bytes: 95_000_000,
      live_bytes: 45_000_000,
      next_file_number: 5,
      location_type: 'slot',
      location_address: 1,
      last_seen_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
    },
    {
      volume_tag: 'OCT002L6',
      pool_id: 'p1',
      pool_seq: 2,
      media_type: 'L6',
      status: 'writable',
      capacity_bytes: 100_000_000,
      used_bytes: 25_000_000,
      live_bytes: 25_000_000,
      next_file_number: 2,
      location_type: 'slot',
      location_address: 2,
      last_seen_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
    },
  ],
};

function renderFileCatalog(count: number) {
  vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
  window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
  const keys = new Set(
    Array.from({ length: count }, (_, i) => `backup-${String(i + 1).padStart(3, '0')}`),
  );
  keys.add('pve/backup-old');
  const requests: URLSearchParams[] = [];
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const { pathname, searchParams } = new URL(String(input), 'http://localhost');
    if (pathname.endsWith('/auth/me')) return jsonResponse(adminMe);
    if (pathname.endsWith('/pools/vm-backups')) return jsonResponse(poolDetailFixture);
    if (pathname.endsWith('/folders/delete')) {
      keys.delete('pve/backup-old');
      return jsonResponse({ deleted_count: 1 });
    }
    if (init?.method === 'DELETE') {
      keys.delete(pathname.split('/').at(-1)!);
      return new Response(null, { status: 204 });
    }
    requests.push(searchParams);
    const prefix = searchParams.get('prefix') ?? '';
    const q = searchParams.get('q') ?? '';
    const offset = Number(searchParams.get('offset'));
    const limit = Number(searchParams.get('limit'));
    const matches = [...keys].filter((key) => key.startsWith(prefix) && key.includes(q));
    const grouped = searchParams.get('delimiter') === '/' && !prefix;
    const children = matches.filter((key) => !grouped || !key.includes('/'));
    const folders =
      children.length === matches.length
        ? []
        : [{ prefix: 'pve/', name: 'pve', file_count: 1, total_bytes: 1024 }];
    const files = children.slice(offset, offset + limit).map((key) => ({
      id: key,
      object_key: key,
      status: 'stored',
      available: true,
      size_bytes: 1024,
      fragment_count: 1,
      created_at: adminMe.created_at,
    }));
    return jsonResponse({ prefix, folders, files, total: children.length });
  });
  renderApp('/pools/vm-backups');
  return { keys, requests };
}

describe('pool detail workflows', () => {
  it('paginates files independently of folders and resets the page on search and navigation', async () => {
    const { requests } = renderFileCatalog(201);
    expect(await screen.findByText('Files 1–50 of 201')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText('Select pve/'));
    fireEvent.click(screen.getByLabelText('Last page'));
    expect(await screen.findByText('backup-201')).toBeInTheDocument();
    expect(screen.getByText('Files 201–201 of 201')).toBeInTheDocument();
    expect(screen.getByLabelText('Select pve/')).not.toBeChecked();
    expect(screen.queryByText(/Delete Selected/)).not.toBeInTheDocument();
    expect(requests.at(-1)?.get('offset')).toBe('200');

    const search = screen.getByLabelText('Search files by path');
    fireEvent.change(search, { target: { value: 'backup' } });
    expect(await screen.findByText('Files 1–50 of 202')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText('Last page'));
    expect(await screen.findByText('pve/backup-old')).toBeInTheDocument();
    expect(requests.at(-1)?.get('q')).toBe('backup');
    expect(requests.at(-1)?.get('offset')).toBe('200');

    fireEvent.change(search, { target: { value: '' } });
    await screen.findByText('Files 1–50 of 201');
    fireEvent.click(screen.getByLabelText('Last page'));
    fireEvent.click(await screen.findByText('pve/'));
    expect(await screen.findByText('backup-old')).toBeInTheDocument();
    expect(requests.at(-1)?.get('offset')).toBe('0');
    expect(screen.queryByLabelText('Next page')).not.toBeInTheDocument();
  });

  it('returns to the previous page after deleting the final file on the last page', async () => {
    renderFileCatalog(51);
    fireEvent.click(await screen.findByLabelText('Next page'));
    fireEvent.click(await screen.findByLabelText('Delete backup-051'));
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('backup-001')).toBeInTheDocument();
    expect(screen.queryByLabelText('Next page')).not.toBeInTheDocument();
  });

  it('removes individually deleted files and folders from a mixed selection even after recreation', async () => {
    const { keys } = renderFileCatalog(2);
    const user = userEvent.setup();
    await user.click(await screen.findByLabelText('Select all items on this page'));
    expect(screen.getByText('Delete Selected (3)')).toBeInTheDocument();
    for (const name of ['pve/', 'backup-001']) {
      await user.click(await screen.findByRole('button', { name: `Delete ${name}` }));
      await user.click(screen.getByRole('button', { name: 'Delete' }));
      await waitFor(() =>
        expect(screen.queryByLabelText(`Select ${name}`)).not.toBeInTheDocument(),
      );
    }
    keys.add('pve/backup-new');
    const browser = within(screen.getByTestId('file-browser-dropzone'));
    await user.click(await browser.findByRole('button', { name: 'Refresh' }));
    expect(await screen.findByLabelText('Select pve/')).not.toBeChecked();
    expect(screen.getByLabelText('Select backup-002')).toBeChecked();
    expect(screen.getByText('Delete Selected (1)')).toBeInTheDocument();
  });

  it('navigates pseudo-folder breadcrumbs and disables Restore on unavailable files', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
    const user = userEvent.setup();

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        if (url.includes('prefix=pve%2F')) {
          return Promise.resolve(
            jsonResponse({
              prefix: 'pve/',
              folders: [],
              files: [
                {
                  id: 'f1',
                  pool_id: 'p1',
                  pool_name: 'vm-backups',
                  object_key: 'pve/vm-101.vma.zst',
                  size_bytes: 20_000_000,
                  sha256: 'abc123',
                  content_type: 'application/zstd',
                  compression: false,
                  status: 'stored',
                  available: false,
                  unavailable_reason: 'missing_tape',
                  missing_volumes: ['OCT009L6'],
                  fragment_count: 2,
                  volume_tags: ['OCT001L6', 'OCT009L6'],
                  created_at: '2026-12-08T00:00:00Z',
                },
              ],
              total: 1,
            }),
          );
        }
        return Promise.resolve(
          jsonResponse({
            prefix: '',
            folders: [{ prefix: 'pve/', name: 'pve', file_count: 1, total_bytes: 20_000_000 }],
            files: [],
            total: 0,
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    const { router } = renderApp('/pools/vm-backups');

    const folderBtn = await screen.findByRole('button', { name: 'pve/' });
    await user.click(folderBtn);

    expect(await screen.findByText('vm-101.vma.zst')).toBeInTheDocument();
    // Only the "Stored" column header should match (no status chip next to filename).
    expect(screen.getAllByText('Stored')).toHaveLength(1);
    expect(screen.getByText('Unavailable')).toBeInTheDocument();
    expect(screen.getByText('OCT009L6')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restore pve/vm-101.vma.zst' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Delete pve/vm-101.vma.zst' })).toHaveTextContent(
      'Delete',
    );
    expect(new URLSearchParams(router.state.location.search).get('path')).toBe('pve/');

    // Browser Back steps back to the root folder instead of leaving the pool page.
    await act(async () => {
      await router.navigate(-1);
    });
    expect(await screen.findByRole('button', { name: 'pve/' })).toBeInTheDocument();
    expect(router.state.location.search).toBe('');
  });

  it('guards tab switch and sidebar navigation during active upload and aborts on confirm', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
    const user = userEvent.setup();

    let rejectUpload: ((err: unknown) => void) | null = null;
    const abortSpy = vi.fn(() => {
      rejectUpload?.(new apiClient.ApiError(0, 'aborted', 'Upload cancelled'));
    });
    vi.spyOn(apiClient, 'uploadPoolFile').mockImplementation(() => ({
      promise: new Promise((_resolve, reject) => {
        rejectUpload = reject;
      }),
      abort: abortSpy,
    }));

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (url.endsWith('/api/v1/pools')) {
        return Promise.resolve(jsonResponse({ pools: [poolDetailFixture.pool] }));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        return Promise.resolve(jsonResponse({ prefix: '', folders: [], files: [], total: 0 }));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools/vm-backups');

    const dropzone = await screen.findByTestId('file-browser-dropzone');
    const file = new File(['hello'], 'big-backup.vma.zst', { type: 'application/octet-stream' });
    fireEvent.drop(dropzone, { dataTransfer: { files: [file], types: ['Files'] } });

    expect(await screen.findByText(/Uploading big-backup\.vma\.zst/i)).toBeInTheDocument();

    // Switching tabs while uploading prompts confirmation; staying preserves upload.
    await user.click(screen.getByRole('tab', { name: /Tape Set/i }));
    expect(await screen.findByText('Leave while uploading?')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Stay' }));
    await waitFor(() => {
      expect(screen.queryByText('Leave while uploading?')).not.toBeInTheDocument();
    });
    expect(abortSpy).not.toHaveBeenCalled();

    // Clicking a sidebar nav link while uploading also prompts; confirming navigates and aborts.
    await user.click(screen.getByRole('link', { name: 'Storage Pools' }));
    expect(await screen.findByText('Leave while uploading?')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Leave & Cancel Upload' }));

    await waitFor(() => {
      expect(abortSpy).toHaveBeenCalledTimes(1);
    });
    expect(await screen.findByRole('button', { name: 'New Pool' })).toBeInTheDocument();
  });

  it('lists affected and spanned files before confirming tape removal from pool', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
    const user = userEvent.setup();
    let deleteConfirmedUrl = '';

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        return Promise.resolve(jsonResponse({ prefix: '', folders: [], files: [], total: 0 }));
      }
      if (url.endsWith('/api/v1/pools/vm-backups/tapes/OCT001L6/removal-impact')) {
        return Promise.resolve(
          jsonResponse({
            volume_tag: 'OCT001L6',
            requires_confirm: true,
            affected_files: [
              {
                id: 'f-spanned',
                pool_id: 'p1',
                pool_name: 'vm-backups',
                object_key: 'pve/spanned-backup.vma.zst',
                size_bytes: 80_000_000,
                sha256: 'deadbeef',
                content_type: 'application/zstd',
                compression: false,
                status: 'stored',
                available: true,
                unavailable_reason: '',
                missing_volumes: [],
                fragment_count: 2,
                volume_tags: ['OCT001L6', 'OCT002L6'],
                created_at: '2026-12-08T00:00:00Z',
              },
            ],
          }),
        );
      }
      if (
        method === 'DELETE' &&
        url.endsWith('/api/v1/pools/vm-backups/tapes/OCT001L6?confirm=true')
      ) {
        deleteConfirmedUrl = url;
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools/vm-backups');

    await user.click(await screen.findByRole('tab', { name: /Tape Set/i }));
    await user.click(await screen.findByRole('button', { name: 'Remove OCT001L6' }));

    expect(await screen.findByText('pve/spanned-backup.vma.zst')).toBeInTheDocument();
    expect(screen.getByText('Spanned (2 tapes)')).toBeInTheDocument();

    const confirmBtn = screen.getByRole('button', { name: 'Remove Cartridge' });
    expect(confirmBtn).toBeDisabled();

    await user.click(screen.getByRole('checkbox'));
    expect(confirmBtn).toBeEnabled();
    await user.click(confirmBtn);

    await waitFor(() => {
      expect(deleteConfirmedUrl).toBe('/api/v1/pools/vm-backups/tapes/OCT001L6?confirm=true');
    });
  });

  it('previews Reorganize Tapes dry-run plan and triggers reorganization', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
    const user = userEvent.setup();
    let triggeredForce: boolean | null = null;

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        return Promise.resolve(jsonResponse({ prefix: '', folders: [], files: [], total: 0 }));
      }
      if (url.includes('/api/v1/pools/vm-backups/reorganize/plan')) {
        const isForce = url.includes('force=true');
        return Promise.resolve(
          jsonResponse({
            pool_id: 'p1',
            pool_name: 'vm-backups',
            can_reorganize: true,
            strategy: isForce ? 'stage_min_source' : 'append_to_writable',
            zero_io_tapes: ['OCT003L6'],
            source_tapes: ['OCT001L6'],
            target_tapes: ['OCT002L6'],
            estimated_bytes_to_move: 45_000_000,
            estimated_bytes_reclaimed: 50_000_000,
            blank_tapes_freed: 1,
            proposed_pool_seq: ['OCT002L6', 'OCT001L6', 'OCT003L6'],
          }),
        );
      }
      if (method === 'POST' && url.endsWith('/api/v1/pools/vm-backups/reorganize')) {
        const parsed = JSON.parse(String(init?.body ?? '{}')) as { force?: boolean };
        triggeredForce = Boolean(parsed.force);
        return Promise.resolve(
          jsonResponse(
            {
              task: {
                id: 'task-reorg-1',
                type: 'reorganize_pool',
                status: 'queued',
                stage: 'queued',
                progress_bytes: 0,
                total_bytes: 45_000_000,
                speed_bps: 0,
                created_at: '2026-12-08T00:00:00Z',
                updated_at: '2026-12-08T00:00:00Z',
              },
              plan: {},
            },
            202,
          ),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools/vm-backups');

    await user.click(await screen.findByRole('tab', { name: /Tape Set/i }));
    const reorgButtons = await screen.findAllByRole('button', { name: 'Reorganize Tapes' });
    await user.click(reorgButtons[0]!);

    expect(await screen.findByText('Append to Writable Tape')).toBeInTheDocument();
    expect(screen.getByText('OCT003L6')).toBeInTheDocument();
    expect(screen.getByText('#1 OCT002L6')).toBeInTheDocument();

    await user.click(screen.getByRole('checkbox'));
    expect(await screen.findByText('Stage Smallest Tape & Rewrite')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Start Reorganization' }));

    await waitFor(() => {
      expect(triggeredForce).toBe(true);
    });
    expect(await screen.findByRole('link', { name: /View Task Queue/i })).toBeInTheDocument();
  });

  it('supports checkbox selection and batch delete of mixed folders and stored files', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');
    const user = userEvent.setup();
    let batchPayload: unknown = null;
    let deleted = false;

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (method === 'POST' && url.endsWith('/api/v1/pools/vm-backups/files/batch-delete')) {
        batchPayload = JSON.parse(String(init?.body ?? '{}'));
        deleted = true;
        return Promise.resolve(jsonResponse({ deleted_count: 2 }));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        if (deleted) {
          return Promise.resolve(jsonResponse({ prefix: '', folders: [], files: [], total: 0 }));
        }
        return Promise.resolve(
          jsonResponse({
            prefix: '',
            folders: [{ prefix: 'pve/', name: 'pve', file_count: 1, total_bytes: 20_000_000 }],
            files: [
              {
                id: 'f-stored',
                pool_id: 'p1',
                pool_name: 'vm-backups',
                object_key: 'readme.txt',
                size_bytes: 1024,
                sha256: 'abc',
                content_type: 'text/plain',
                compression: false,
                status: 'stored',
                available: true,
                unavailable_reason: '',
                missing_volumes: [],
                fragment_count: 1,
                volume_tags: ['OCT001L6'],
                created_at: '2026-12-08T00:00:00Z',
              },
              {
                id: 'f-staging',
                pool_id: 'p1',
                pool_name: 'vm-backups',
                object_key: 'uploading.bin',
                size_bytes: 2048,
                sha256: 'def',
                content_type: 'application/octet-stream',
                compression: false,
                status: 'staging',
                available: false,
                unavailable_reason: '',
                missing_volumes: [],
                fragment_count: 0,
                volume_tags: [],
                created_at: '2026-12-08T00:00:00Z',
              },
            ],
            total: 2,
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools/vm-backups');

    const folderCb = await screen.findByLabelText('Select pve/');
    const storedCb = screen.getByLabelText('Select readme.txt');
    const stagingCb = screen.getByLabelText('Select uploading.bin');
    expect(stagingCb).toBeDisabled();

    await user.click(folderCb);
    await user.click(storedCb);

    const batchBtn = screen.getByRole('button', { name: 'Delete Selected (2)' });
    await user.click(batchBtn);

    expect(await screen.findByText('Delete 2 selected item(s)?')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Delete' }));

    await waitFor(() => {
      expect(batchPayload).toEqual({
        file_ids: ['f-stored'],
        prefixes: ['pve/'],
      });
    });
    expect(await screen.findByText('Soft-deleted 2 file(s).')).toBeInTheDocument();
  });

  it('shows Uncompressed for incompressible files (1.00x or equal) and ratio only when > 1.00x', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    window.localStorage.setItem(API_KEY_STORAGE_KEY, 'oct_admin');

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(adminMe));
      if (url.endsWith('/api/v1/pools/vm-backups')) {
        return Promise.resolve(jsonResponse(poolDetailFixture));
      }
      if (url.includes('/api/v1/pools/vm-backups/files')) {
        return Promise.resolve(
          jsonResponse({
            prefix: '',
            folders: [],
            files: [
              {
                id: 'f-comp',
                pool_id: 'p1',
                pool_name: 'vm-backups',
                object_key: 'logs.txt',
                size_bytes: 20_000_000,
                stored_size_bytes: 10_000_000,
                sha256: 'aaa',
                content_type: 'text/plain',
                compression: true,
                status: 'stored',
                available: true,
                unavailable_reason: '',
                missing_volumes: [],
                fragment_count: 1,
                volume_tags: ['OCT001L6'],
                created_at: '2026-12-08T00:00:00Z',
              },
              {
                id: 'f-incomp',
                pool_id: 'p1',
                pool_name: 'vm-backups',
                object_key: 'art.procreate',
                size_bytes: 14_300_068,
                stored_size_bytes: 14_285_416,
                sha256: 'bbb',
                content_type: 'application/octet-stream',
                compression: true,
                status: 'stored',
                available: true,
                unavailable_reason: '',
                missing_volumes: [],
                fragment_count: 1,
                volume_tags: ['OCT001L6'],
                created_at: '2026-12-08T00:00:00Z',
              },
            ],
            total: 2,
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    renderApp('/pools/vm-backups');

    expect(await screen.findByText('logs.txt')).toBeInTheDocument();
    expect(screen.getByText(/Compressed .* · 2\.00x/)).toBeInTheDocument();
    expect(screen.getByText('art.procreate')).toBeInTheDocument();
    expect(screen.getByText('Uncompressed')).toBeInTheDocument();
    expect(screen.queryByText(/1\.00x/)).not.toBeInTheDocument();
  });
});
