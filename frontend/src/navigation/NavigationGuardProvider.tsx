import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { useI18n } from '../i18n/context';
import { NavigationGuardContext } from './context';

function resolveInternalAnchorTarget(event: MouseEvent, currentPath: string): string | null {
  if (
    event.defaultPrevented ||
    event.button !== 0 ||
    event.metaKey ||
    event.altKey ||
    event.ctrlKey ||
    event.shiftKey
  ) {
    return null;
  }
  const target = event.target instanceof Element ? event.target : null;
  const anchor = target?.closest<HTMLAnchorElement>('a[href]');
  if (!anchor || anchor.hasAttribute('download')) {
    return null;
  }
  if (anchor.target && anchor.target !== '_self') {
    return null;
  }
  const rawHref = anchor.getAttribute('href') ?? '';
  if (!rawHref || rawHref.startsWith('#') || /^(mailto:|tel:|javascript:)/i.test(rawHref)) {
    return null;
  }
  try {
    const parsed = new URL(anchor.href, window.location.href);
    if (parsed.origin !== window.location.origin) {
      return null;
    }
    const nextPath = `${parsed.pathname}${parsed.search}${parsed.hash}`;
    return nextPath === currentPath ? null : nextPath;
  } catch {
    return null;
  }
}

export function NavigationGuardProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const location = useLocation();
  const navigate = useNavigate();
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

  const currentPath = `${location.pathname}${location.search}${location.hash}`;

  useEffect(() => {
    if (!blocked) return undefined;

    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };

    const handleDocumentClick = (event: MouseEvent) => {
      const targetPath = resolveInternalAnchorTarget(event, currentPath);
      if (!targetPath) return;
      event.preventDefault();
      event.stopPropagation();
      setPendingAction({ run: () => navigate(targetPath) });
    };

    window.addEventListener('beforeunload', handleBeforeUnload);
    document.addEventListener('click', handleDocumentClick, true);
    return () => {
      window.removeEventListener('beforeunload', handleBeforeUnload);
      document.removeEventListener('click', handleDocumentClick, true);
    };
  }, [blocked, currentPath, navigate]);

  const value = useMemo(
    () => ({ registerBlocker, confirmNavigation }),
    [registerBlocker, confirmNavigation],
  );

  return (
    <NavigationGuardContext.Provider value={value}>
      {children}
      <ConfirmDialog
        open={Boolean(pendingAction)}
        title={t('upload.leaveTitle')}
        description={t('upload.leaveBody')}
        cancelLabel={t('upload.leaveStay')}
        confirmLabel={t('upload.leaveConfirm')}
        confirmColor="warning"
        onCancel={() => setPendingAction(null)}
        onConfirm={() => {
          const action = pendingAction;
          setPendingAction(null);
          action?.run();
        }}
      />
    </NavigationGuardContext.Provider>
  );
}
