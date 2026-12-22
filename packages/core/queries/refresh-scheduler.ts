import type { Query, QueryClient } from "@tanstack/react-query";

/** Trailing debounce for coalescing a burst of events into one refetch. */
export const REFRESH_DEBOUNCE_MS = 400;
/** Longest wait between the first queued event and its refetch, even while events keep coming. */
export const REFRESH_MAX_WAIT_MS = 1500;

export interface RefreshScheduler {
  /** Refetch the matching queries once events settle (debounced, with a longest wait). */
  schedule(client: QueryClient): void;
  /** Drop a queued refresh because the caller refetches the same queries right now. */
  cancel(client: QueryClient): void;
}

interface RefreshState {
  debounce?: ReturnType<typeof setTimeout>;
  maxWait?: ReturnType<typeof setTimeout>;
  /** An event arrived while a read was in flight: one trailing refresh after it settles. */
  dirty: boolean;
  /** An event arrived during a read, whose answer may be older than the event. */
  overtaken?: boolean;
  /** The current refresh already skipped a gap. */
  skippedGap?: boolean;
  /** Unsubscribes the cache watcher that runs the trailing refresh. */
  watching?: () => void;
  /** Runs until the next refresh may start (`minGapMs`). */
  rest?: ReturnType<typeof setTimeout>;
}

export interface RefreshSchedulerOptions {
  /** Shortest time between two refreshes, for signals that keep arriving slower than the debounce. */
  minGapMs?: number;
}

/**
 * Coalesces "these queries are out of date" signals into as few refetches as possible (TON-338,
 * TON-360). It never aborts a read in flight, so a slow response always reaches the screen; an
 * event that arrives during a read runs exactly one more read when it settles, whoever started it.
 * State is kept per client in a WeakMap, so it is freed with the client.
 */
export function createRefreshScheduler(
  matches: (query: Query) => boolean,
  { minGapMs = 0 }: RefreshSchedulerOptions = {},
): RefreshScheduler {
  const states = new WeakMap<QueryClient, RefreshState>();
  const stateOf = (client: QueryClient): RefreshState => {
    let st = states.get(client);
    if (!st) states.set(client, (st = { dirty: false }));
    return st;
  };
  const clearTimers = (st: RefreshState): void => {
    clearTimeout(st.debounce);
    clearTimeout(st.maxWait);
    st.debounce = st.maxWait = undefined;
  };
  // An overtaken read may have put an older state on screen, so its follow-up doesn't sit out the
  // gap. Once per gap: events that keep landing during reads must not undo the limit.
  const mayStart = (st: RefreshState): boolean => !st.rest || Boolean(st.overtaken && !st.skippedGap);
  const reading = (client: QueryClient): boolean => client.isFetching({ predicate: matches }) > 0;

  // The refresh reads the server after every event queued so far, so their timers are dropped.
  const start = (client: QueryClient, st: RefreshState): void => {
    clearTimers(st);
    st.dirty = false;
    st.overtaken = false;
    st.skippedGap = st.rest !== undefined;
    if (minGapMs > 0) {
      clearTimeout(st.rest);
      st.rest = setTimeout(() => {
        st.rest = undefined;
        if (st.dirty && !st.watching) flush(client);
      }, minGapMs);
    }
    void client.invalidateQueries({ predicate: matches }, { cancelRefetch: false }).catch(() => undefined);
  };
  const startWhenIdle = (client: QueryClient, st: RefreshState): void => {
    if (st.watching) return;
    const unsubscribe = client.getQueryCache().subscribe(() => {
      if (reading(client)) return;
      st.watching = undefined;
      unsubscribe();
      if (st.dirty && mayStart(st)) start(client, st);
    });
    st.watching = unsubscribe;
  };
  const flush = (client: QueryClient): void => {
    const st = stateOf(client);
    clearTimers(st);
    if (!mayStart(st)) {
      st.dirty = true; // read once the gap is over
    } else if (reading(client)) {
      st.dirty = true;
      startWhenIdle(client, st);
    } else {
      start(client, st);
    }
  };

  return {
    schedule(client) {
      const st = stateOf(client);
      if (reading(client)) st.overtaken = true;
      clearTimeout(st.debounce);
      st.debounce = setTimeout(() => flush(client), REFRESH_DEBOUNCE_MS);
      st.maxWait ??= setTimeout(() => flush(client), REFRESH_MAX_WAIT_MS);
    },
    cancel(client) {
      const st = stateOf(client);
      clearTimers(st);
      st.dirty = false;
      st.overtaken = false;
      st.watching?.();
      st.watching = undefined;
    },
  };
}
