import type { QueryClient } from "@tanstack/react-query";
import type { Thread } from "../protocol/targets";
import type { ThreadDetail } from "../protocol/thread-detail";

/**
 * `onlyViewer` in a cached thread detail is the server's answer to "can anybody else see this
 * thread?". A change of who can see it makes the answer unknown until the server says it again.
 */

const DETAILS = ["threads", "detail"] as const;

const sharingOf = (t: Thread) => JSON.stringify([t.visibility, t.createdByUserId, [...(t.editorUserIds ?? [])].sort()]);

/** `detail` with a newer copy of its thread. Other updates keep the answer, so nothing blinks. */
export function detailWithThread(detail: ThreadDetail, thread: Thread): ThreadDetail {
  const next = { ...detail, thread };
  if (sharingOf(detail.thread) !== sharingOf(thread)) delete next.onlyViewer;
  return next;
}

/**
 * Somebody was invited to the workspace or joined it: every thread that is not private may have a second viewer.
 * Forgets the answer at once and asks again. An answer already on its way is from before the
 * invitation, so it is dropped (invalidating does that for the threads on screen).
 */
export function forgetOpenThreads(queryClient: QueryClient): void {
  queryClient.setQueriesData<ThreadDetail>({ queryKey: DETAILS }, (detail) => {
    if (!detail?.onlyViewer || detail.thread.visibility === "private") return undefined;
    const next = { ...detail };
    delete next.onlyViewer;
    return next;
  });
  void queryClient.cancelQueries({ queryKey: DETAILS, predicate: (query) => !query.isActive() });
  void queryClient.invalidateQueries({ queryKey: DETAILS });
}

/** This browser's tabs tell each other too: the server's event may come late or, offline, not at all. */
let otherTabs: BroadcastChannel | null = null;

/** This tab made an invitation or invite link, or tried to and never heard back. */
export function announceInvite(queryClient: QueryClient): void {
  forgetOpenThreads(queryClient);
  otherTabs?.postMessage("invited");
}

/** Hear about invitations made in this browser's other tabs. Returns the way to stop. */
export function listenForInvites(queryClient: QueryClient): () => void {
  if (typeof BroadcastChannel === "undefined") return () => {};
  const channel = new BroadcastChannel("ton618.invites");
  channel.onmessage = () => forgetOpenThreads(queryClient);
  otherTabs = channel;
  return () => {
    channel.close();
    if (otherTabs === channel) otherTabs = null;
  };
}
