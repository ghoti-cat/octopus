import type {
  APIErrorBody,
  APIKey,
  AuthMe,
  CreateAPIKeyRequest,
  CreateAPIKeyResponse,
  FileListResponse,
  FileRecord,
  HardwareResponse,
  OperationLog,
  OverviewResponse,
  Pool,
  PoolDetailResponse,
  ReorganizePlan,
  ReorganizeResponse,
  Tape,
  TapeImpactResponse,
  TapeStatus,
  Task,
  UploadResponse,
} from './types';

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

let activeApiKey = '';

export function setClientApiKey(key: string): void {
  activeApiKey = key;
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'DELETE';
  body?: unknown;
  apiKey?: string;
  signal?: AbortSignal;
}

function parseApiError(
  status: number,
  statusText: string,
  rawText: string,
  fallbackCode: string,
): ApiError {
  let code = fallbackCode;
  let message = statusText || `HTTP ${status}`;
  if (rawText) {
    try {
      const parsed = JSON.parse(rawText) as APIErrorBody;
      if (parsed.error?.code) {
        code = parsed.error.code;
      }
      if (parsed.error?.message) {
        message = parsed.error.message;
      }
    } catch {
      // Response body was not JSON
    }
  }
  return new ApiError(status, code, message);
}

function buildQuery(params: Record<string, string | number | boolean | undefined>): string {
  const query = new URLSearchParams();
  for (const [key, val] of Object.entries(params)) {
    if (val !== undefined && val !== '') {
      query.set(key, String(val));
    }
  }
  const qs = query.toString();
  return qs ? `?${qs}` : '';
}

