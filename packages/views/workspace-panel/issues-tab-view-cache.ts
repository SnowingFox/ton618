import { registerClientStateResetListener } from "@ton618/core";

/**
 * In-memory view state of a thread's panel Issues tab (TON-338 L1). Opening an issue swaps the
 * tab body for the detail tab, which unmounts the list; this remembers what the reader had open
 * so returning shows the same rows at the same place instead of page one at the top. Keyed by
 * thread, bounded, never persisted, and cleared on sign-out and workspace switches.
 */

export const MAX_ISSUES_TAB_VIEW_ENTRIES = 30;

export interface IssuesTabViewState {
  /** The paging key the limits belong to (scope, search, filters, display options). */
  pagingKey: string;
  /** Rows revealed per status group (or the flat list). */
  limits: Record<string, number>;
  /** Scroll offset of the panel viewport when the list was left. */
  scrollTop: number;
  /** Issue code at the top of the viewport, to restore by row when sizes changed. */
  anchorCode?: string;
  /** Pixels between the anchor row's top and the viewport's top. */
  anchorOffset?: number;
  scope: string;
  search: string;
  searchOpen: boolean;
  statuses: string[];
  priorities: string[];
  labels: string[];
  groupByStatus: boolean;
  showSubIssues: boolean;
  collapsed: string[];
}

const views = new Map<string, IssuesTabViewState>();

export function readIssuesTabView(threadId: string): IssuesTabViewState | undefined {
  return views.get(threadId);
}

export function writeIssuesTabView(threadId: string, state: IssuesTabViewState): void {
  views.delete(threadId);
  views.set(threadId, state);
  while (views.size > MAX_ISSUES_TAB_VIEW_ENTRIES) {
    const oldest = views.keys().next().value;
    if (oldest === undefined) break;
    views.delete(oldest);
  }
}

export function clearIssuesTabViews(): void {
  views.clear();
}

registerClientStateResetListener(() => {
  clearIssuesTabViews();
});
