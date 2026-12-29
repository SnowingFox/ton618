import {
  documentTabId, isBrowserPageTabId, isDocumentTabId, parseDocumentTabId,
  type BrowserTabId, type DocumentKind, type DocumentTabId,
} from "./document-tab-ids";
import { isDesktopTabId } from "./panel-tab-ids";
import { isShellTabId } from "./shell-tab-ids";
import type { WorkspacePanelTabId, WorkspacePanelThreadState } from "./workspace-panel-store";

/** Most documents that the page behind + lists as opened lately. */
export const MAX_RECENT_DOCUMENTS = 8;

/** Most closed tabs that can come back. */
const MAX_CLOSED_TABS = 10;

/** What a list opens in the one tab that the next click uses again, until it is kept. */
export interface OpenDocumentOptions {
  keep?: boolean;
}

/** A closed terminal, desktop or browser page is over: opening its tab again would show nothing. */
function canReopen(tab: WorkspacePanelTabId): boolean {
  return tab !== "new" && tab !== "subagent" && !isShellTabId(tab) && !isDesktopTabId(tab) && !isBrowserPageTabId(tab);
}

function withRecent(recent: readonly DocumentTabId[] | undefined, tab: DocumentTabId): readonly DocumentTabId[] {
  if (recent?.[0] === tab) return recent;
  return [tab, ...(recent ?? []).filter((t) => t !== tab)].slice(0, MAX_RECENT_DOCUMENTS);
}

/**
 * Shows `tab` where the page behind + stood: that page is over once something was picked on it. An
 * open tab keeps its place, and a new one goes to `at`, or to the end.
 */
export function placeTabState(prev: WorkspacePanelThreadState, tab: WorkspacePanelTabId, at?: number): WorkspacePanelThreadState {
  const open = prev.openTabs.includes(tab);
  if (open && prev.activeTab === tab) return prev;
  const fromNew = prev.activeTab === "new" && tab !== "new";
  let openTabs = prev.openTabs;
  if (fromNew) openTabs = open ? openTabs.filter((t) => t !== "new") : openTabs.map((t) => (t === "new" ? tab : t));
  else if (!open) openTabs = at === undefined ? [...openTabs, tab] : [...openTabs.slice(0, at), tab, ...openTabs.slice(at)];
  return {
    ...prev,
    activeTab: tab,
    openTabs,
    ...(isDocumentTabId(tab) ? { recentDocuments: withRecent(prev.recentDocuments, tab) } : {}),
  };
}

/** Opens a document right behind the tab it was opened from. One that isn't kept takes the place of the last such one. */
export function openDocumentTabState(prev: WorkspacePanelThreadState, tab: DocumentTabId, { keep = false }: OpenDocumentOptions = {}): WorkspacePanelThreadState {
  if (prev.openTabs.includes(tab)) {
    const shown = placeTabState(prev, tab);
    return keep ? keepTabState(shown, tab) : shown;
  }
  const last = prev.previewTab;
  if (!keep && last && prev.openTabs.includes(last)) {
    const openTabs = prev.openTabs.filter((t) => t !== "new" || prev.activeTab !== "new").map((t) => (t === last ? tab : t));
    return { ...prev, activeTab: tab, openTabs, previewTab: tab, recentDocuments: withRecent(prev.recentDocuments, tab) };
  }
  const placed = placeTabState(prev, tab, prev.openTabs.indexOf(prev.activeTab) + 1);
  return keep ? placed : { ...placed, previewTab: tab };
}

/** From now on the tab stays when another document opens. */
export function keepTabState(prev: WorkspacePanelThreadState, tab: WorkspacePanelTabId): WorkspacePanelThreadState {
  return prev.previewTab === tab ? { ...prev, previewTab: null } : prev;
}

/** Puts `tab` where `over` is. Overview stays in front. */
export function moveTabState(prev: WorkspacePanelThreadState, tab: WorkspacePanelTabId, over: WorkspacePanelTabId): WorkspacePanelThreadState {
  const to = prev.openTabs.indexOf(over);
  if (tab === over || to === -1 || !prev.openTabs.includes(tab) || tab === "overview" || over === "overview") return prev;
  const openTabs = prev.openTabs.filter((t) => t !== tab);
  openTabs.splice(to, 0, tab);
  // Who puts a tab somewhere wants to keep it there.
  return keepTabState({ ...prev, openTabs }, tab);
}