async function apiRequest<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', body, apiKey, signal } = options;
  const headers: Record<string, string> = {};
  const token = apiKey ?? activeApiKey;
  if (token) {
    headers['X-API-Key'] = token;
  }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }

  const response = await fetch(`/api/v1${path}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
    signal,
  });

  if (!response.ok) {
    const rawText = await response.text().catch(() => '');
    throw parseApiError(response.status, response.statusText, rawText, 'http_error');
  }

  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

function encodePath(segment: string): string {
  return encodeURIComponent(segment);
}

export interface UploadProgress {
  loaded: number;
  total: number;
  speedBps: number;
}

export interface UploadHandle {
  promise: Promise<UploadResponse>;
  abort: () => void;
}

export function uploadPoolFile(
  poolName: string,
  objectKey: string,
  file: File,
  onProgress: (progress: UploadProgress) => void,
): UploadHandle {
  const xhr = new XMLHttpRequest();
  const params = new URLSearchParams({
    key: objectKey,
    content_type: file.type || 'application/octet-stream',
  });
  const url = `/api/v1/pools/${encodePath(poolName)}/files?${params.toString()}`;
  const startedAt = Date.now();

  const promise = new Promise<UploadResponse>((resolve, reject) => {
    xhr.open('POST', url, true);
    if (activeApiKey) {
      xhr.setRequestHeader('X-API-Key', activeApiKey);
    }
    xhr.setRequestHeader('Content-Type', file.type || 'application/octet-stream');

    xhr.upload.onprogress = (event: ProgressEvent<EventTarget>) => {
      const elapsedSec = Math.max(0.05, (Date.now() - startedAt) / 1000);
      const total = event.lengthComputable ? event.total : file.size;
      onProgress({
        loaded: event.loaded,
        total,
        speedBps: Math.round(event.loaded / elapsedSec),
      });
    };

    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as UploadResponse);
        } catch {
          reject(new ApiError(xhr.status, 'invalid_json', 'Invalid response from server'));
        }
        return;
      }
      reject(parseApiError(xhr.status, xhr.statusText, xhr.responseText, 'upload_failed'));
    };

    xhr.onerror = () => {
      reject(new ApiError(0, 'network_error', 'Network error while uploading file'));
    };

    xhr.onabort = () => {
      reject(new ApiError(0, 'aborted', 'Upload cancelled'));
    };

    // Send the browser File directly so the runtime streams from disk without loading into memory.
    xhr.send(file);
  });

  return {
    promise,
    abort: () => xhr.abort(),
  };
}

export const api = {
  getAuthMe: (apiKey?: string) => apiRequest<AuthMe>('/auth/me', { apiKey }),
  getOverview: (signal?: AbortSignal) => apiRequest<OverviewResponse>('/overview', { signal }),

  listPools: (signal?: AbortSignal) =>
    apiRequest<{ pools: Pool[] }>('/pools', { signal }).then((res) => res.pools),
  getPool: (poolName: string, signal?: AbortSignal) =>
    apiRequest<PoolDetailResponse>(`/pools/${encodePath(poolName)}`, { signal }),
  createPool: (payload: {
    name: string;
    description: string;
    compression: boolean;
    auto_evict_oldest: boolean;
    volume_tags?: string[];
  }) => apiRequest<Pool>('/pools', { method: 'POST', body: payload }),
  updatePool: (
    poolName: string,
    payload: {
      description?: string;
      compression?: boolean;
      auto_evict_oldest?: boolean;
    },
  ) => apiRequest<Pool>(`/pools/${encodePath(poolName)}`, { method: 'PATCH', body: payload }),
  deletePool: (poolName: string) =>
    apiRequest<void>(`/pools/${encodePath(poolName)}`, { method: 'DELETE' }),

  addTapesToPool: (poolName: string, volumeTags: string[]) =>
    apiRequest<{ tapes: Tape[] }>(`/pools/${encodePath(poolName)}/tapes`, {
      method: 'POST',
      body: { volume_tags: volumeTags },
    }),
  getTapeRemovalImpact: (poolName: string, volumeTag: string, signal?: AbortSignal) =>
    apiRequest<TapeImpactResponse>(
      `/pools/${encodePath(poolName)}/tapes/${encodePath(volumeTag)}/removal-impact`,
      { signal },
    ),
  removeTapeFromPool: (poolName: string, volumeTag: string, confirm: boolean) =>
    apiRequest<void>(
      `/pools/${encodePath(poolName)}/tapes/${encodePath(volumeTag)}?confirm=${String(confirm)}`,
      { method: 'DELETE' },
    ),

  getReorganizePlan: (poolName: string, force = false, signal?: AbortSignal) =>
    apiRequest<ReorganizePlan>(
      `/pools/${encodePath(poolName)}/reorganize/plan?force=${String(force)}`,
      { signal },
    ),
  startReorganize: (poolName: string, force = false) =>
    apiRequest<ReorganizeResponse>(`/pools/${encodePath(poolName)}/reorganize`, {
      method: 'POST',
      body: { force },
    }),

  listPoolFiles: (
    poolName: string,
    params: {
      prefix?: string;
      delimiter?: string;
      q?: string;
      includeDeleted?: boolean;
      limit?: number;
      offset?: number;
    } = {},
    signal?: AbortSignal,
  ) => {
    const suffix = buildQuery({
      prefix: params.prefix || undefined,
      delimiter: params.delimiter,
      q: params.q || undefined,
      include_deleted: params.includeDeleted ? 'true' : undefined,
      limit: params.limit,
      offset: params.offset,
    });
    return apiRequest<FileListResponse>(`/pools/${encodePath(poolName)}/files${suffix}`, {
      signal,
    });
  },
  getFileDetail: (poolName: string, fileId: string, signal?: AbortSignal) =>
    apiRequest<FileRecord>(`/pools/${encodePath(poolName)}/files/${encodePath(fileId)}`, {
      signal,
    }),
  deleteFile: (poolName: string, fileId: string) =>
    apiRequest<void>(`/pools/${encodePath(poolName)}/files/${encodePath(fileId)}`, {
      method: 'DELETE',
    }),
  deleteFolderPrefix: (poolName: string, prefix: string) =>
    apiRequest<{ deleted_count: number }>(`/pools/${encodePath(poolName)}/folders/delete`, {
      method: 'POST',
      body: { prefix },
    }),
  batchDeleteFiles: (poolName: string, payload: { file_ids: string[]; prefixes: string[] }) =>
    apiRequest<{ deleted_count: number }>(`/pools/${encodePath(poolName)}/files/batch-delete`, {
      method: 'POST',
      body: payload,
    }),
  restoreFile: (poolName: string, fileId: string) =>
    apiRequest<{ task: Task }>(
      `/pools/${encodePath(poolName)}/files/${encodePath(fileId)}/restore`,
      {
        method: 'POST',
      },
    ),

  listTasks: (
    params: { pool?: string; type?: string; status?: string } = {},
    signal?: AbortSignal,
  ) =>
    apiRequest<{ tasks: Task[] }>(
      `/tasks${buildQuery({ pool: params.pool, type: params.type, status: params.status })}`,
      { signal },
    ).then((res) => res.tasks),
  getTask: (taskId: string, signal?: AbortSignal) =>
    apiRequest<Task>(`/tasks/${encodePath(taskId)}`, { signal }),
  cancelTask: (taskId: string) =>
    apiRequest<Task>(`/tasks/${encodePath(taskId)}/cancel`, { method: 'POST' }),
  createDownloadToken: (taskId: string) =>
    apiRequest<{ token: string; url: string }>(`/tasks/${encodePath(taskId)}/download-token`, {
      method: 'POST',
    }),

  getHardware: (signal?: AbortSignal) => apiRequest<HardwareResponse>('/hardware', { signal }),
  syncHardware: () => apiRequest<{ task: Task }>('/hardware/sync', { method: 'POST' }),
  loadDrive: (driveId: string, slot: number) =>
    apiRequest<{ task: Task }>(`/hardware/drives/${encodePath(driveId)}/load`, {
      method: 'POST',
      body: { slot },
    }),
  unloadDrive: (driveId: string, slot?: number) =>
    apiRequest<{ task: Task }>(`/hardware/drives/${encodePath(driveId)}/unload`, {
      method: 'POST',
      body: slot !== undefined ? { slot } : {},
    }),

  scanTape: (volumeTag: string) =>
    apiRequest<{ task: Task }>(`/tapes/${encodePath(volumeTag)}/scan`, { method: 'POST' }),
  updateTapeStatus: (volumeTag: string, status: TapeStatus) =>
    apiRequest<Tape>(`/tapes/${encodePath(volumeTag)}`, {
      method: 'PATCH',
      body: { status },
    }),
  getTapeDeleteImpact: (volumeTag: string, signal?: AbortSignal) =>
    apiRequest<TapeImpactResponse>(`/tapes/${encodePath(volumeTag)}/delete-impact`, { signal }),
  deleteTape: (volumeTag: string, confirm: boolean) =>
    apiRequest<void>(`/tapes/${encodePath(volumeTag)}?confirm=${String(confirm)}`, {
      method: 'DELETE',
    }),

  listApiKeys: (signal?: AbortSignal) =>
    apiRequest<{ keys: APIKey[] }>('/keys', { signal }).then((res) => res.keys),
  createApiKey: (payload: CreateAPIKeyRequest) =>
    apiRequest<CreateAPIKeyResponse>('/keys', { method: 'POST', body: payload }),
  deleteApiKey: (keyId: string) =>
    apiRequest<void>(`/keys/${encodePath(keyId)}`, { method: 'DELETE' }),

  listLogs: (
    params: { action?: string; status?: string; q?: string; limit?: number } = {},
    signal?: AbortSignal,
  ) =>
    apiRequest<{ logs: OperationLog[] }>(
      `/logs${buildQuery({ action: params.action, status: params.status, q: params.q, limit: params.limit })}`,
      { signal },
    ).then((res) => res.logs),
};

export async function triggerTaskDownload(taskId: string): Promise<void> {
  const { token, url } = await api.createDownloadToken(taskId);
  const targetUrl =
    url || `/api/v1/tasks/${encodePath(taskId)}/download?token=${encodeURIComponent(token)}`;
  const anchor = document.createElement('a');
  anchor.href = targetUrl;
  anchor.rel = 'noopener';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
}
