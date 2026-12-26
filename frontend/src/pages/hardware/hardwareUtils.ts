import type { DriveState, HardwareResponse, SlotState, Tape, TapeStatus } from '../../api/types';

export type SlotStatusFilter = 'all' | 'occupied' | 'empty' | 'unsupported';

export const COMPACT_ACTION_SX = {
  px: 1,
  py: 0.25,
  height: 26,
  minWidth: 0,
  fontSize: '0.75rem',
  lineHeight: 1.4,
  whiteSpace: 'nowrap',
} as const;

export interface HardwareSummary {
  totalDrives: number;
  busyDrives: number;
  loadedDrives: number;
  totalSlots: number;
  occupiedSlots: number;
  emptySlots: number;
  unsupportedSlots: number;
  ieSlots: number;
}

export function compatibleDrivesForSlot(drives: DriveState[], slot: SlotState): DriveState[] {
  const media = slot.media_type.trim().toUpperCase();
  return drives.filter((drv) => {
    if (drv.supported_media.length === 0 || !media) return true;
    return drv.supported_media.some((m) => m.trim().toUpperCase() === media);
  });
}

export function restoredStatusAfterDamaged(tape: Tape): TapeStatus {
  if (tape.capacity_bytes > 0 && tape.used_bytes >= tape.capacity_bytes) {
    return 'full';
  }
  if (tape.used_bytes > 0) {
    return 'writable';
  }
  return 'blank';
}

export function summarizeHardware(hw: HardwareResponse): HardwareSummary {
  let busyDrives = 0;
  let loadedDrives = 0;
  for (const drv of hw.drives) {
    if (drv.busy) busyDrives += 1;
    if (drv.loaded) loadedDrives += 1;
  }

  let occupiedSlots = 0;
  let emptySlots = 0;
  let unsupportedSlots = 0;
  let ieSlots = 0;
  for (const slot of hw.slots) {
    if (slot.import_export) ieSlots += 1;
    if (!slot.full) {
      emptySlots += 1;
    } else if (slot.unsupported) {
      unsupportedSlots += 1;
    } else {
      occupiedSlots += 1;
    }
  }

  return {
    totalDrives: hw.drives.length,
    busyDrives,
    loadedDrives,
    totalSlots: hw.slots.length,
    occupiedSlots,
    emptySlots,
    unsupportedSlots,
    ieSlots,
  };
}

function matchesSlotFilter(slot: SlotState, filter: SlotStatusFilter): boolean {
  switch (filter) {
    case 'occupied':
      return slot.full && !slot.unsupported;
    case 'empty':
      return !slot.full;
    case 'unsupported':
      return slot.full && slot.unsupported;
    default:
      return true;
  }
}

export function filterSlots(
  slots: SlotState[],
  tapeByTag: Map<string, Tape>,
  filter: SlotStatusFilter,
  rawQuery: string,
): SlotState[] {
  const query = rawQuery.trim().toLowerCase();
  return slots.filter((slot) => {
    if (!matchesSlotFilter(slot, filter)) return false;
    if (!query) return true;
    const tape = slot.volume_tag ? tapeByTag.get(slot.volume_tag) : undefined;
    const poolName = tape?.pool_name?.toLowerCase() ?? '';
    const tag = slot.volume_tag.toLowerCase();
    const media = slot.media_type.toLowerCase();
    const addr = String(slot.address);
    return (
      tag.includes(query) ||
      poolName.includes(query) ||
      media.includes(query) ||
      addr === query ||
      `slot ${addr}`.includes(query)
    );
  });
}
