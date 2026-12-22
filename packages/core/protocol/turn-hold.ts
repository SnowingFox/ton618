/** GET /api/admin/turn-hold (server operator only): new turns wait while an update is installed. */
export interface TurnHold {
  active: boolean;
  /** The server can be stopped: no turn runs, every crew update is stored, no sandbox starts. */
  ready: boolean;
  startedAt?: string;
  /** A person's name, or what a deploy script calls itself. */
  startedBy?: string;
  reason?: string;
  heldUntil?: string;
  endedAt?: string;
  endedBy?: string;
  /** resumed: somebody ended it. expired: its time was over. */
  endedReason?: "resumed" | "expired" | "";
  /** Turns that still run, on every server that shares the database. */
  runningTurns: number;
  /** Running turns that wait for an answer or an approval: they have no end of their own. */
  awaitingPerson: number;
  /** Crew updates the server can't save right now. Their turns count as running. */
  unsavedUpdates?: number;
  /** Sandboxes that are being started or woken right now. */
  startingSandboxes: number;
  waitingMessages: number;
  waitingThreads: number;
}

export const DEFAULT_TURN_HOLD_MINUTES = 15;
export const MAX_TURN_HOLD_MINUTES = 60;
