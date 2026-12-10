import type { TaskStatus } from '../api/types';

const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'] as const;

export function formatBytes(bytes: number | undefined | null): string {
  if (!bytes || bytes <= 0 || !Number.isFinite(bytes)) {
    return '0 B';
  }
  let value = bytes;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < BYTE_UNITS.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  const unit = BYTE_UNITS[unitIdx] ?? 'B';
  if (unitIdx === 0) {
    return `${Math.round(value)} ${unit}`;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${unit}`;
}

export function formatSpeed(bytesPerSec: number | undefined | null): string {
  if (!bytesPerSec || bytesPerSec <= 0) {
    return '—';
  }
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDateTime(iso: string | undefined | null, locale?: 'en' | 'zh'): string {
  if (!iso) {
    return '—';
  }
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) {
    return iso;
  }
  let bcp47: string | undefined;
  if (locale === 'zh') {
    bcp47 = 'zh-CN';
  } else if (locale === 'en') {
    bcp47 = 'en-US';
  }
  return parsed.toLocaleString(bcp47, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatPercent(part: number, total: number): number {
  if (!total || total <= 0) {
    return 0;
  }
  return Math.min(100, Math.max(0, Math.round((part / total) * 100)));
}

export function shortHash(hash: string | undefined | null, length = 12): string {
  if (!hash) {
    return '—';
  }
  return hash.length > length ? `${hash.slice(0, length)}…` : hash;
}

interface BreadcrumbSegment {
  label: string;
  prefix: string;
}

export function splitBreadcrumbs(prefix: string): BreadcrumbSegment[] {
  const parts = prefix.split('/').filter(Boolean);
  const result: BreadcrumbSegment[] = [];
  let running = '';
  for (const part of parts) {
    running = `${running}${part}/`;
    result.push({ label: part, prefix: running });
  }
  return result;
}

export function basenameOfKey(objectKey: string, prefix: string): string {
  if (prefix && objectKey.startsWith(prefix)) {
    return objectKey.slice(prefix.length);
  }
  return objectKey;
}

export function isEffectivelyCompressed(originalBytes: number, storedBytes?: number): boolean {
  if (storedBytes === undefined || storedBytes <= 0 || originalBytes <= 0) return false;
  if (storedBytes >= originalBytes) return false;
  return Number((originalBytes / storedBytes).toFixed(2)) > 1;
}

export function formatCompressionSummary(
  originalBytes: number,
  storedBytes: number | undefined,
  formatStored: (formattedBytes: string) => string,
  uncompressedLabel: string,
): string {
  if (!isEffectivelyCompressed(originalBytes, storedBytes) || storedBytes === undefined) {
    return uncompressedLabel;
  }
  return `${formatStored(formatBytes(storedBytes))} · ${(originalBytes / storedBytes).toFixed(2)}x`;
}

export function isActiveTaskStatus(status: TaskStatus): boolean {
  return status === 'queued' || status === 'running';
}

export function compareTasksOldestFirst(
  a: { created_at: string; id: string },
  b: { created_at: string; id: string },
): number {
  const diff = Date.parse(a.created_at) - Date.parse(b.created_at);
  if (diff !== 0 && !Number.isNaN(diff)) {
    return diff;
  }
  return a.id.localeCompare(b.id);
}

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
