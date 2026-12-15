/**
 * Coalesces items pushed between two animation frames into one `apply` call (TON-147).
 *
 * A thread socket delivers every stream delta as its own task, so applying them per
 * microtask meant one store commit, and one synchronous React render of the transcript,
 * per delta: 1,000+ commits a second while a model streams fast. One commit per frame is
 * all the screen can show.
 *
 * Flushes on the next animation frame, or after `maxWaitMs` when frames are not running (a
 * hidden tab), whichever comes first. `flush()` applies what is pending right away (turn
 * boundaries, disposal), and `dispose()` drops it.
 */
export interface FrameBatcher<T> {
  push(item: T): void;
  /** Apply pending items now (no-op when empty). */
  flush(): void;
  /** Cancel scheduled work and drop pending items. */
  dispose(): void;
  /** Items waiting for the next flush (tests). */
  readonly size: number;
}

export interface FrameBatcherOptions {
  /** Fallback when no frame comes (hidden tab, headless runtime). Default 100 ms. */
  maxWaitMs?: number;
  requestFrame?: (cb: () => void) => number;
  cancelFrame?: (id: number) => void;
  setTimer?: (cb: () => void, ms: number) => unknown;
  clearTimer?: (id: unknown) => void;
}

export function createFrameBatcher<T>(
  apply: (items: T[]) => void,
  options: FrameBatcherOptions = {},
): FrameBatcher<T> {
  const g = globalThis as {
    requestAnimationFrame?: (cb: () => void) => number;
    cancelAnimationFrame?: (id: number) => void;
  };
  const requestFrame =
    options.requestFrame ??
    (typeof g.requestAnimationFrame === "function"
      ? (cb: () => void) => g.requestAnimationFrame!(cb)
      : undefined);
  const cancelFrame =
    options.cancelFrame ??
    (typeof g.cancelAnimationFrame === "function"
      ? (id: number) => g.cancelAnimationFrame!(id)
      : undefined);
  const setTimer = options.setTimer ?? ((cb: () => void, ms: number) => setTimeout(cb, ms));
  const clearTimer =
    options.clearTimer ?? ((id: unknown) => clearTimeout(id as ReturnType<typeof setTimeout>));
  const maxWaitMs = options.maxWaitMs ?? 100;

  let pending: T[] = [];
  let frameId: number | null = null;
  let timerId: unknown = null;
  let disposed = false;

  const cancelScheduled = () => {
    if (frameId !== null && cancelFrame) cancelFrame(frameId);
    if (timerId !== null) clearTimer(timerId);
    frameId = null;
    timerId = null;
  };

  const flush = () => {
    cancelScheduled();
    if (disposed || pending.length === 0) {
      pending = [];
      return;
    }
    const items = pending;
    pending = [];
    apply(items);
  };

  return {
    push(item) {
      if (disposed) return;
      pending.push(item);
      if (frameId !== null || timerId !== null) return;
      if (requestFrame) frameId = requestFrame(flush);
      timerId = setTimer(flush, maxWaitMs);
    },
    flush,
    dispose() {
      disposed = true;
      cancelScheduled();
      pending = [];
    },
    get size() {
      return pending.length;
    },
  };
}
