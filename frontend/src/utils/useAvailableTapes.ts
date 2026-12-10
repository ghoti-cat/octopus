import { useCallback, useEffect, useState } from 'react';
import { api } from '../api/client';
import { useAsyncQuery } from './usePollingQuery';

export function useAvailableTapes(enabled: boolean) {
  const [selected, setSelected] = useState<string[]>([]);

  const fetchAvailable = useCallback(async (signal: AbortSignal) => {
    const hw = await api.getHardware(signal);
    return hw.tapes.filter(
      (tp) => !tp.pool_id && tp.status !== 'damaged' && tp.location_type !== 'offline',
    );
  }, []);

  const {
    data,
    loading,
    error: loadError,
  } = useAsyncQuery(fetchAvailable, { enabled, clearDataOnFetch: true });

  useEffect(() => {
    if (enabled) {
      setSelected([]);
    }
  }, [enabled]);

  const toggleTag = useCallback((tag: string) => {
    setSelected((prev) =>
      prev.includes(tag) ? prev.filter((item) => item !== tag) : [...prev, tag],
    );
  }, []);

  return { candidates: data ?? [], selected, loading, loadError, toggleTag };
}
