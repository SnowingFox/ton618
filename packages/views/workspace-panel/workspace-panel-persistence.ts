import {
  DESKTOP_PENDING_SANDBOX_ID,
  desktopTabId,
  isDesktopTabId,
  isFlowTabId,
  isIssueTabId,
  isSideTabId,
  parseSideTabId,
  type SideTabId,
} from "./panel-tab-ids";
import { documentTabId, isBrowserPageTabId, isDocumentTabId, type DocumentTabId } from "./document-tab-ids";
import { MAX_RECENT_DOCUMENTS } from "./panel-tab-moves";
import { isPreviewTabId } from "./preview-tab-ids";
import { isLegacySideChatId } from "./side-chat-store";
import { isShellTabId, parseShellTabId } from "./shell-tab-ids";
import {
  WORKSPACE_PANEL_TABS,
  seedLegacyCaptainOpenTabs,
} from "./workspace-panel-tab-registry";
import type {
  WorkspacePanelTab,
  WorkspacePanelTabId,
  WorkspacePanelThreadState,
} from "./workspace-panel-store";

/** Most bots whose panel tabs are remembered across reloads. */
export const WORKSPACE_PANEL_PERSIST_MAX_ENTRIES = 200;

/** Most other threads whose tabs are remembered (TON-219, TON-623); they never push a bot out. */
const MAX_SAVED_THREAD_PAGES = 50;

/** Most tabs opened from a link that a page saves. */
export const MAX_SAVED_THREAD_TABS = 7;

export const WORKSPACE_PANEL_PERSIST_KEY = "ton618.workspace-panel";

/**
 * v2 (TON-320): Flows, Outcomes, Issues, Drive, Memory, and Integrations are stored explicitly in
 * `openTabs` instead of being force-injected on render, so closing any tab except Overview persists.
 */
export const WORKSPACE_PANEL_PERSIST_VERSION = 2;

export interface PersistedWorkspacePanelThreadState {
  activeTab: WorkspacePanelTabId;
  openTabs: WorkspacePanelTabId[];
  isBot: boolean;
  linkedTabs?: SideTabId[];
  previewTab?: WorkspacePanelTabId;
  recentDocuments?: DocumentTabId[];
}

export interface PersistedWorkspacePanelState {
  byThread: Record<string, PersistedWorkspacePanelThreadState>;
}

function isWorkspacePanelTab(tab: unknown): tab is WorkspacePanelTab {
  return (
    typeof tab === "string" &&
    (WORKSPACE_PANEL_TABS as readonly string[]).includes(tab)
  );
}

function isWorkspacePanelTabId(tab: unknown): tab is WorkspacePanelTabId {
  return (
    typeof tab === "string" &&
    (isWorkspacePanelTab(tab) ||
      (isIssueTabId(tab) && tab.trim() === tab) ||
      (isSideTabId(tab) && tab.trim() === tab) ||
      (isFlowTabId(tab) && tab.trim() === tab) ||
      (isShellTabId(tab) && tab.trim() === tab && parseShellTabId(tab) !== null) ||
      (isDesktopTabId(tab) && tab.trim() === tab) ||
      (isPreviewTabId(tab) && tab.trim() === tab) ||
      isDocumentTabId(tab))
  );
}

/** A tab showing a thread; an old local side chat is not one. */
function isThreadTabId(tab: string): tab is SideTabId {
  return isSideTabId(tab) && !isLegacySideChatId(parseSideTabId(tab) ?? "");
}

/**
 * The tabs worth saving. Of the tabs opened from a link only the newest, and always the open one;
 * a side thread has no other way back, so it stays. The page behind +, a subagent of the live turn
 * and pages of the browser are not saved: the browser says itself which ones it has.
 */
function savedTabs(entry: WorkspacePanelThreadState): Pick<PersistedWorkspacePanelThreadState, "openTabs" | "linkedTabs"> {
  const linked = (entry.linkedTabs ?? []).filter((tab) => entry.openTabs.includes(tab));
  const newest = [...linked].sort((a, b) => Number(b === entry.activeTab) - Number(a === entry.activeTab)).slice(0, MAX_SAVED_THREAD_TABS);
  const dropped = new Set<string>(linked.filter((tab) => !newest.includes(tab)));
  const openTabs = entry.openTabs.filter(
    (tab) => tab !== "new" && !isBrowserPageTabId(tab) && !dropped.has(tab) && (entry.isBot || tab !== "subagent"),
  );
  const linkedTabs = linked.filter((tab) => !dropped.has(tab));
  return { openTabs, ...(linkedTabs.length > 0 ? { linkedTabs } : {}) };
}

/** The most recently updated entries (insertion order is recency), bots and others counted apart. */
function newestEntries<T>(entries: [string, T][], isBot: (entry: T) => boolean): [string, T][] {
  const keep = new Set([
    ...entries.filter(([, e]) => isBot(e)).slice(-WORKSPACE_PANEL_PERSIST_MAX_ENTRIES),
    ...entries.filter(([, e]) => !isBot(e)).slice(-MAX_SAVED_THREAD_PAGES),
  ]);
  return entries.filter((entry) => keep.has(entry));
}

