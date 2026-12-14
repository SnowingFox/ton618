import * as React from "react";

/** How long a turn the server no longer runs must stay quiet before its UI settles. */
export const STALE_TURN_QUIET_MS = 20_000;

export interface StaleTurnInput {
  /** The turn the stream still shows as running (null when none). */
  activeTurnId: string | null;
  /** The server explicitly says no turn is live on this thread. */
  serverSaysIdle: boolean;
  /** Last applied stream seq: changes on every event. */
  lastSeq: number;
  quietMs?: number;
}

/**
 * True when `activeTurnId` still looks running while the server says no live turn exists and
 * the stream has been quiet for `quietMs`: the UI then settles it (no spinner, steers go out).
 *
 * The verdict is pinned to the turn and the seq it was reached at, so any new event makes the
 * turn fresh again by derivation. The effect only re-arms a timer and never sets state when an
 * event arrives. TON-95: it used to reset state on every `lastSeq` change, and while a captain
 * streamed (or replayed missed events on open) each synchronous store commit flushed that
 * effect into another update, chaining past React's nested-update limit ("Maximum update
 * depth exceeded").
 */
export function useStaleTurn({
  activeTurnId,
  serverSaysIdle,
  lastSeq,
  quietMs = STALE_TURN_QUIET_MS,
}: StaleTurnInput): boolean {
  const [staleAt, setStaleAt] = React.useState<{ turnId: string; seq: number } | null>(null);

  React.useEffect(() => {
    if (!activeTurnId || !serverSaysIdle) return;
    const timer = window.setTimeout(
      () => setStaleAt({ turnId: activeTurnId, seq: lastSeq }),
      quietMs,
    );
    return () => window.clearTimeout(timer);
  }, [activeTurnId, serverSaysIdle, lastSeq, quietMs]);

  return (
    activeTurnId !== null &&
    serverSaysIdle &&
    staleAt?.turnId === activeTurnId &&
    staleAt.seq === lastSeq
  );
}
