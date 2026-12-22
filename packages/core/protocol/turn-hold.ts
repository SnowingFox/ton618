/** GET /api/admin/turn-hold (server operator only): new turns wait while an update is installed. */
export interface TurnHold {
  active: boolean;
  startedAt?: string;
  startedBy?: string;
  heldUntil?: string;
  endedAt?: string;
  /** resumed: an operator ended it. expired: its time was over. */
  endedReason?: "resumed" | "expired" | "";
  /** Turns that still run, on every server that shares the database. */
  runningTurns: number;
  /** Running turns that wait for an answer or an approval: they have no end of their own. */
  awaitingPerson: number;
  waitingMessages: number;
  waitingThreads: number;
}

export const DEFAULT_TURN_HOLD_MINUTES = 15;
export const MAX_TURN_HOLD_MINUTES = 60;
