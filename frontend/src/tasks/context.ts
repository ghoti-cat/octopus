import { createContext, useContext, useEffect } from 'react';
import type { Task } from '../api/types';

export const TRACKED_TASKS_STORAGE_KEY = 'octopus.trackedTasks';

export interface TrackedTaskItem {
  id: string;
  label: string;
  task: Task;
  finishedAtMs?: number;
}

export type TaskFinishedListener = (task: Task) => void;

interface TaskTrackerContextValue {
  items: TrackedTaskItem[];
  trackTask: (task: Task, label?: string) => void;
  dismissTask: (taskId: string) => void;
  clearCompleted: () => void;
  setAutoDismissPaused: (paused: boolean) => void;
  subscribeFinished: (listener: TaskFinishedListener) => () => void;
}

export const TaskTrackerContext = createContext<TaskTrackerContextValue | null>(null);

export function useTaskTracker(): TaskTrackerContextValue {
  const ctx = useContext(TaskTrackerContext);
  if (!ctx) {
    throw new Error('useTaskTracker must be used inside TaskTrackerProvider');
  }
  return ctx;
}

export function useOnTaskFinished(listener: TaskFinishedListener): void {
  const { subscribeFinished } = useTaskTracker();
  useEffect(() => subscribeFinished(listener), [subscribeFinished, listener]);
}
