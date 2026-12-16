import type { Thread } from "../protocol";

/**
 * True when the thread sleeps until a pending wake-up (TON-168 fills `thread.waiting`). Needs
 * you stays a separate flag: a thread can be Waiting and need you at once (Capy thread states).
 * TON-168 ships the same helper; on rebase keep one copy.
 */
export function isThreadWaiting(thread: Pick<Thread, "waiting"> | undefined | null): boolean {
  const until = thread?.waiting?.until;
  if (!until) return false;
  const ms = Date.parse(until);
  return Number.isNaN(ms) || ms > Date.now() - 60_000;
}
