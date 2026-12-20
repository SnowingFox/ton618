import * as React from "react";
import { registerClientStateResetListener, type DiffFileSummary } from "@ton618/core";
import { parseUnifiedDiff, type LineChangeKind } from "@ton618/ui";

export type ThreadWorkspaceTab =
  | { kind: "thread" }
  | { kind: "files" }
  | { kind: "changes" }
  | { kind: "file"; path: string }
  | { kind: "browser"; tabId: string };

export interface ThreadWorkspaceState {
  activeTab: ThreadWorkspaceTab;
  filesTabOpen: boolean;
  changesTabOpen: boolean;
  openFilePaths: string[];
  /** Incremented whenever `+` opens the Files tab so the filter input focuses. */
  focusFilesFilterNonce: number;
}

export const DEFAULT_THREAD_WORKSPACE: ThreadWorkspaceState = {
  activeTab: { kind: "thread" },
  filesTabOpen: false,
  changesTabOpen: false,
  openFilePaths: [],
  focusFilesFilterNonce: 0,
};

export function isSameTab(
  a: ThreadWorkspaceTab,
  b: ThreadWorkspaceTab,
): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "file" && b.kind === "file") return a.path === b.path;
  if (a.kind === "browser" && b.kind === "browser") return a.tabId === b.tabId;
  return true;
}

/** Show a browser tab (the strip itself lists the thread's tabs from the desktop host). */
export function openBrowserTabState(
  prev: ThreadWorkspaceState,
  tabId: string,
): ThreadWorkspaceState {
  if (!tabId) return prev;
  if (prev.activeTab.kind === "browser" && prev.activeTab.tabId === tabId) {
    return prev;
  }
  return { ...prev, activeTab: { kind: "browser", tabId } };
}

/**
 * The browser tab list changed (an agent or the user closed a tab): if the active tab is a
 * browser tab that no longer exists, fall back to a neighbour or the thread.
 */
export function reconcileBrowserTabsState(
  prev: ThreadWorkspaceState,
  liveTabIds: string[],
): ThreadWorkspaceState {
  if (prev.activeTab.kind !== "browser") return prev;
  if (liveTabIds.includes(prev.activeTab.tabId)) return prev;
  const last = liveTabIds[liveTabIds.length - 1];
  return {
    ...prev,
    activeTab: last ? { kind: "browser", tabId: last } : { kind: "thread" },
  };
}

export function openFilesTabState(
  prev: ThreadWorkspaceState,
  opts: { focusFilter?: boolean } = {},
): ThreadWorkspaceState {
  return {
    ...prev,
    filesTabOpen: true,
    activeTab: { kind: "files" },
    focusFilesFilterNonce: opts.focusFilter
      ? prev.focusFilesFilterNonce + 1
      : prev.focusFilesFilterNonce,
  };
}

export function openChangesTabState(
  prev: ThreadWorkspaceState,
): ThreadWorkspaceState {
  return {
    ...prev,
    changesTabOpen: true,
    activeTab: { kind: "changes" },
  };
}

export function openFileTabState(
  prev: ThreadWorkspaceState,
  filePath: string,
): ThreadWorkspaceState {
  const clean = filePath.replace(/\\/g, "/").replace(/^\.\/+/, "").trim();
  if (!clean) return prev;
  const exists = prev.openFilePaths.includes(clean);
  return {
    ...prev,
    filesTabOpen: true,
    openFilePaths: exists ? prev.openFilePaths : [...prev.openFilePaths, clean],
    activeTab: { kind: "file", path: clean },
  };
}

export function closeWorkspaceTabState(
  prev: ThreadWorkspaceState,
  target: Exclude<ThreadWorkspaceTab, { kind: "thread" }>,
): ThreadWorkspaceState {
  if (target.kind === "files") {
    const nextActive: ThreadWorkspaceTab =
      prev.activeTab.kind === "files"
        ? prev.openFilePaths.length > 0
          ? { kind: "file", path: prev.openFilePaths[0]! }
          : prev.changesTabOpen
            ? { kind: "changes" }
            : { kind: "thread" }
        : prev.activeTab;
    return { ...prev, filesTabOpen: false, activeTab: nextActive };
  }

  if (target.kind === "browser") {
    // Closing the tab itself happens on the host; here only the selection moves.
    if (
      prev.activeTab.kind !== "browser" ||
      prev.activeTab.tabId !== target.tabId
    ) {
      return prev;
    }
    return { ...prev, activeTab: { kind: "thread" } };
  }

  if (target.kind === "changes") {
    const nextActive: ThreadWorkspaceTab =
      prev.activeTab.kind === "changes"
        ? prev.openFilePaths.length > 0
          ? {
              kind: "file",
              path: prev.openFilePaths[prev.openFilePaths.length - 1]!,
            }
          : prev.filesTabOpen
            ? { kind: "files" }
            : { kind: "thread" }
        : prev.activeTab;
    return { ...prev, changesTabOpen: false, activeTab: nextActive };
  }

  const idx = prev.openFilePaths.indexOf(target.path);
  if (idx === -1) return prev;
  const nextPaths = prev.openFilePaths.filter((p) => p !== target.path);
  let nextActive = prev.activeTab;
  if (prev.activeTab.kind === "file" && prev.activeTab.path === target.path) {
    if (nextPaths.length > 0) {
      const fallbackIdx = Math.min(idx, nextPaths.length - 1);
      nextActive = { kind: "file", path: nextPaths[fallbackIdx]! };
    } else if (prev.filesTabOpen) {
      nextActive = { kind: "files" };
    } else if (prev.changesTabOpen) {
      nextActive = { kind: "changes" };
    } else {
      nextActive = { kind: "thread" };
    }
  }

  return {
    ...prev,
    openFilePaths: nextPaths,
    activeTab: nextActive,
  };
}

