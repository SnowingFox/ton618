import type { Thread } from "@ton618/core";

/** What a thread in the right pane is to the thread of the page. */
export type SideThreadRelation = "side" | "crew" | "other";

/** Undefined while the thread is unknown: the pane names nobody then. */
export function sideThreadRelation(
  thread: Pick<Thread, "captainId" | "parentThreadId"> | undefined,
  page: Pick<Thread, "id"> | undefined,
): SideThreadRelation | undefined {
  if (!thread || !page) return undefined;
  if (thread.parentThreadId) return thread.parentThreadId === page.id ? "side" : "other";
  return thread.captainId === page.id ? "crew" : "other";
}
