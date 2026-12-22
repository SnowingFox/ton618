import { afterAll, beforeAll } from "bun:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import type * as React from "react";

/**
 * Mounts a real React client root in bun tests with no DOM library: hooks, effects and the
 * scheduler run for real, but components must render nothing (return `null`). That is enough to
 * test effect and update ordering, e.g. that a burst of synchronous store commits never
 * chains past React's nested-update limit (TON-95).
 *
 * Call `useHeadlessReactRoot()` at the top of a test file. The globals React's client
 * renderer reads are installed before the tests and restored after, once its scheduler has
 * drained, so SSR tests in the same process still see no DOM. Roots a test left mounted are
 * unmounted first: one that stays subscribed to a store would render in the next test file, where
 * `window` is gone.
 */
export function useHeadlessReactRoot(): void {
  const g = globalThis as Record<string, unknown>;
  const keys = [
    "window",
    "document",
    "HTMLIFrameElement",
    "requestAnimationFrame",
    "cancelAnimationFrame",
  ] as const;
  const saved = new Map<string, unknown>();
  beforeAll(() => {
    for (const key of keys) saved.set(key, g[key]);
    g.window ??= globalThis;
    g.document ??= { activeElement: null };
    g.HTMLIFrameElement ??= class {};
    g.requestAnimationFrame ??= (cb: (t: number) => void) => setTimeout(() => cb(Date.now()), 16);
    g.cancelAnimationFrame ??= (id: ReturnType<typeof setTimeout>) => clearTimeout(id);
  });
  afterAll(async () => {
    for (const root of mounted.splice(0)) flushSync(() => root.unmount());
    // React flushes passive effects on a later scheduler task; let it finish first.
    await new Promise((resolve) => setTimeout(resolve, 50));
    for (const key of keys) {
      const value = saved.get(key);
      if (value === undefined) delete g[key];
      else g[key] = value;
    }
  });
}

function headlessContainer(): HTMLElement {
  const ownerDocument = {
    nodeType: 9,
    activeElement: null,
    defaultView: globalThis,
    addEventListener() {},
    removeEventListener() {},
  };
  return {
    nodeType: 1,
    nodeName: "DIV",
    tagName: "DIV",
    ownerDocument,
    addEventListener() {},
    removeEventListener() {},
  } as unknown as HTMLElement;
}

const mounted: Root[] = [];

/** Renders `element` synchronously into a fresh headless root. */
export function mountHeadless(element: React.ReactNode): Root {
  const root = createRoot(headlessContainer());
  mounted.push(root);
  flushSync(() => root.render(element));
  return root;
}
