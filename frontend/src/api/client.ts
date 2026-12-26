import type {
  APIErrorBody,
  APIKey,
  AuthMe,
  CreateAPIKeyRequest,
  CreateAPIKeyResponse,
  FileListResponse,
  FileRecord,
  HardwareResponse,
  MultipartPart,
  MultipartUpload,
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

const MULTIPART_THRESHOLD_BYTES = 64 * 1024 * 1024;
const MULTIPART_DEFAULT_PART_BYTES = 32 * 1024 * 1024;
const MULTIPART_MAX_PARTS = 10000;
const MULTIPART_MAX_RETRIES = 3;

interface UploadPoolFileOptions {
  multipartThresholdBytes?: number;
  partSizeBytes?: number;
}

function sendXhrBlob<T>(
  method: 'POST' | 'PUT',
  url: string,
  body: Blob,
  contentType: string,
  onLoaded: (loaded: number) => void,
  onRegisterXhr?: (xhr: XMLHttpRequest | null) => void,
): { promise: Promise<T>; abort: () => void } {
  const xhr = new XMLHttpRequest();
  onRegisterXhr?.(xhr);

  const promise = new Promise<T>((resolve, reject) => {
    xhr.open(method, url, true);
    if (activeApiKey) {
      xhr.setRequestHeader('X-API-Key', activeApiKey);
    }
    xhr.setRequestHeader('Content-Type', contentType);

    xhr.upload.onprogress = (event: ProgressEvent<EventTarget>) => {
      onLoaded(event.loaded);
    };

    xhr.onload = () => {
      onRegisterXhr?.(null);
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as T);
        } catch {
          reject(new ApiError(xhr.status, 'invalid_json', 'Invalid response from server'));
        }
        return;
      }
      reject(parseApiError(xhr.status, xhr.statusText, xhr.responseText, 'upload_failed'));
    };

    xhr.onerror = () => {
      onRegisterXhr?.(null);
      reject(new ApiError(0, 'network_error', 'Network error while uploading file'));
    };

    xhr.onabort = () => {
      onRegisterXhr?.(null);
      reject(new ApiError(0, 'aborted', 'Upload cancelled'));
    };

    xhr.send(body);
  });

  return { promise, abort: () => xhr.abort() };
}

function isRetryablePartError(err: unknown): boolean {
  if (!(err instanceof ApiError)) return false;
  return err.code === 'network_error' || err.status >= 500;
}

function uploadPoolFileMultipart(
  poolName: string,
  objectKey: string,
  file: File,
  onProgress: (progress: UploadProgress) => void,
  partSizeBytes: number,
): UploadHandle {
  const contentType = file.type || 'application/octet-stream';
  const effectivePartSize = Math.max(partSizeBytes, Math.ceil(file.size / MULTIPART_MAX_PARTS));
  const startedAt = Date.now();
  const controller = new AbortController();
  let activeXhr: XMLHttpRequest | null = null;
  let uploadId: string | null = null;

  const reportProgress = (loaded: number) => {
    const elapsedSec = Math.max(0.05, (Date.now() - startedAt) / 1000);
    onProgress({
      loaded: Math.min(loaded, file.size),
      total: file.size,
      speedBps: Math.round(loaded / elapsedSec),
    });
  };

  const uploadPartWithRetry = async (
    id: string,
    partNumber: number,
    chunk: Blob,
    completedBytes: number,
  ): Promise<MultipartPart> => {
    const partUrl = `/api/v1/pools/${encodePath(poolName)}/uploads/${encodePath(id)}/parts/${partNumber}`;
    for (let attempt = 1; ; attempt++) {
      if (controller.signal.aborted) {
        throw new ApiError(0, 'aborted', 'Upload cancelled');
      }
      try {
        const req = sendXhrBlob<MultipartPart>(
          'PUT',
          partUrl,
          chunk,
          'application/octet-stream',
          (loaded) => reportProgress(completedBytes + loaded),
          (xhr) => {
            activeXhr = xhr;
          },
        );
        return await req.promise;
      } catch (err: unknown) {
        if (
          controller.signal.aborted ||
          attempt >= MULTIPART_MAX_RETRIES ||
          !isRetryablePartError(err)
        ) {
          throw err;
        }
        await new Promise((resolve) => setTimeout(resolve, attempt * 500));
      }
    }
  };

  const promise = (async (): Promise<UploadResponse> => {
    const initiated = await apiRequest<MultipartUpload>(`/pools/${encodePath(poolName)}/uploads`, {
      method: 'POST',
      body: { object_key: objectKey, content_type: contentType },
      signal: controller.signal,
    });
    uploadId = initiated.id;

    const completedParts: { part_number: number; etag: string }[] = [];
    let offset = 0;
    let partNumber = 1;
    while (offset < file.size) {
      const end = Math.min(offset + effectivePartSize, file.size);
      const chunk = file.slice(offset, end);
      const part = await uploadPartWithRetry(initiated.id, partNumber, chunk, offset);
      completedParts.push({ part_number: part.part_number, etag: part.etag });
      offset = end;
      partNumber++;
      reportProgress(offset);
    }

    return apiRequest<UploadResponse>(
      `/pools/${encodePath(poolName)}/uploads/${encodePath(initiated.id)}/complete`,
      {
        method: 'POST',
        body: { parts: completedParts },
        signal: controller.signal,
      },
    );
  })().catch((err: unknown) => {
    if (controller.signal.aborted) {
      if (uploadId) {
        apiRequest<void>(`/pools/${encodePath(poolName)}/uploads/${encodePath(uploadId)}`, {
          method: 'DELETE',
        }).catch(() => {});
      }
      throw new ApiError(0, 'aborted', 'Upload cancelled');
    }
    throw err;
  });

  return {
    promise,
    abort: () => {
      controller.abort();
      activeXhr?.abort();
    },
  };
}

export function uploadPoolFile(
  poolName: string,
  objectKey: string,
  file: File,
  onProgress: (progress: UploadProgress) => void,
  options?: UploadPoolFileOptions,
): UploadHandle {
  const threshold = options?.multipartThresholdBytes ?? MULTIPART_THRESHOLD_BYTES;
  if (file.size > threshold) {
    const partSize = options?.partSizeBytes ?? MULTIPART_DEFAULT_PART_BYTES;
    return uploadPoolFileMultipart(poolName, objectKey, file, onProgress, partSize);
  }

  const contentType = file.type || 'application/octet-stream';
  const params = new URLSearchParams({
    key: objectKey,
    content_type: contentType,
  });
  const url = `/api/v1/pools/${encodePath(poolName)}/files?${params.toString()}`;
  const startedAt = Date.now();

  // Send the browser File directly so the runtime streams from disk without loading into memory.
  return sendXhrBlob<UploadResponse>('POST', url, file, contentType, (loaded) => {
    const elapsedSec = Math.max(0.05, (Date.now() - startedAt) / 1000);
    onProgress({
      loaded,
      total: file.size,
      speedBps: Math.round(loaded / elapsedSec),
    });
  });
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
    params: { pool?: string; type?: string; status?: string; limit?: number } = {},
    signal?: AbortSignal,
  ) =>
    apiRequest<{ tasks: Task[] }>(
      `/tasks${buildQuery({
        pool: params.pool,
        type: params.type,
        status: params.status,
        limit: params.limit,
      })}`,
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
