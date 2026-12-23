import * as React from "react";
import { useSetThreadUnread, type Thread } from "@ton618/core";

/**
 * "Mark as unread" pressed while a thread is open must survive until the next open (TON-170),
 * while any other unread mark is cleared on open. The ⋯ menu records the press here; the
 * thread page reads it. Module state: one open thread view at a time.
 */
const marked = new Set<string>();

export function markedUnreadThisVisit(threadId: string): void {
  marked.add(threadId);
}

export function clearedUnreadThisVisit(threadId: string): void {
  marked.delete(threadId);
}

/** A ref that is true while the person has marked `threadId` unread during this visit. */
export function useKeepUnreadWhileOpen(threadId: string | undefined): { readonly current: boolean } {
  const ref = React.useMemo(
    () => ({
      get current() {
        return threadId ? marked.has(threadId) : false;
      },
    }),
    [threadId],
  );
  // A new visit starts fresh: leaving the thread forgets the press.
  React.useEffect(() => {
    if (!threadId) return;
    marked.delete(threadId);
    return () => {
      marked.delete(threadId);
    };
  }, [threadId]);
  return ref;
}

/**
 * Opening a thread reads it (TON-170): while it is open, any unread mark that shows up (cached or
 * freshly fetched, e.g. set from another device) is cleared, unless the person pressed "Mark as
 * unread" here during this visit; that mark stays until the next open.
 */
export function useReadWhileOpen(thread: Pick<Thread, "id" | "unread"> | undefined): void {
  const setThreadUnread = useSetThreadUnread();
  const keepUnread = useKeepUnreadWhileOpen(thread?.id);
  React.useEffect(() => {
    if (!thread?.unread || keepUnread.current || setThreadUnread.isPending) return;
    setThreadUnread.mutate({ id: thread.id, unread: false });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [thread?.id, thread?.unread]);
}