/**
 * Extract 1-indexed new-file line change markers (`add` vs `modify`) from a
 * unified diff so the file viewer highlights modified regions in its gutter.
 */
export function extractFileLineChanges(
  diff: DiffFileSummary | undefined,
): Map<number, LineChangeKind> {
  const changes = new Map<number, LineChangeKind>();
  if (!diff?.patch) return changes;

  const lines = parseUnifiedDiff(diff.patch);
  let i = 0;
  while (i < lines.length) {
    const cur = lines[i];
    if (!cur) break;
    if (cur.type === "del") {
      let delCount = 0;
      while (i < lines.length && lines[i]?.type === "del") {
        delCount += 1;
        i += 1;
      }
      let paired = 0;
      while (i < lines.length && lines[i]?.type === "add") {
        const addLine = lines[i]!;
        if (addLine.newLine !== undefined) {
          changes.set(addLine.newLine, paired < delCount ? "modify" : "add");
        }
        paired += 1;
        i += 1;
      }
      continue;
    }
    if (cur.type === "add" && cur.newLine !== undefined) {
      changes.set(cur.newLine, "add");
    }
    i += 1;
  }
  return changes;
}

export interface ThreadWorkspaceStore {
  byThread: Record<string, ThreadWorkspaceState>;
  setActiveTab: (threadId: string, tab: ThreadWorkspaceTab) => void;
  openFilesTab: (threadId: string, opts?: { focusFilter?: boolean }) => void;
  toggleFilesTab: (threadId: string) => void;
  openChangesTab: (threadId: string) => void;
  toggleChangesTab: (threadId: string) => void;
  openFileTab: (threadId: string, path: string) => void;
  openBrowserTab: (threadId: string, tabId: string) => void;
  reconcileBrowserTabs: (threadId: string, liveTabIds: string[]) => void;
  closeTab: (
    threadId: string,
    tab: Exclude<ThreadWorkspaceTab, { kind: "thread" }>,
  ) => void;
}

function getOrDefault(
  map: Record<string, ThreadWorkspaceState>,
  threadId: string,
): ThreadWorkspaceState {
  return map[threadId] ?? DEFAULT_THREAD_WORKSPACE;
}

let workspaceByThread: Record<string, ThreadWorkspaceState> = {};
const listeners = new Set<() => void>();

function updateThreadWorkspace(
  threadId: string,
  updater: (cur: ThreadWorkspaceState) => ThreadWorkspaceState,
): void {
  const cur = getOrDefault(workspaceByThread, threadId);
  const next = updater(cur);
  if (next === cur) return;
  workspaceByThread = { ...workspaceByThread, [threadId]: next };
  snapshotRef = { byThread: workspaceByThread, ...STORE_ACTIONS };
  for (const listener of listeners) listener();
}

function subscribeStore(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const STORE_ACTIONS: Omit<ThreadWorkspaceStore, "byThread"> = {
  setActiveTab: (threadId, tab) =>
    updateThreadWorkspace(threadId, (cur) => {
      if (tab.kind === "file") return openFileTabState(cur, tab.path);
      if (tab.kind === "browser") return openBrowserTabState(cur, tab.tabId);
      return {
        ...cur,
        activeTab: tab,
        filesTabOpen: tab.kind === "files" ? true : cur.filesTabOpen,
        changesTabOpen: tab.kind === "changes" ? true : cur.changesTabOpen,
      };
    }),
  openFilesTab: (threadId, opts) =>
    updateThreadWorkspace(threadId, (cur) => openFilesTabState(cur, opts)),
  toggleFilesTab: (threadId) =>
    updateThreadWorkspace(threadId, (cur) =>
      cur.activeTab.kind === "files"
        ? { ...cur, activeTab: { kind: "thread" } }
        : openFilesTabState(cur),
    ),
  openChangesTab: (threadId) =>
    updateThreadWorkspace(threadId, (cur) => openChangesTabState(cur)),
  toggleChangesTab: (threadId) =>
    updateThreadWorkspace(threadId, (cur) =>
      cur.activeTab.kind === "changes"
        ? { ...cur, activeTab: { kind: "thread" } }
        : openChangesTabState(cur),
    ),
  openFileTab: (threadId, path) =>
    updateThreadWorkspace(threadId, (cur) => openFileTabState(cur, path)),
  openBrowserTab: (threadId, tabId) =>
    updateThreadWorkspace(threadId, (cur) => openBrowserTabState(cur, tabId)),
  reconcileBrowserTabs: (threadId, liveTabIds) =>
    updateThreadWorkspace(threadId, (cur) =>
      reconcileBrowserTabsState(cur, liveTabIds),
    ),
  closeTab: (threadId, tab) =>
    updateThreadWorkspace(threadId, (cur) => closeWorkspaceTabState(cur, tab)),
};

let snapshotRef: ThreadWorkspaceStore = {
  byThread: workspaceByThread,
  ...STORE_ACTIONS,
};

function getSnapshot(): ThreadWorkspaceStore {
  return snapshotRef;
}

export function resetAllThreadWorkspaceTabs(): void {
  if (Object.keys(workspaceByThread).length === 0) return;
  workspaceByThread = {};
  snapshotRef = { byThread: workspaceByThread, ...STORE_ACTIONS };
  for (const listener of listeners) listener();
}

registerClientStateResetListener(() => {
  resetAllThreadWorkspaceTabs();
});

export function useThreadWorkspaceStore<T>(
  selector: (store: ThreadWorkspaceStore) => T,
): T {
  const store = React.useSyncExternalStore(
    subscribeStore,
    getSnapshot,
    getSnapshot,
  );
  return selector(store);
}
