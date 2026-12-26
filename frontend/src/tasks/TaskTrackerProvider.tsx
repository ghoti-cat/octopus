import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ApiError, api } from '../api/client';
import type { Task } from '../api/types';
import { useAuth } from '../auth/context';
import { isActiveTaskStatus } from '../utils/format';
import { readStorage, removeStorage, writeStorage } from '../utils/storage';
import {
  TRACKED_TASKS_STORAGE_KEY,
  TaskTrackerContext,
  type TaskFinishedListener,
  type TrackedTaskItem,
} from './context';

const MAX_TRACKED_TASKS = 8;
const POLL_INTERVAL_MS = 1500;
const BATCH_LIST_LIMIT = 50;
const AUTO_DISMISS_MS = 30_000;
const RESUME_GRACE_MS = 3_000;

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.visibilityState === 'hidden';
}

function shouldAutoDismiss(task: Task): boolean {
  if (task.status === 'cancelled') return true;
  return task.status === 'succeeded' && !task.download_ready;
}

function isExpiredAutoDismiss(item: TrackedTaskItem, now: number): boolean {
  return (
    shouldAutoDismiss(item.task) &&
    item.finishedAtMs !== undefined &&
    now - item.finishedAtMs >= AUTO_DISMISS_MS
  );
}

function pruneExpired(prev: TrackedTaskItem[]): TrackedTaskItem[] {
  const now = Date.now();
  return prev.filter((item) => !isExpiredAutoDismiss(item, now));
}

function defaultTaskLabel(task: Task): string {
  if (task.object_key) return task.object_key;
  if (task.target_volume_tag && task.drive_id) {
    return `${task.target_volume_tag} · ${task.drive_id}`;
  }
  if (task.target_volume_tag) return task.target_volume_tag;
  if (task.pool_name) return task.pool_name;
  if (task.drive_id) return task.drive_id;
  return task.id.slice(0, 8);
}

function loadStoredItems(): TrackedTaskItem[] {
  try {
    const raw = readStorage(TRACKED_TASKS_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) return [];
    const now = Date.now();
    return parsed
      .filter(
        (entry): entry is TrackedTaskItem =>
          typeof entry === 'object' &&
          entry !== null &&
          typeof (entry as TrackedTaskItem).id === 'string' &&
          typeof (entry as TrackedTaskItem).label === 'string' &&
          typeof (entry as TrackedTaskItem).task === 'object' &&
          (entry as TrackedTaskItem).task !== null,
      )
      .map((entry) => {
        const storedFinished =
          typeof entry.finishedAtMs === 'number' ? entry.finishedAtMs : undefined;
        const finishedAtMs = shouldAutoDismiss(entry.task) ? (storedFinished ?? now) : undefined;
        return {
          id: entry.id,
          label: entry.label,
          task: entry.task,
          ...(finishedAtMs !== undefined ? { finishedAtMs } : {}),
        };
      })
      .filter((item) => !isExpiredAutoDismiss(item, now))
      .slice(0, MAX_TRACKED_TASKS);
  } catch {
    return [];
  }
}

function saveStoredItems(items: TrackedTaskItem[]): void {
  if (items.length === 0) {
    removeStorage(TRACKED_TASKS_STORAGE_KEY);
  } else {
    writeStorage(TRACKED_TASKS_STORAGE_KEY, JSON.stringify(items));
  }
}

function mergePolledTasks(
  prev: TrackedTaskItem[],
  updatedById: Map<string, Task>,
  missingIds: Set<string>,
): { next: TrackedTaskItem[]; newlyFinished: Task[] } {
  const newlyFinished: Task[] = [];
  const next: TrackedTaskItem[] = [];
  for (const item of prev) {
    if (missingIds.has(item.id)) continue;
    const fresh = updatedById.get(item.id);
    if (!fresh) {
      next.push(item);
      continue;
    }
    if (isActiveTaskStatus(item.task.status) && !isActiveTaskStatus(fresh.status)) {
      newlyFinished.push(fresh);
    }
    const finishedAtMs = shouldAutoDismiss(fresh) ? (item.finishedAtMs ?? Date.now()) : undefined;
    next.push({
      id: item.id,
      label: item.label,
      task: fresh,
      ...(finishedAtMs !== undefined ? { finishedAtMs } : {}),
    });
  }
  return { next, newlyFinished };
}

async function fetchIndividualTasks(
  ids: string[],
  signal: AbortSignal,
  updatedById: Map<string, Task>,
  missingIds: Set<string>,
): Promise<void> {
  const results = await Promise.allSettled(ids.map((id) => api.getTask(id, signal)));
  for (let i = 0; i < ids.length; i += 1) {
    const id = ids[i];
    const res = results[i];
    if (!id || !res) continue;
    if (res.status === 'fulfilled') {
      updatedById.set(id, res.value);
    } else if (res.reason instanceof ApiError && res.reason.status === 404) {
      missingIds.add(id);
    }
  }
}

async function fetchActiveTaskUpdates(
  activeIds: string[],
  signal: AbortSignal,
): Promise<{ updatedById: Map<string, Task>; missingIds: Set<string> }> {
  const updatedById = new Map<string, Task>();
  const missingIds = new Set<string>();
  let unresolvedIds = activeIds;

  if (activeIds.length > 1) {
    try {
      const listed = await api.listTasks({ limit: BATCH_LIST_LIMIT }, signal);
      const listedById = new Map(listed.map((tk) => [tk.id, tk]));
      unresolvedIds = activeIds.filter((id) => {
        const found = listedById.get(id);
        if (found) {
          updatedById.set(id, found);
          return false;
        }
        return true;
      });
    } catch {
      unresolvedIds = activeIds;
    }
  }

  if (!signal.aborted && unresolvedIds.length > 0) {
    await fetchIndividualTasks(unresolvedIds, signal, updatedById, missingIds);
  }

  return { updatedById, missingIds };
}

