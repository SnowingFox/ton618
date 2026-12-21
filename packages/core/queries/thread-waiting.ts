import type { ThreadWaiting } from "../protocol/automations";
import type { Thread } from "../protocol/targets";

/**
 * A thread is Waiting when it has a pending wake-up (a timer it set, a scheduled automation or an
 * outcome check) and no live turn. Needs-you is a separate flag: a thread can be both.
 */
export function isThreadWaiting(thread: Pick<Thread, "waiting" | "status"> | null | undefined, now = Date.now()): boolean {
  return thread?.status !== "running" && hasPendingWakeup(thread, now);
}

/** Background work can still be running while a future wake-up is scheduled. */
export function hasPendingWakeup(thread: Pick<Thread, "waiting" | "status"> | null | undefined, now = Date.now()): boolean {
  if (!thread?.waiting?.until) return false;
  const at = Date.parse(thread.waiting.until);
  // A wake-up a few seconds past due is about to fire: still Waiting until the turn starts.
  return Number.isFinite(at) && at > now - (thread.status === "running" ? 0 : 60_000);
}

/** "9:00", "Tue 9:00", "Dec 20, 9:00": the short clock of a wake-up for the Waiting line. */
export function formatWaitingUntil(until: string, now = new Date()): string {
  const at = new Date(until);
  if (Number.isNaN(at.getTime())) return "";
  const time = at.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const sameDay = at.toDateString() === now.toDateString();
  if (sameDay) return time;
  const days = (at.getTime() - now.getTime()) / 86_400_000;
  if (days > 0 && days < 6.5) {
    return `${at.toLocaleDateString(undefined, { weekday: "short" })} ${time}`;
  }
  return `${at.toLocaleDateString(undefined, { month: "short", day: "numeric" })}, ${time}`;
}

export type { ThreadWaiting };
