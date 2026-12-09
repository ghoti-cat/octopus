import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ApiError, api } from '../api/client';
import type { Task, TaskStatus } from '../api/types';
import { useAuth } from '../auth/context';
import {
  TRACKED_TASKS_STORAGE_KEY,
  TaskTrackerContext,
  type TaskFinishedListener,
  type TrackedTaskItem,
} from './context';

const MAX_TRACKED_TASKS = 8;
const POLL_INTERVAL_MS = 1500;
const AUTO_DISMISS_MS = 30_000;
const RESUME_GRACE_MS = 3_000;

function isActiveStatus(status: TaskStatus): boolean {
  return status === 'queued' || status === 'running';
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
    const raw = window.localStorage.getItem(TRACKED_TASKS_STORAGE_KEY);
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
  try {
    if (items.length === 0) {
      window.localStorage.removeItem(TRACKED_TASKS_STORAGE_KEY);
    } else {
      window.localStorage.setItem(TRACKED_TASKS_STORAGE_KEY, JSON.stringify(items));
    }
  } catch {
    // Ignore storage quota or private mode restrictions.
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
    if (isActiveStatus(item.task.status) && !isActiveStatus(fresh.status)) {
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
    setItems((prev) => prev.filter((item) => isActiveStatus(item.task.status)));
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

  const hasActive = items.some((item) => isActiveStatus(item.task.status));

  useEffect(() => {
    if (!me || !hasActive) return;

    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let controller: AbortController | null = null;

    const pollOnce = async () => {
      const activeIds = itemsRef.current
        .filter((item) => isActiveStatus(item.task.status))
        .map((item) => item.id);
      if (activeIds.length === 0 || cancelled) return;

      controller = new AbortController();
      const { signal } = controller;
      const results = await Promise.allSettled(activeIds.map((id) => api.getTask(id, signal)));
      if (cancelled) return;

      const updatedById = new Map<string, Task>();
      const missingIds = new Set<string>();
      for (let i = 0; i < activeIds.length; i += 1) {
        const id = activeIds[i];
        const res = results[i];
        if (!id || !res) continue;
        if (res.status === 'fulfilled') {
          updatedById.set(id, res.value);
        } else if (res.reason instanceof ApiError && res.reason.status === 404) {
          missingIds.add(id);
        }
      }

      if (updatedById.size > 0 || missingIds.size > 0) {
        const { newlyFinished } = mergePolledTasks(itemsRef.current, updatedById, missingIds);
        setItems((prev) => mergePolledTasks(prev, updatedById, missingIds).next);
        for (const finished of newlyFinished) {
          notifyFinished(finished);
        }
      }

      if (!cancelled) {
        timer = setTimeout(() => void pollOnce(), POLL_INTERVAL_MS);
      }
    };

    timer = setTimeout(() => void pollOnce(), POLL_INTERVAL_MS);

    return () => {
      cancelled = true;
      if (timer !== null) clearTimeout(timer);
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
