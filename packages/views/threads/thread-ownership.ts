import type { Thread, WhoAmI } from "@galaxia/core";

/** Who is looking, as far as thread ownership goes. */
export type ThreadViewer = Pick<WhoAmI, "kind" | "userId"> | null | undefined;

export interface ThreadOwnershipOptions {
  /**
   * Only threads the viewer created (the sidebar). Without it, a thread the viewer may edit
   * counts too (the Threads page's My threads).
   */
  creatorOnly?: boolean;
}

/**
 * True when `thread` is mine (TON-161): I created it, or (unless `creatorOnly`) I am one of its
 * editors. On a self-hosted local server the local owner also owns threads that have no creator
 * (older rows from before sign-in existed). While the viewer is unknown nothing is filtered: the
 * server already scoped the list, and the sidebar must not empty out while who-am-I loads.
 */
export function isMyThread(
  thread: Pick<Thread, "createdByUserId" | "editorUserIds">,
  viewer: ThreadViewer,
  options: ThreadOwnershipOptions = {},
): boolean {
  if (!viewer) return true;
  const uid = (viewer.userId ?? "").trim();
  const creator = (thread.createdByUserId ?? "").trim();
  if (!creator) return viewer.kind === "local_owner";
  if (!uid) return false;
  if (creator === uid) return true;
  return !options.creatorOnly && (thread.editorUserIds ?? []).includes(uid);
}

/** `threads` that are mine (see `isMyThread`); the input array itself when nothing is dropped. */
export function filterMyThreads<T extends Pick<Thread, "createdByUserId" | "editorUserIds">>(
  threads: readonly T[],
  viewer: ThreadViewer,
  options: ThreadOwnershipOptions = {},
): readonly T[] {
  if (!viewer) return threads;
  const out = threads.filter((t) => isMyThread(t, viewer, options));
  return out.length === threads.length ? threads : out;
}
