import { useShellStore } from "@ton618/core";

/**
 * Whether a click on a thread, on the page of `pageThreadId`, opens it in the right pane next to the
 * chat (TON-357, TON-219): only a captain's own crew, on that captain's page. A phone has no pane, and
 * every other thread keeps its full page.
 */
export function opensBesideCaptain({ pageThreadId, captainId, threadCaptainId, isPhone }: {
  pageThreadId: string | undefined;
  /** The captain of the page: the page's own thread when it is a captain. */
  captainId: string | undefined;
  threadCaptainId: string | undefined;
  isPhone: boolean;
}): boolean {
  return !isPhone && Boolean(captainId) && captainId === pageThreadId && threadCaptainId === captainId;
}

/** Opens a crew thread as a side tab in its captain's right pane; the captain's page routes it. */
export function openCrewBeside(captainId: string, crewId: string): void {
  useShellStore.getState().openRightPanel({ kind: "crew", threadId: captainId, crewId });
}