export function TaskTrackerProvider({ children }: { children: ReactNode }) {
  const { me, loading } = useAuth();
  const [items, setItems] = useState<TrackedTaskItem[]>(() => loadStoredItems());
  const [autoDismissPaused, setAutoDismissPausedState] = useState(false);
  const resumeGraceUntilRef = useRef<number>(0);
  const listenersRef = useRef<Set<TaskFinishedListener>>(new Set());
  const itemsRef = useRef(items);
  itemsRef.current = items;

  useEffect(() => {
    saveStoredItems(items);
  }, [items]);

  // Clear client-side tracked tasks when signing out.
  useEffect(() => {
    if (!loading && !me) {
      setItems([]);
      saveStoredItems([]);
    }
  }, [me, loading]);

  const notifyFinished = useCallback((task: Task) => {
    for (const listener of listenersRef.current) {
      listener(task);
    }
  }, []);

  const trackTask = useCallback((task: Task, label?: string) => {
    const resolvedLabel = label?.trim() || defaultTaskLabel(task);
    setItems((prev) => {
      const existing = prev.find((item) => item.id === task.id);
      const finishedAtMs = shouldAutoDismiss(task)
        ? (existing?.finishedAtMs ?? Date.now())
        : undefined;
      const filtered = prev.filter((item) => item.id !== task.id);
      const entry: TrackedTaskItem = {
        id: task.id,
        label: resolvedLabel,
        task,
        ...(finishedAtMs !== undefined ? { finishedAtMs } : {}),
      };
      return [entry, ...filtered].slice(0, MAX_TRACKED_TASKS);
    });
  }, []);

  const dismissTask = useCallback((taskId: string) => {
    setItems((prev) => prev.filter((item) => item.id !== taskId));
  }, []);

  const clearCompleted = useCallback(() => {
    setItems((prev) => prev.filter((item) => isActiveTaskStatus(item.task.status)));
  }, []);

  const setAutoDismissPaused = useCallback((paused: boolean) => {
    if (!paused) {
      resumeGraceUntilRef.current = Date.now() + RESUME_GRACE_MS;
    }
    setAutoDismissPausedState(paused);
  }, []);

  const subscribeFinished = useCallback((listener: TaskFinishedListener) => {
    listenersRef.current.add(listener);
    return () => {
      listenersRef.current.delete(listener);
    };
  }, []);

  useEffect(() => {
    if (autoDismissPaused) return undefined;

    let nextDeadline: number | null = null;
    for (const item of items) {
      if (!shouldAutoDismiss(item.task) || item.finishedAtMs === undefined) continue;
      const deadline = item.finishedAtMs + AUTO_DISMISS_MS;
      if (nextDeadline === null || deadline < nextDeadline) {
        nextDeadline = deadline;
      }
    }
    if (nextDeadline === null) return undefined;

    const effectiveDeadline = Math.max(nextDeadline, resumeGraceUntilRef.current);
    const delay = Math.max(0, effectiveDeadline - Date.now());
    const timer = window.setTimeout(() => {
      setItems(pruneExpired);
    }, delay);

    return () => {
      window.clearTimeout(timer);
    };
  }, [items, autoDismissPaused]);

  const hasActive = items.some((item) => isActiveTaskStatus(item.task.status));

  useEffect(() => {
    if (!me || !hasActive) return undefined;

    let cancelled = false;
    let inFlight = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let controller: AbortController | null = null;

    const clearTimer = () => {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
    };

    const scheduleNext = () => {
      if (!cancelled && !isDocumentHidden()) {
        timer = setTimeout(() => void pollOnce(), POLL_INTERVAL_MS);
      }
    };

    const pollOnce = async () => {
      if (cancelled || inFlight) return;
      const activeIds = itemsRef.current
        .filter((item) => isActiveTaskStatus(item.task.status))
        .map((item) => item.id);
      if (activeIds.length === 0) return;

      clearTimer();
      inFlight = true;
      const current = new AbortController();
      controller = current;

      try {
        const { updatedById, missingIds } = await fetchActiveTaskUpdates(activeIds, current.signal);
        if (
          !cancelled &&
          !current.signal.aborted &&
          (updatedById.size > 0 || missingIds.size > 0)
        ) {
          const { newlyFinished } = mergePolledTasks(itemsRef.current, updatedById, missingIds);
          setItems((prev) => mergePolledTasks(prev, updatedById, missingIds).next);
          for (const finished of newlyFinished) {
            notifyFinished(finished);
          }
        }
      } finally {
        if (controller === current) {
          inFlight = false;
        }
        if (!cancelled && !current.signal.aborted) {
          scheduleNext();
        }
      }
    };

    const handleVisibilityChange = () => {
      if (cancelled) return;
      if (isDocumentHidden()) {
        clearTimer();
      } else if (!inFlight) {
        void pollOnce();
      }
    };

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    scheduleNext();

    return () => {
      cancelled = true;
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange);
      }
      clearTimer();
      controller?.abort();
    };
  }, [me, hasActive, notifyFinished]);

  const value = useMemo(
    () => ({
      items,
      trackTask,
      dismissTask,
      clearCompleted,
      setAutoDismissPaused,
      subscribeFinished,
    }),
    [items, trackTask, dismissTask, clearCompleted, setAutoDismissPaused, subscribeFinished],
  );

  return <TaskTrackerContext.Provider value={value}>{children}</TaskTrackerContext.Provider>;
}
