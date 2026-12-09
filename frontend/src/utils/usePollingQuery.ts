import { useCallback, useEffect, useRef, useState } from 'react';
import { errorMessage } from './format';

interface PollingQueryResult<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
  clearError: () => void;
  reload: () => void;
}

/**
 * Polls an async fetcher sequentially so slow requests never overlap,
 * aborting in-flight requests on unmount, dependency change, or manual reload.
 */
export function usePollingQuery<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  intervalMs: number,
): PollingQueryResult<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const runRef = useRef<((manual: boolean) => void) | null>(null);

  useEffect(() => {
    let disposed = false;
    let timerId: number | null = null;
    let controller: AbortController | null = null;

    const clearTimer = () => {
      if (timerId !== null) {
        window.clearTimeout(timerId);
        timerId = null;
      }
    };

    const scheduleNext = () => {
      timerId = window.setTimeout(poll, intervalMs);
    };

    const run = async (manual: boolean) => {
      if (disposed) return;
      clearTimer();
      controller?.abort();
      const current = new AbortController();
      controller = current;
      if (manual) {
        setLoading(true);
      }
      try {
        const res = await fetcher(current.signal);
        if (!disposed && !current.signal.aborted) {
          setData(res);
          setError(null);
        }
      } catch (err: unknown) {
        if (!disposed && !current.signal.aborted) {
          setError(errorMessage(err));
        }
      } finally {
        if (!disposed && !current.signal.aborted) {
          setLoading(false);
          scheduleNext();
        }
      }
    };

    function poll() {
      void run(false);
    }

    runRef.current = (manual: boolean) => {
      void run(manual);
    };
    setLoading(true);
    poll();

    return () => {
      disposed = true;
      runRef.current = null;
      clearTimer();
      controller?.abort();
    };
  }, [fetcher, intervalMs]);

  const reload = useCallback(() => {
    runRef.current?.(true);
  }, []);

  const clearError = useCallback(() => setError(null), []);

  return { data, loading, error, clearError, reload };
}