/** Notes what a closed tab was and where, so that it can come back there. */
export function rememberClosedState(prev: WorkspacePanelThreadState, next: WorkspacePanelThreadState, tab: WorkspacePanelTabId): WorkspacePanelThreadState {
  if (next === prev) return prev;
  const previewTab = next.previewTab === tab ? null : next.previewTab;
  if (!canReopen(tab)) return { ...next, previewTab };
  const closedTabs = [...(prev.closedTabs ?? []).filter((c) => c.tab !== tab), { tab, at: prev.openTabs.indexOf(tab) }].slice(-MAX_CLOSED_TABS);
  return { ...next, previewTab, closedTabs };
}

/** The tab closed last comes back to its place, and stays. */
export function reopenTabState(prev: WorkspacePanelThreadState): WorkspacePanelThreadState {
  const closed = lastClosedTab(prev);
  if (!closed) return prev;
  const closedTabs = (prev.closedTabs ?? []).slice(0, (prev.closedTabs ?? []).indexOf(closed));
  return placeTabState({ ...prev, closedTabs }, closed.tab, Math.max(1, Math.min(closed.at, prev.openTabs.length)));
}

/** What `reopenTabState` would bring back: a tab that was opened again since isn't closed any more. */
export function lastClosedTab(prev: Pick<WorkspacePanelThreadState, "closedTabs" | "openTabs">): { tab: WorkspacePanelTabId; at: number } | undefined {
  return [...(prev.closedTabs ?? [])].reverse().find((c) => !prev.openTabs.includes(c.tab));
}

/**
 * The pages the browser host has for this thread, agents' ones too. New ones go to the end without
 * taking the view, and those closed elsewhere leave.
 */
export function syncBrowserTabsState(prev: WorkspacePanelThreadState, live: readonly BrowserTabId[]): WorkspacePanelThreadState {
  const added = live.filter((t) => !prev.openTabs.includes(t));
  const gone = (t: WorkspacePanelTabId) => isBrowserPageTabId(t) && !live.includes(t);
  if (added.length === 0 && !prev.openTabs.some(gone)) return prev;
  const left = withoutTabs(prev, gone);
  return { ...prev, activeTab: left.activeTab, openTabs: [...left.openTabs, ...added] };
}

/** The neighbour to the left takes over from a tab that is gone: a document stands behind the list it was opened from. */
function withoutTabs(prev: WorkspacePanelThreadState, gone: (tab: WorkspacePanelTabId) => boolean): Pick<WorkspacePanelThreadState, "openTabs" | "activeTab"> {
  const openTabs = prev.openTabs.filter((t) => !gone(t));
  if (openTabs.includes(prev.activeTab)) return { openTabs, activeTab: prev.activeTab };
  const at = prev.openTabs.indexOf(prev.activeTab);
  return { openTabs, activeTab: prev.openTabs.slice(0, Math.max(0, at)).reverse().find((t) => !gone(t)) ?? "overview" };
}

/**
 * A file or folder got another path, or none (`to` null: deleted, or not this reader's any more).
 * Its tabs go with it, also those of everything in the folder. `from` "" means all of that kind.
 */
export function moveDocumentsState(prev: WorkspacePanelThreadState, kind: DocumentKind, from: string, to: string | null): WorkspacePanelThreadState {
  const moved = (tab: WorkspacePanelTabId): WorkspacePanelTabId | null => {
    const doc = parseDocumentTabId(tab);
    if (!doc || doc.kind !== kind || (from && doc.path !== from && !doc.path.startsWith(`${from}/`))) return tab;
    return to === null ? null : documentTabId(kind, `${to}${doc.path.slice(from.length)}`);
  };
  const all = [...prev.openTabs, ...(prev.recentDocuments ?? []), ...(prev.closedTabs ?? []).map((c) => c.tab)];
  if (all.every((t) => moved(t) === t)) return prev;
  const kept = <T extends WorkspacePanelTabId>(tabs: readonly T[]) => [...new Set(tabs.map(moved).filter((t) => t !== null))] as T[];
  const { openTabs, activeTab } = withoutTabs(prev, (t) => moved(t) === null);
  return {
    ...prev,
    openTabs: kept(openTabs),
    activeTab: moved(activeTab) ?? "overview",
    previewTab: prev.previewTab ? moved(prev.previewTab) : prev.previewTab,
    recentDocuments: kept(prev.recentDocuments ?? []),
    closedTabs: (prev.closedTabs ?? []).flatMap((c) => { const tab = moved(c.tab); return tab ? [{ ...c, tab }] : []; }),
  };
}
