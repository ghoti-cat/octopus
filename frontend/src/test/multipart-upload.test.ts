import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setClientApiKey, uploadPoolFile } from '../api/client';

class MockXHR {
  static readonly requests: { method: string; url: string; size: number }[] = [];
  method = '';
  url = '';
  status = 200;
  statusText = 'OK';
  responseText = '';
  upload: { onprogress: ((e: ProgressEvent<EventTarget>) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;

  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }

  setRequestHeader() {}

  send(body: Blob) {
    MockXHR.requests.push({ method: this.method, url: this.url, size: body.size });
    const match = /\/parts\/(\d+)$/.exec(this.url);
    const partNumber = match ? Number(match[1]) : 1;
    this.upload.onprogress?.({
      loaded: body.size,
      total: body.size,
      lengthComputable: true,
    } as ProgressEvent<EventTarget>);
    this.responseText = JSON.stringify({
      part_number: partNumber,
      size_bytes: body.size,
      etag: `etag-${partNumber}`,
      uploaded_at: '2026-12-09T00:00:00Z',
    });
    this.onload?.();
  }

  abort() {
    this.onabort?.();
  }
}

describe('uploadPoolFile multipart', () => {
  beforeEach(() => {
    MockXHR.requests.length = 0;
    setClientApiKey('oct_test_key');
    vi.stubGlobal('XMLHttpRequest', MockXHR);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    setClientApiKey('');
  });

  it('uses multipart upload when file exceeds threshold', async () => {
    const fetchMock = vi.fn((input: string | URL | Request) => {
      let url: string;
      if (typeof input === 'string') {
        url = input;
      } else if (input instanceof URL) {
        url = input.toString();
      } else {
        url = input.url;
      }
      if (url.endsWith('/api/v1/pools/backups/uploads')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              id: 'up-1',
              pool_id: 'p-1',
              pool_name: 'backups',
              object_key: 'big.bin',
              content_type: 'application/octet-stream',
              part_count: 0,
              uploaded_bytes: 0,
              created_at: '2026-12-09T00:00:00Z',
              updated_at: '2026-12-09T00:00:00Z',
              expires_at: '2026-12-12T00:00:00Z',
            }),
            { status: 201 },
          ),
        );
      }
      if (url.endsWith('/api/v1/pools/backups/uploads/up-1/complete')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              task: { id: 't-1', type: 'archive', status: 'queued' },
              file: { id: 'f-1', object_key: 'big.bin', size_bytes: 25 },
            }),
            { status: 202 },
          ),
        );
      }
      return Promise.reject(new Error(`unexpected fetch: ${url}`));
    });
    vi.stubGlobal('fetch', fetchMock);

    const file = new File(['a'.repeat(25)], 'big.bin', { type: 'application/octet-stream' });
    const progressEvents: number[] = [];
    const handle = uploadPoolFile(
      'backups',
      'big.bin',
      file,
      (p) => progressEvents.push(p.loaded),
      { multipartThresholdBytes: 10, partSizeBytes: 10 },
    );

    const res = await handle.promise;
    expect(res.task.id).toBe('t-1');
    expect(res.file.id).toBe('f-1');
    expect(MockXHR.requests).toEqual([
      { method: 'PUT', url: '/api/v1/pools/backups/uploads/up-1/parts/1', size: 10 },
      { method: 'PUT', url: '/api/v1/pools/backups/uploads/up-1/parts/2', size: 10 },
      { method: 'PUT', url: '/api/v1/pools/backups/uploads/up-1/parts/3', size: 5 },
    ]);
    expect(progressEvents.at(-1)).toBe(25);
  });
});
