import { useEffect, useState } from 'react';

/**
 * Returns `value` while `active` is true, and retains the last active value
 * once `active` flips to false (for example, while a MUI Dialog exits).
 */
export function useRetainedValue<T>(value: T, active: boolean): T {
  const [retained, setRetained] = useState<T>(value);

  useEffect(() => {
    if (active) {
      setRetained(value);
    }
  }, [active, value]);

  return active ? value : retained;
}
