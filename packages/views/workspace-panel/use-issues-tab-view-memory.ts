import * as React from "react";
import { writeIssuesTabView, type IssuesTabViewState } from "./issues-tab-view-cache";

type ViewSnapshot = Omit<IssuesTabViewState, "scrollTop" | "anchorCode" | "anchorOffset">;

const VIEWPORT = '[data-slot="panel-scroll-viewport"]';
const ROW = '[data-slot="issue-row"]';

/** The first issue row whose top edge is at or below the viewport top, with its offset. */
function topAnchor(root: HTMLElement, viewport: HTMLElement): { code?: string; offset?: number } {
  const top = viewport.getBoundingClientRect().top;
  for (const row of root.querySelectorAll<HTMLElement>(ROW)) {
    const rowTop = row.getBoundingClientRect().top;
    if (rowTop >= top - 1) return { code: row.dataset.issueCode, offset: rowTop - top };
  }
  return {};
}

/**
 * Remembers the panel Issues tab's view for its thread (TON-338 L1). On unmount (opening an issue
 * swaps the keyed tab body) it stores the view plus the scroll position and the issue row at the
 * top of the viewport; once rows are back after a remount it scrolls to that row (or the saved
 * offset when the row is gone), so the reader returns to the same place.
 */
export function useIssuesTabViewMemory(
  threadId: string,
  snapshot: ViewSnapshot,
  restored: IssuesTabViewState | undefined,
  ready: boolean,
): React.RefObject<HTMLDivElement | null> {
  const rootRef = React.useRef<HTMLDivElement>(null);
  const snapshotRef = React.useRef(snapshot);
  snapshotRef.current = snapshot;
  const scrollTopRef = React.useRef(restored?.scrollTop ?? 0);
  const restoredOnce = React.useRef(!restored);

  // Scroll back once rows are mounted.
  React.useLayoutEffect(() => {
    if (!ready || restoredOnce.current) return;
    restoredOnce.current = true;
    const root = rootRef.current;
    const viewport = root?.closest<HTMLElement>(VIEWPORT);
    if (!root || !viewport || !restored) return;
    const anchor = restored.anchorCode
      ? root.querySelector<HTMLElement>(`${ROW}[data-issue-code="${CSS.escape(restored.anchorCode)}"]`)
      : null;
    if (anchor) {
      const delta = anchor.getBoundingClientRect().top - viewport.getBoundingClientRect().top;
      viewport.scrollTop += delta - (restored.anchorOffset ?? 0);
    } else {
      viewport.scrollTop = restored.scrollTop;
    }
    scrollTopRef.current = viewport.scrollTop;
  }, [ready, restored]);

  // Track the scroll position and save the view when the tab goes away.
  React.useLayoutEffect(() => {
    const root = rootRef.current;
    const viewport = root?.closest<HTMLElement>(VIEWPORT);
    const onScroll = () => {
      if (viewport) scrollTopRef.current = viewport.scrollTop;
    };
    viewport?.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      viewport?.removeEventListener("scroll", onScroll);
      // Layout cleanups run before the DOM is removed, so the rows can still be measured.
      const anchor = root && viewport ? topAnchor(root, viewport) : {};
      writeIssuesTabView(threadId, {
        ...snapshotRef.current,
        scrollTop: scrollTopRef.current,
        anchorCode: anchor.code,
        anchorOffset: anchor.offset,
      });
    };
  }, [threadId]);

  return rootRef;
}
