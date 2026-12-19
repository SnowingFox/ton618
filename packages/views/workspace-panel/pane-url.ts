import {
  isSideTabId,
  isThreadTabId,
  parseSideTabId,
  parseThreadTabId,
  sideTabId,
  threadTabId,
  type SideTabId,
  type ThreadTabId,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

export const PANE_SEARCH_PARAM = "pane";

export type PaneUrlTabId = ThreadTabId | SideTabId;

const LEGACY_SIDE_THREAD_PREFIX = "side-thread:";

/**
 * Parses `?pane=...` from the URL into a pane tab id (`thread:<id>` or `side:<id>`).
 * Returns null for empty, whitespace-containing, unknown, or self-referencing ids.
 */
export function parsePaneParam(
  raw: string | null | undefined,
  currentThreadId?: string,
): PaneUrlTabId | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed || /\s/.test(trimmed)) return null;
  const selfId = currentThreadId?.trim();

  if (isThreadTabId(trimmed)) {
    const id = parseThreadTabId(trimmed);
    if (!id || (selfId && id === selfId)) return null;
    return threadTabId(id);
  }
  if (isSideTabId(trimmed)) {
    const id = parseSideTabId(trimmed);
    if (!id || (selfId && id === selfId)) return null;
    return sideTabId(id);
  }
  if (
    trimmed.startsWith(LEGACY_SIDE_THREAD_PREFIX) &&
    trimmed.length > LEGACY_SIDE_THREAD_PREFIX.length
  ) {
    const id = trimmed.slice(LEGACY_SIDE_THREAD_PREFIX.length);
    if (!id || (selfId && id === selfId)) return null;
    return sideTabId(id);
  }
  return null;
}

/**
 * Serializes the right pane's active tab for `?pane=...` when the panel is open on a
 * thread or side-thread tab; returns null otherwise so non-thread tabs keep URLs clean.
 */
export function serializePaneParam(
  tab: WorkspacePanelTabId | null | undefined,
  panelOpen: boolean,
  currentThreadId?: string,
): PaneUrlTabId | null {
  if (!panelOpen || !tab) return null;
  const selfId = currentThreadId?.trim();
  if (isThreadTabId(tab)) {
    const id = parseThreadTabId(tab);
    if (!id || (selfId && id === selfId)) return null;
    return tab;
  }
  if (isSideTabId(tab)) {
    const id = parseSideTabId(tab);
    if (!id || (selfId && id === selfId)) return null;
    return tab;
  }
  return null;
}
