import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { api, setClientApiKey } from '../api/client';
import type { AuthMe } from '../api/types';
import { API_KEY_STORAGE_KEY, AuthContext } from './context';

function readStoredApiKey(): string {
  try {
    return window.localStorage.getItem(API_KEY_STORAGE_KEY) ?? '';
  } catch {
    return '';
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [apiKey, setApiKey] = useState<string>(() => {
    const initial = readStoredApiKey();
    setClientApiKey(initial);
    return initial;
  });
  const [me, setMe] = useState<AuthMe | null>(null);
  const [loading, setLoading] = useState<boolean>(() => Boolean(readStoredApiKey()));

  useEffect(() => {
    let active = true;
    const saved = readStoredApiKey();
    if (!saved) {
      setLoading(false);
      return undefined;
    }
    setClientApiKey(saved);
    api
      .getAuthMe(saved)
      .then((identity) => {
        if (active) {
          setMe(identity);
        }
      })
      .catch(() => {
        if (active) {
          setApiKey('');
          setClientApiKey('');
          setMe(null);
          try {
            window.localStorage.removeItem(API_KEY_STORAGE_KEY);
          } catch {
            // Ignore storage errors
          }
        }
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });

    return () => {
      active = false;
    };
  }, []);

  const signIn = useCallback(async (rawKey: string) => {
    const trimmed = rawKey.trim();
    const identity = await api.getAuthMe(trimmed);
    setClientApiKey(trimmed);
    setApiKey(trimmed);
    setMe(identity);
    try {
      window.localStorage.setItem(API_KEY_STORAGE_KEY, trimmed);
    } catch {
      // Ignore storage errors
    }
  }, []);

  const signOut = useCallback(() => {
    setClientApiKey('');
    setApiKey('');
    setMe(null);
    try {
      window.localStorage.removeItem(API_KEY_STORAGE_KEY);
    } catch {
      // Ignore storage errors
    }
  }, []);

  const isFullAccess = me?.role === 'full_access';

  const canReadPool = useCallback(
    (poolIdOrName: string) => {
      if (!me) return false;
      if (me.role === 'full_access') return true;
      return me.permissions.some(
        (perm) =>
          (perm.pool_id === poolIdOrName || perm.pool_name === poolIdOrName) &&
          (perm.can_read || perm.can_write),
      );
    },
    [me],
  );

  const canWritePool = useCallback(
    (poolIdOrName: string) => {
      if (!me) return false;
      if (me.role === 'full_access') return true;
      return me.permissions.some(
        (perm) =>
          (perm.pool_id === poolIdOrName || perm.pool_name === poolIdOrName) && perm.can_write,
      );
    },
    [me],
  );

  const value = useMemo(
    () => ({
      apiKey,
      me,
      loading,
      isFullAccess,
      canReadPool,
      canWritePool,
      signIn,
      signOut,
    }),
    [apiKey, me, loading, isFullAccess, canReadPool, canWritePool, signIn, signOut],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
