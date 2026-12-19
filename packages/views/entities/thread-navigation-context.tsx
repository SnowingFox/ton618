import * as React from "react";
import type { NavigationAdapter } from "../navigation";

/**
 * Handler provided by a thread page so clicking a reference to another thread from inside
 * the thread (transcript chips, crew update lines, Overview/Flows/Issues/PR rows) opens it
 * in the right workspace pane instead of navigating away from the current thread.
 *
 * Left sidebar and Threads page sit outside this provider, so they keep full-page navigation.
 */
export type OpenThreadHandler = (threadId: string, isCaptain?: boolean) => void;

const ThreadNavigationContext = React.createContext<OpenThreadHandler | null>(null);

export interface ThreadNavigationProviderProps {
  onOpenThread: OpenThreadHandler | null;
  children: React.ReactNode;
}

export function ThreadNavigationProvider({
  onOpenThread,
  children,
}: ThreadNavigationProviderProps): React.JSX.Element {
  return (
    <ThreadNavigationContext.Provider value={onOpenThread}>
      {children}
    </ThreadNavigationContext.Provider>
  );
}

/** Returns the enclosing thread page's right-pane thread opener, or null outside a thread view. */
export function useThreadNavigation(): OpenThreadHandler | null {
  return React.useContext(ThreadNavigationContext);
}

/** True when a click carries a modifier or non-primary button (Cmd/Ctrl/middle-click → full link). */
export function isModifiedLinkClick(
  event: Pick<React.MouseEvent, "metaKey" | "ctrlKey" | "shiftKey" | "altKey" | "button">,
): boolean {
  return event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0;
}

/**
 * Handles Cmd/Ctrl/Shift/Alt clicks or middle-clicks on thread links, invoking
 * `nav.openInNewTab(href)` (for Electron desktop tabs & web new-tab handling) when available.
 * Returns true if the click was modified and handled/delegated.
 */
export function handleModifiedLinkClick(
  event: React.MouseEvent,
  href: string,
  nav: NavigationAdapter | null,
): boolean {
  if (!isModifiedLinkClick(event)) return false;
  if (nav?.openInNewTab) {
    event.preventDefault();
    event.stopPropagation();
    nav.openInNewTab(href);
  }
  return true;
}

/** Handles middle-click (`onAuxClick`, button 1) via `nav.openInNewTab` when available. */
export function handleMiddleAuxClick(
  event: React.MouseEvent,
  href: string,
  nav: NavigationAdapter | null,
): void {
  if (event.button === 1 && nav?.openInNewTab) {
    event.preventDefault();
    event.stopPropagation();
    nav.openInNewTab(href);
  }
}
