import { createContext, useContext } from 'react';
import type { AuthMe } from '../api/types';

export const API_KEY_STORAGE_KEY = 'octopus.apiKey';

interface AuthContextValue {
  apiKey: string;
  me: AuthMe | null;
  loading: boolean;
  isFullAccess: boolean;
  canReadPool: (poolIdOrName: string) => boolean;
  canWritePool: (poolIdOrName: string) => boolean;
  signIn: (key: string) => Promise<void>;
  signOut: () => void;
}

export const AuthContext = createContext<AuthContextValue | null>(null);

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error('useAuth must be used within AuthProvider');
  }
  return ctx;
}
