import { useCallback, useEffect, useState } from 'react';
import { api } from '../api/client';
import type { Tape } from '../api/types';
import { errorMessage } from './format';

export function useAvailableTapes(enabled: boolean) {
  const [candidates, setCandidates] = useState<Tape[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    if (!enabled) {
      setCandidates([]);
      setSelected([]);
      setLoading(false);
      setLoadError(null);
      return;
    }
    let active = true;
    setLoading(true);
    setSelected([]);
    setLoadError(null);
    api
      .getHardware()
      .then((hw) => {
        if (!active) return;
        const available = hw.tapes.filter(
          (tp) => !tp.pool_id && tp.status !== 'damaged' && tp.location_type !== 'offline',
        );
        setCandidates(available);
      })
      .catch((err: unknown) => {
        if (active) setLoadError(errorMessage(err));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [enabled]);

  const toggleTag = useCallback((tag: string) => {
    setSelected((prev) =>
      prev.includes(tag) ? prev.filter((item) => item !== tag) : [...prev, tag],
    );
  }, []);

  return { candidates, selected, loading, loadError, toggleTag };
}
