import type { Thread, WhoAmI } from "@ton618/core";

/** Who is looking, as far as thread ownership goes. */
export type ThreadViewer = Pick<WhoAmI, "kind" | "userId"> | null | undefined;

/**
 * True when `thread` is mine (TON-161): I created it or I am one of its editors. On a
 * self-hosted local server the local owner also owns threads that have no creator (older rows
 * from before sign-in existed). While the viewer is unknown nothing is filtered: the server
 * already scoped the list, and the sidebar must not empty out while who-am-I loads.
 */
export function isMyThread(
  thread: Pick<Thread, "createdByUserId" | "editorUserIds">,
  viewer: ThreadViewer,
): boolean {
  if (!viewer) return true;
  const uid = (viewer.userId ?? "").trim();
  const creator = (thread.createdByUserId ?? "").trim();
  if (!creator) return viewer.kind === "local_owner";
  if (!uid) return false;
  return creator === uid || (thread.editorUserIds ?? []).includes(uid);
}

/** `threads` that are mine (see `isMyThread`); the input array itself when nothing is dropped. */
export function filterMyThreads<T extends Pick<Thread, "createdByUserId" | "editorUserIds">>(
  threads: readonly T[],
  viewer: ThreadViewer,
): readonly T[] {
  if (!viewer) return threads;
  const out = threads.filter((t) => isMyThread(t, viewer));
  return out.length === threads.length ? threads : out;
}
