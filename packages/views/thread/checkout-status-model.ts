import type { Thread } from "@galaxia/core";

/** A live checkout phase older than this is stale (e.g. server restarted mid-clone). */
export const CHECKOUT_STALE_MS = 30 * 60_000;

/** True while the thread's repository is being cloned or prepared (sends are queued). */
export function isCheckoutPreparing(thread: Pick<Thread, "checkoutStatus"> | undefined): boolean {
  const p = thread?.checkoutStatus?.phase;
  return p === "cloning" || p === "preparing";
}

/** Copy for a message queued while the repository isn't ready yet. */
export function queuedForCheckoutHint(repo: string | undefined): string {
  return `Queued, starts when ${repo?.trim() || "the repository"} is ready`;
}
