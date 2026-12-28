import { useCallback, useEffect, useRef, useState } from 'react';
import { errorMessage } from './format';

interface AsyncQueryOptions {
  enabled?: boolean;
  clearDataOnFetch?: boolean;
}

interface AsyncQueryResult<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
  clearError: () => void;
  reload: () => void;
}

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.visibilityState === 'hidden';
}

/**
 * Runs an async fetcher (optionally polling sequentially at `intervalMs`),
 * pausing background polls while the tab is hidden and aborting in-flight
 * requests on unmount, dependency change, or manual reload.
 */
export function usePollingQuery<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  intervalMs?: number,
  options: AsyncQueryOptions = {},
): AsyncQueryResult<T> {
  const { enabled = true, clearDataOnFetch = false } = options;
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(enabled);
  const [error, setError] = useState<string | null>(null);
  const runRef = useRef<((manual: boolean) => void) | null>(null);

  useEffect(() => {
    if (!enabled) {
      runRef.current = null;
      setLoading(false);
      return undefined;
    }

    const isPolling = intervalMs !== undefined && intervalMs > 0;
    let disposed = false;
    let inFlight = false;
    let timerId: number | null = null;
    let controller: AbortController | null = null;

    const clearTimer = () => {
      if (timerId !== null) {
        window.clearTimeout(timerId);
        timerId = null;
      }
    };

    const scheduleNext = () => {
      if (isPolling && !isDocumentHidden()) {
        timerId = window.setTimeout(poll, intervalMs);
      }
    };

    const run = async (manual: boolean) => {
      if (disposed) return;
      clearTimer();
      controller?.abort();
      const current = new AbortController();
      controller = current;
      inFlight = true;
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
        if (controller === current) {
          inFlight = false;
        }
        if (!disposed && !current.signal.aborted) {
          setLoading(false);
          scheduleNext();
        }
      }
    };

    function poll() {
      void run(false);
    }

    const handleVisibilityChange = () => {
      if (disposed || !isPolling) return;
      if (isDocumentHidden()) {
        clearTimer();
      } else if (!inFlight) {
        poll();
      }
    };

    if (isPolling && typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    runRef.current = (manual: boolean) => {
      void run(manual);
    };
    if (clearDataOnFetch) {
      setData(null);
      setError(null);
    }
    setLoading(true);
    poll();

    return () => {
      disposed = true;
      runRef.current = null;
      if (isPolling && typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange);
      }
      clearTimer();
      controller?.abort();
    };
  }, [fetcher, intervalMs, enabled, clearDataOnFetch]);

  const reload = useCallback(() => {
    runRef.current?.(true);
  }, []);

  const clearError = useCallback(() => setError(null), []);

  return { data, loading, error, clearError, reload };
}

export function useAsyncQuery<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  options: AsyncQueryOptions = {},
): AsyncQueryResult<T> {
  return usePollingQuery(fetcher, undefined, options);
}

function fallbackExecCopy(text: string): boolean {
  if (typeof document === 'undefined' || !document.body) {
    return false;
  }
  const prevActive = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const dialogContainer = prevActive?.closest('[role="dialog"]');
  const container = dialogContainer instanceof HTMLElement ? dialogContainer : document.body;

  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.setAttribute('aria-hidden', 'true');
  textarea.tabIndex = -1;
  Object.assign(textarea.style, {
    position: 'fixed',
    top: '0',
    left: '-9999px',
    opacity: '0',
    pointerEvents: 'none',
  });

  container.appendChild(textarea);
  let copiedOk = false;
  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    copiedOk = typeof document.execCommand === 'function' && document.execCommand('copy');
  } catch {
    copiedOk = false;
  } finally {
    textarea.remove();
    prevActive?.focus({ preventScroll: true });
  }
  return copiedOk;
}

/** Copies text to the clipboard (with non-secure HTTP & Dialog focus-trap fallback) and exposes a transient `copied` indicator. */
export function useCopyToClipboard(timeoutMs = 1500): {
  copied: boolean;
  copy: (text: string) => void;
} {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    },
    [],
  );

  const markCopied = useCallback(() => {
    setCopied(true);
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      setCopied(false);
    }, timeoutMs);
  }, [timeoutMs]);

  const copy = useCallback(
    (text: string) => {
      if (
        typeof navigator !== 'undefined' &&
        typeof navigator.clipboard?.writeText === 'function'
      ) {
        navigator.clipboard.writeText(text).then(
          () => {
            markCopied();
          },
          () => {
            if (fallbackExecCopy(text)) {
              markCopied();
            }
          },
        );
        return;
      }
      if (fallbackExecCopy(text)) {
        markCopied();
      }
    },
    [markCopied],
  );

  return { copied, copy };
}
