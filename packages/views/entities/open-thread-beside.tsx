import * as React from "react";
import { useShellStore } from "@ton618/core";
import { isMobileViewport } from "../composer/use-is-mobile";
import { AppLink, threadRoutePath, useOptionalNavigation, type AppLinkProps, type ThreadRouteTarget } from "../navigation";
import { requestFocusTurn } from "../thread/use-focus-turn";

/** The thread whose page a link sits on; null everywhere else, and inside the pane. */
const PageThreadContext = React.createContext<string | null>(null);

/**
 * Marks what belongs to a thread's page (TON-219): a click on another thread in here opens it as a
 * tab in that page's right pane. The pane itself sets null, so its links open the full page.
 */
export function ThreadPageScope({ threadId, children }: { threadId: string | null; children: React.ReactNode }): React.JSX.Element {
  return <PageThreadContext.Provider value={threadId}>{children}</PageThreadContext.Provider>;
}

/** The one rule for a plain click on a thread: beside the chat, or on its full page. */
export function opensBeside({ pageThreadId, threadId, isPhone }: {
  pageThreadId: string | null;
  threadId: string;
  /** A phone has no room beside the chat. */
  isPhone: boolean;
}): boolean {
  return !isPhone && Boolean(pageThreadId) && Boolean(threadId) && threadId !== pageThreadId;
}

/** Opens the thread, and with `turnId` goes to that turn. */
export type OpenThread = (thread: ThreadRouteTarget, turnId?: string) => void;

/** `turnId` may name one message of the turn: `<turn>/<steer id>` or `<turn>/answer` (TON-428). */

/** A thread's address; with a turn, the one its page scrolls to. */
function threadAddress(thread: ThreadRouteTarget, turnId?: string): string {
  return turnId ? `${threadRoutePath(thread)}#turn-${encodeURIComponent(turnId)}` : threadRoutePath(thread);
}

/** Opens a thread by the rule, seen from where the caller sits. */
export function useOpenThread(): OpenThread {
  const pageThreadId = React.useContext(PageThreadContext);
  const nav = useOptionalNavigation();
  return React.useCallback(
    (thread, turnId) => {
      // The width is read on the click: a long chat has hundreds of links, none of them subscribes.
      if (pageThreadId && opensBeside({ pageThreadId, threadId: thread.id, isPhone: isMobileViewport() })) {
        if (turnId) requestFocusTurn({ threadId: thread.id, turnId });
        useShellStore.getState().openRightPanel({ kind: "thread", threadId: pageThreadId, openThreadId: thread.id });
        return;
      }
      if (turnId && thread.id === pageThreadId) requestFocusTurn({ threadId: thread.id, turnId });
      else nav?.push(threadAddress(thread, turnId));
    },
    [pageThreadId, nav],
  );
}

/**
 * A link to a thread, or to one of its turns, that follows the rule. Cmd, Ctrl and middle click open
 * a browser tab, where the `#turn-…` in the address leads to the turn.
 */
export function ThreadLink({ thread, turnId, onClick, ...props }: Omit<AppLinkProps, "to"> & {
  thread: ThreadRouteTarget;
  turnId?: string;
}): React.JSX.Element {
  const openThread = useOpenThread();
  return (
    <AppLink
      {...props}
      to={threadAddress(thread, turnId)}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
        event.preventDefault();
        openThread(thread, turnId);
      }}
    />
  );
}
