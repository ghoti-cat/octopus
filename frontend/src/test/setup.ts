import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { afterEach, beforeEach, vi } from 'vitest';

configure({ asyncUtilTimeout: 3000 });

function installMatchMedia() {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    configurable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }),
  });
}

// jsdom provides its own AbortController/AbortSignal while Node provides undici Request,
// which rejects cross-realm jsdom AbortSignals when React Router v7 builds navigation Requests.
function installJsdomRequestShim() {
  const NativeRequest = globalThis.Request;
  if (typeof NativeRequest !== 'function') return;
  try {
    const probe = new NativeRequest('http://localhost/', { signal: new AbortController().signal });
    if (probe.url) return;
  } catch {
    class JsdomCompatibleRequest extends NativeRequest {
      constructor(input: RequestInfo | URL, init?: RequestInit) {
        if (init?.signal) {
          const rest = { ...init };
          delete rest.signal;
          super(input, rest);
          return;
        }
        super(input, init);
      }
    }
    Object.defineProperty(globalThis, 'Request', {
      writable: true,
      configurable: true,
      value: JsdomCompatibleRequest,
    });
  }
}

installMatchMedia();
installJsdomRequestShim();

beforeEach(() => {
  installMatchMedia();
});

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  vi.restoreAllMocks();
});
