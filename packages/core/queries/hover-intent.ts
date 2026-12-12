/** How long a pointer has to rest on a thread row before its detail is prefetched. */
export const PREFETCH_HOVER_INTENT_MS = 150;

export interface HoverIntent {
  /** Pointer entered (or focus moved to) `key`; `fire` runs once it stays `delayMs`. */
  enter(key: string): void;
  /** Pointer left `key` (or any row when omitted); a pending `fire` is cancelled. */
  leave(key?: string): void;
  /** Cancel any pending `fire` (unmount). */
  cancel(): void;
}

/**
 * Fires `fire(key)` only after the pointer rests on one row for `delayMs`, so sweeping
 * across a list does not start a request per row passed over. Moving to another row
 * restarts the wait for that row.
 */
export function createHoverIntent(
  fire: (key: string) => void,
  delayMs: number = PREFETCH_HOVER_INTENT_MS,
  timers: {
    setTimeout: (fn: () => void, ms: number) => unknown;
    clearTimeout: (handle: unknown) => void;
  } = {
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
  },
): HoverIntent {
  let pendingKey: string | null = null;
  let handle: unknown = null;

  const cancel = () => {
    if (handle !== null) timers.clearTimeout(handle);
    handle = null;
    pendingKey = null;
  };

  return {
    enter(key) {
      if (!key) return;
      if (pendingKey === key && handle !== null) return;
      cancel();
      pendingKey = key;
      handle = timers.setTimeout(() => {
        handle = null;
        pendingKey = null;
        fire(key);
      }, delayMs);
    },
    leave(key) {
      if (key !== undefined && key !== pendingKey) return;
      cancel();
    },
    cancel,
  };
}