/** A page of an ordinary thread is worth its place once something was opened on it. */
function hasOwnTabs(entry: WorkspacePanelThreadState): boolean {
  return Boolean(entry.recentDocuments?.length) || savedTabs(entry).openTabs.some((tab) => tab !== "overview" && tab !== "issues");
}

/** What is written to storage, without transient focus state. */
export function partializeWorkspacePanelState(
  byThread: Record<string, WorkspacePanelThreadState>,
): PersistedWorkspacePanelState {
  const worthSaving = Object.entries(byThread).filter(([, entry]) => entry && (entry.isBot || hasOwnTabs(entry)));
  const kept = newestEntries(worthSaving, (entry) => Boolean(entry.isBot));
  const out: Record<string, PersistedWorkspacePanelThreadState> = {};
  for (const [threadId, entry] of kept) {
    const saved = savedTabs(entry);
    out[threadId] = {
      activeTab: saved.openTabs.includes(entry.activeTab) ? entry.activeTab : "overview",
      isBot: Boolean(entry.isBot),
      ...saved,
      ...(entry.previewTab && saved.openTabs.includes(entry.previewTab) ? { previewTab: entry.previewTab } : {}),
      ...(entry.recentDocuments?.length ? { recentDocuments: [...entry.recentDocuments] } : {}),
    };
  }
  return { byThread: out };
}

function sanitizePersistedEntry(value: unknown): WorkspacePanelThreadState | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  if (!Array.isArray(raw.openTabs)) return null;
  const tabs: WorkspacePanelTabId[] = ["overview"];
  for (const tab of raw.openTabs) {
    if (!isWorkspacePanelTabId(tab) || tabs.includes(tab)) continue;
    // Drop ephemeral pending shell/desktop tabs on reload (the wake never completed).
    if (isShellTabId(tab) && parseShellTabId(tab)?.pending) continue;
    if (tab === desktopTabId(DESKTOP_PENDING_SANDBOX_ID)) continue;
    tabs.push(tab);
  }
  const activeTab =
    isWorkspacePanelTabId(raw.activeTab) && tabs.includes(raw.activeTab)
      ? raw.activeTab
      : "overview";
  // Until TON-623 the file of the captain's home that was open lay beside the tabs.
  const homeFile = typeof raw.focusedBotFilePath === "string" ? documentTabId("home", raw.focusedBotFilePath) : null;
  if (homeFile && tabs.includes("files") && !tabs.includes(homeFile)) tabs.splice(tabs.indexOf("files") + 1, 0, homeFile);
  const recent = Array.isArray(raw.recentDocuments) ? raw.recentDocuments : [];
  return {
    activeTab,
    openTabs: tabs,
    activeSubagentTaskId: null,
    focusedIssueId: null,
    focusedWorkspaceDir: null,
    previewTab: tabs.find((tab) => tab === raw.previewTab) ?? null,
    recentDocuments: recent.filter((t): t is DocumentTabId => typeof t === "string" && isDocumentTabId(t)).slice(0, MAX_RECENT_DOCUMENTS),
    isBot: raw.isBot !== false,
    linkedTabs: Array.isArray(raw.linkedTabs) ? tabs.filter(isThreadTabId).filter((tab) => (raw.linkedTabs as unknown[]).includes(tab)) : undefined,
    restoredTabs: tabs.filter(isThreadTabId),
  };
}

/** Validates stored panel state: unknown tabs and malformed entries are dropped. */
export function sanitizePersistedWorkspacePanel(
  value: unknown,
): Record<string, WorkspacePanelThreadState> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const byThread = (value as { byThread?: unknown }).byThread;
  if (!byThread || typeof byThread !== "object" || Array.isArray(byThread)) return {};
  const entries = newestEntries(
    Object.entries(byThread as Record<string, unknown>),
    (raw) => (raw as { isBot?: unknown } | null)?.isBot !== false,
  );
  const out: Record<string, WorkspacePanelThreadState> = {};
  for (const [threadId, raw] of entries) {
    if (!threadId) continue;
    const entry = sanitizePersistedEntry(raw);
    if (entry) out[threadId] = entry;
  }
  return out;
}

/**
 * Migrate persisted panel state across storage versions.
 * v1 -> v2 seeds the former resident captain tabs into `openTabs` once so upgrading does not
 * wipe a user's existing tabs, while subsequent closes persist cleanly at v2.
 */
export function migratePersistedWorkspacePanel(
  persisted: unknown,
  version: number,
): PersistedWorkspacePanelState {
  const sanitized = sanitizePersistedWorkspacePanel(persisted);
  if (version >= WORKSPACE_PANEL_PERSIST_VERSION) {
    return partializeWorkspacePanelState(sanitized);
  }
  const migrated: Record<string, WorkspacePanelThreadState> = {};
  for (const [threadId, entry] of Object.entries(sanitized)) {
    const openTabs = seedLegacyCaptainOpenTabs(entry.openTabs);
    migrated[threadId] = {
      ...entry,
      openTabs,
      activeTab: openTabs.includes(entry.activeTab) ? entry.activeTab : "overview",
    };
  }
  return partializeWorkspacePanelState(migrated);
}
