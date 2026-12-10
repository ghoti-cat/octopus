import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useBeforeUnload, useBlocker, type BlockerFunction } from 'react-router-dom';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { useI18n } from '../i18n/context';
import { NavigationGuardContext } from './context';

export function NavigationGuardProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const blockerIdsRef = useRef<Set<string>>(new Set());
  const [blocked, setBlocked] = useState(false);
  const [pendingAction, setPendingAction] = useState<{ run: () => void } | null>(null);

  const registerBlocker = useCallback((id: string) => {
    blockerIdsRef.current.add(id);
    setBlocked(true);
    return () => {
      blockerIdsRef.current.delete(id);
      if (blockerIdsRef.current.size === 0) {
        setBlocked(false);
      }
    };
  }, []);

  const confirmNavigation = useCallback((proceed: () => void) => {
    if (blockerIdsRef.current.size === 0) {
      proceed();
      return;
    }
    setPendingAction({ run: proceed });
  }, []);

  useBeforeUnload(
    useCallback(
      (event) => {
        if (!blocked) return;
        event.preventDefault();
        event.returnValue = '';
      },
      [blocked],
    ),
  );

  const shouldBlock = useCallback<BlockerFunction>(
    ({ currentLocation, nextLocation }) => {
      if (!blocked) return false;
      if (currentLocation.pathname !== nextLocation.pathname) return true;
      const currentTab = new URLSearchParams(currentLocation.search).get('tab');
      const nextTab = new URLSearchParams(nextLocation.search).get('tab');
      return currentTab !== nextTab;
    },
    [blocked],
  );

  const blocker = useBlocker(shouldBlock);

  useEffect(() => {
    if (!blocked && blocker.state === 'blocked') {
      blocker.proceed();
    }
  }, [blocked, blocker]);

  const value = useMemo(
    () => ({ registerBlocker, confirmNavigation }),
    [registerBlocker, confirmNavigation],
  );

  const dialogOpen = blocker.state === 'blocked' || Boolean(pendingAction);

  const handleCancel = () => {
    if (blocker.state === 'blocked') {
      blocker.reset();
    }
    setPendingAction(null);
  };

  const handleConfirm = () => {
    if (blocker.state === 'blocked') {
      blocker.proceed();
    }
    const action = pendingAction;
    setPendingAction(null);
    action?.run();
  };

  return (
    <NavigationGuardContext.Provider value={value}>
      {children}
      <ConfirmDialog
        open={dialogOpen}
        title={t('upload.leaveTitle')}
        description={t('upload.leaveBody')}
        cancelLabel={t('upload.leaveStay')}
        confirmLabel={t('upload.leaveConfirm')}
        confirmColor="warning"
        onCancel={handleCancel}
        onConfirm={handleConfirm}
      />
    </NavigationGuardContext.Provider>
  );
}
