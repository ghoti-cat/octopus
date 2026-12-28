import { ApiError } from '../api/client';
import type { FileFragment, FileRecord, TapeLocationType, TaskStatus } from '../api/types';
import type { TranslationKey } from '../i18n/en';
import { errorMessage, formatBytes, isEffectivelyCompressed } from './format';

type TranslateFn = (key: TranslationKey, vars?: Record<string, string | number>) => string;

const STRATEGY_KEYS: Record<string, TranslationKey> = {
  none: 'reorg.strategy.none',
  zero_io_reclaim: 'reorg.strategy.zero_io_reclaim',
  append_to_writable: 'reorg.strategy.append_to_writable',
  pack_to_blank: 'reorg.strategy.pack_to_blank',
  stage_min_source: 'reorg.strategy.stage_min_source',
};

const STAGE_KEYS: Record<string, TranslationKey> = {
  queued: 'taskStage.queued',
  verifying: 'taskStage.verifying',
  waiting_for_resources: 'taskStage.waiting_for_resources',
  waiting_for_drive: 'taskStage.waiting_for_drive',
  waiting_hardware: 'taskStage.waiting_hardware',
  planning: 'taskStage.planning',
  loading_tape: 'taskStage.loading_tape',
  unloading_tape: 'taskStage.unloading_tape',
  syncing_hardware: 'taskStage.syncing_hardware',
  evicting_oldest: 'taskStage.evicting_oldest',
  writing: 'taskStage.writing',
  reading: 'taskStage.reading',
  scanning: 'taskStage.scanning',
  zero_io_reclaim: 'taskStage.zero_io_reclaim',
  staging_to_disk: 'taskStage.staging_to_disk',
  writing_from_staging: 'taskStage.writing_from_staging',
  streaming_drive_to_drive: 'taskStage.streaming_drive_to_drive',
  reordering_pool: 'taskStage.reordering_pool',
  nothing_to_do: 'taskStage.nothing_to_do',
  completed: 'taskStage.completed',
  cancelled: 'taskStage.cancelled',
  failed: 'taskStage.failed',
};

const LOG_ACTION_KEYS: Record<string, TranslationKey> = {
  'pool.create': 'logAction.pool.create',
  'pool.update': 'logAction.pool.update',
  'pool.delete': 'logAction.pool.delete',
  'pool.add_tapes': 'logAction.pool.add_tapes',
  'pool.remove_tape': 'logAction.pool.remove_tape',
  'pool.reorganize': 'logAction.pool.reorganize',
  'file.upload': 'logAction.file.upload',
  'file.update_metadata': 'logAction.file.update_metadata',
  'upload.abort': 'logAction.upload.abort',
  'file.restore': 'logAction.file.restore',
  'file.delete': 'logAction.file.delete',
  'file.batch_delete': 'logAction.file.batch_delete',
  'folder.delete': 'logAction.folder.delete',
  'hardware.sync': 'logAction.hardware.sync',
  'hardware.load': 'logAction.hardware.load',
  'hardware.unload': 'logAction.hardware.unload',
  'tape.scan': 'logAction.tape.scan',
  'tape.update_status': 'logAction.tape.update_status',
  'tape.delete': 'logAction.tape.delete',
  'task.cancel': 'logAction.task.cancel',
  'task.archive': 'logAction.task.archive',
  'task.restore': 'logAction.task.restore',
  'task.scan_tape': 'logAction.task.scan_tape',
  'task.reorganize_pool': 'logAction.task.reorganize_pool',
  'task.load_tape': 'logAction.task.load_tape',
  'task.unload_tape': 'logAction.task.unload_tape',
  'task.sync_hardware': 'logAction.task.sync_hardware',
  'key.create': 'logAction.key.create',
  'key.delete': 'logAction.key.delete',
};

function lookupLabel(t: TranslateFn, table: Record<string, TranslationKey>, value: string): string {
  const key = table[value];
  return key ? t(key) : value || '—';
}

export function formatCompressionSummary(
  t: TranslateFn,
  item: FileRecord | FileFragment,
  view: 'list' | 'detail',
): string {
  if (item.size_bytes === 0) return t('files.uncompressed');
  const fragment = 'fragment_index' in item;
  const stored = fragment ? item.compressed_size_bytes : item.stored_size_bytes;
  if (!item.compression_measured || stored === undefined || stored <= 0) {
    return t(fragment ? 'fragments.unknownSize' : 'files.compressionUnavailable');
  }
  if (!isEffectivelyCompressed(item.size_bytes, stored)) {
    return t('files.uncompressed');
  }
  const value = formatBytes(stored);
  if (fragment) return value;
  const size = view === 'list' ? t('files.compressedSize', { value }) : value;
  return `${size} · ${(item.size_bytes / stored).toFixed(2)}x`;
}

export function formatStrategyLabel(t: TranslateFn, strategy: string): string {
  return lookupLabel(t, STRATEGY_KEYS, strategy);
}

export function formatStageLabel(t: TranslateFn, stage: string): string {
  return lookupLabel(t, STAGE_KEYS, stage);
}

export function formatLocationLabel(
  t: TranslateFn,
  locationType: TapeLocationType,
  address: number,
): string {
  if (locationType === 'offline') {
    return t('location.offline');
  }
  if (locationType === 'drive') {
    return t('location.drive', { address });
  }
  if (locationType === 'import_export') {
    return t('location.import_export', { address });
  }
  return t('location.slot', { address });
}

export function formatMediaType(mediaType: string): string {
  const trimmed = mediaType.trim();
  if (!trimmed) {
    return '—';
  }
  const ltoMatch = /^L(\d+)$/i.exec(trimmed);
  if (ltoMatch?.[1]) {
    return `LTO-${ltoMatch[1]}`;
  }
  const mMatch = /^M(\d+)$/i.exec(trimmed);
  if (mMatch?.[1]) {
    return `LTO-M${mMatch[1]}`;
  }
  return trimmed.toUpperCase();
}

export function formatLogAction(t: TranslateFn, action: string): string {
  return lookupLabel(t, LOG_ACTION_KEYS, action);
}

export type StatusTone = 'neutral' | 'primary' | 'info' | 'success' | 'warning' | 'error';

const STATUS_TONES: Record<string, StatusTone> = {
  queued: 'neutral',
  enqueued: 'info',
  running: 'info',
  succeeded: 'success',
  failed: 'error',
  cancelled: 'warning',
};

export function statusTone(status: string): StatusTone {
  return STATUS_TONES[status] ?? 'neutral';
}

export function statusPaletteColor(status: TaskStatus): string {
  const tone = STATUS_TONES[status];
  if (!tone || tone === 'neutral') {
    return 'text.disabled';
  }
  return `${tone}.main`;
}

export function isAbortedError(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'aborted';
}

export function localizedErrorMessage(err: unknown, t: TranslateFn): string {
  if (err instanceof ApiError) {
    if (err.code === 'network_error') return t('upload.error.network');
    if (err.code === 'invalid_json') return t('upload.error.invalidResponse');
    if (err.code === 'aborted') return t('upload.error.aborted');
  }
  return errorMessage(err);
}
