import {
  DESKTOP_PENDING_SANDBOX_ID,
  desktopTabId,
  isDesktopTabId,
  isFlowTabId,
  isIssueTabId,
  isSideTabId,
} from "./panel-tab-ids";
import { isPreviewTabId } from "./preview-tab-ids";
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

export const WORKSPACE_PANEL_PERSIST_KEY = "ton618.workspace-panel";

/**
 * v2 (TON-320): Flows, Outcomes, Issues, Drive, Memory, and Integrations are stored explicitly in
 * `openTabs` instead of being force-injected on render, so closing any tab except Overview persists.
 */
export const WORKSPACE_PANEL_PERSIST_VERSION = 2;

export interface PersistedWorkspacePanelThreadState {
  activeTab: WorkspacePanelTabId;
  openTabs: WorkspacePanelTabId[];
  isBot: true;
  focusedBotFilePath?: string | null;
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
      (isPreviewTabId(tab) && tab.trim() === tab))
  );
}

/**
 * What is written to storage: bot entries only, without transient focus state, capped
 * to the most recently updated 200 (insertion order is recency).
 */
export function partializeWorkspacePanelState(
  byThread: Record<string, WorkspacePanelThreadState>,
): PersistedWorkspacePanelState {
  const botEntries = Object.entries(byThread).filter(([, entry]) => entry?.isBot);
  const kept = botEntries.slice(
    Math.max(0, botEntries.length - WORKSPACE_PANEL_PERSIST_MAX_ENTRIES),
  );
  const out: Record<string, PersistedWorkspacePanelThreadState> = {};
  for (const [threadId, entry] of kept) {
    out[threadId] = {
      activeTab: entry.activeTab,
      openTabs: [...entry.openTabs],
      isBot: true,
      ...(entry.focusedBotFilePath
        ? { focusedBotFilePath: entry.focusedBotFilePath }
        : {}),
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
  const focusedBotFilePath =
    typeof raw.focusedBotFilePath === "string" && raw.focusedBotFilePath.trim()
      ? raw.focusedBotFilePath
      : null;
  return {
    activeTab,
    openTabs: tabs,
    activeSubagentTaskId: null,
    focusedIssueId: null,
    focusedBotFilePath,
    focusedWorkspaceDir: null,
    isBot: true,
  };
}

/** Validates stored panel state: unknown tabs and malformed entries are dropped. */
export function sanitizePersistedWorkspacePanel(
  value: unknown,
): Record<string, WorkspacePanelThreadState> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const byThread = (value as { byThread?: unknown }).byThread;
  if (!byThread || typeof byThread !== "object" || Array.isArray(byThread)) return {};
  const entries = Object.entries(byThread as Record<string, unknown>);
  const out: Record<string, WorkspacePanelThreadState> = {};
  for (const [threadId, raw] of entries.slice(
    Math.max(0, entries.length - WORKSPACE_PANEL_PERSIST_MAX_ENTRIES),
  )) {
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
