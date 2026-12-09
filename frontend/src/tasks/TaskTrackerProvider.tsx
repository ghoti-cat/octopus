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

function isActiveStatus(status: TaskStatus): boolean {
  return status === 'queued' || status === 'running';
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
    next.push({ ...item, task: fresh });
  }
  return { next, newlyFinished };
}

export function TaskTrackerProvider({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  const [items, setItems] = useState<TrackedTaskItem[]>(() => loadStoredItems());
  const listenersRef = useRef<Set<TaskFinishedListener>>(new Set());
  const itemsRef = useRef(items);
  itemsRef.current = items;

  useEffect(() => {
    saveStoredItems(items);
  }, [items]);

  // Clear client-side tracked tasks when signing out.
  useEffect(() => {
    if (!me) {
      setItems([]);
      saveStoredItems([]);
    }
  }, [me]);

  const notifyFinished = useCallback((task: Task) => {
    for (const listener of listenersRef.current) {
      listener(task);
    }
  }, []);

  const trackTask = useCallback((task: Task, label?: string) => {
    const resolvedLabel = label?.trim() || defaultTaskLabel(task);
    setItems((prev) => {
      const filtered = prev.filter((item) => item.id !== task.id);
      return [{ id: task.id, label: resolvedLabel, task }, ...filtered].slice(0, MAX_TRACKED_TASKS);
    });
  }, []);

  const dismissTask = useCallback((taskId: string) => {
    setItems((prev) => prev.filter((item) => item.id !== taskId));
  }, []);

  const clearCompleted = useCallback(() => {
    setItems((prev) => prev.filter((item) => isActiveStatus(item.task.status)));
  }, []);

  const subscribeFinished = useCallback((listener: TaskFinishedListener) => {
    listenersRef.current.add(listener);
    return () => {
      listenersRef.current.delete(listener);
    };
  }, []);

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
    () => ({ items, trackTask, dismissTask, clearCompleted, subscribeFinished }),
    [items, trackTask, dismissTask, clearCompleted, subscribeFinished],
  );

  return <TaskTrackerContext.Provider value={value}>{children}</TaskTrackerContext.Provider>;
}
