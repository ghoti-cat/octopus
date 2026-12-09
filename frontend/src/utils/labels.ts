import type { TapeLocationType } from '../api/types';
import type { TranslationKey } from '../i18n/en';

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
  waiting_for_resources: 'taskStage.waiting_for_resources',
  waiting_for_drive: 'taskStage.waiting_for_drive',
  loading_tape: 'taskStage.loading_tape',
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

export function formatStrategyLabel(t: TranslateFn, strategy: string): string {
  const key = STRATEGY_KEYS[strategy];
  if (key) {
    return t(key);
  }
  return strategy || '—';
}

export function formatStageLabel(t: TranslateFn, stage: string): string {
  const key = STAGE_KEYS[stage];
  if (key) {
    return t(key);
  }
  return stage || '—';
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
