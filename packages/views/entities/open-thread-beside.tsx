import * as React from "react";
import { useShellStore } from "@ton618/core";
import { isMobileViewport } from "../composer/use-is-mobile";
import { AppLink, threadRoutePath, useOptionalNavigation, type AppLinkProps, type ThreadRouteTarget } from "../navigation";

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

export type OpenThread = (thread: ThreadRouteTarget) => void;

/** Opens a thread by the rule, seen from where the caller sits. */
export function useOpenThread(): OpenThread {
  const pageThreadId = React.useContext(PageThreadContext);
  const nav = useOptionalNavigation();
  return React.useCallback(
    (thread) => {
      // The width is read on the click: a long chat has hundreds of links, none of them subscribes.
      if (pageThreadId && opensBeside({ pageThreadId, threadId: thread.id, isPhone: isMobileViewport() })) {
        useShellStore.getState().openRightPanel({ kind: "thread", threadId: pageThreadId, openThreadId: thread.id });
        return;
      }
      nav?.push(threadRoutePath(thread));
    },
    [pageThreadId, nav],
  );
}

/** A link to a thread that follows the rule. Cmd, Ctrl and middle click open a browser tab. */
export function ThreadLink({ thread, onClick, ...props }: Omit<AppLinkProps, "to"> & { thread: ThreadRouteTarget }): React.JSX.Element {
  const openThread = useOpenThread();
  return (
    <AppLink
      {...props}
      to={threadRoutePath(thread)}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
        event.preventDefault();
        openThread(thread);
      }}
    />
  );
}
