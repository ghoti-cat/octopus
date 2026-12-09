import { createContext, useContext, useEffect, useId } from 'react';

interface NavigationGuardContextValue {
  registerBlocker: (id: string) => () => void;
  confirmNavigation: (proceed: () => void) => void;
}

const noopGuard: NavigationGuardContextValue = {
  registerBlocker: () => () => undefined,
  confirmNavigation: (proceed) => proceed(),
};

export const NavigationGuardContext = createContext<NavigationGuardContextValue>(noopGuard);

export function useNavigationGuard(): NavigationGuardContextValue {
  return useContext(NavigationGuardContext);
}

export function useBlockNavigation(active: boolean): void {
  const { registerBlocker } = useNavigationGuard();
  const id = useId();

  useEffect(() => {
    if (!active) return undefined;
    return registerBlocker(id);
  }, [active, id, registerBlocker]);
}
