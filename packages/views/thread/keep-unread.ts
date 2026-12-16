import * as React from "react";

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
