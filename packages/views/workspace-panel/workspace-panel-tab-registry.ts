import type { WorkspacePanelTab, WorkspacePanelTabId } from "./workspace-panel-store";

export const WORKSPACE_PANEL_TABS = [
  "overview",
  "new",
  "flows",
  "outcomes",
  "issues",
  "drive",
  "memory",
  "integrations",
  "automations",
  "files",
  "setup",
  "changes",
  "prs",
  "subagent",
] as const;

/** Tabs that only exist on captain (bot) panels. */
export const BOT_ONLY_WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "setup",
  "integrations",
  "flows",
  "outcomes",
  "drive",
  "memory",
  "automations",
];

/** Captain tabs that do not exist on workstreams (TON-228). */
export const WORKSTREAM_EXCLUDED_WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "outcomes",
  "integrations",
];

/** Initial open tabs for a regular captain panel (only Overview is pinned; Integrations moved to Connectors hub). */
export const DEFAULT_CAPTAIN_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
  "flows",
  "outcomes",
  "issues",
  "drive",
  "memory",
];

/** Initial open tabs for a managed connector agent (`captainKind === "connector"`). */
export const DEFAULT_CONNECTOR_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
  "integrations",
  "flows",
  "issues",
  "drive",
  "memory",
];

/** Initial open tabs for a workstream panel (only Overview is pinned; the rest are closable). */
export const DEFAULT_WORKSTREAM_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
  "flows",
  "issues",
  "drive",
  "memory",
];

export function isBotOnlyWorkspacePanelTab(tab: string): boolean {
  return (BOT_ONLY_WORKSPACE_PANEL_TABS as readonly string[]).includes(tab);
}

export function isWorkstreamExcludedWorkspacePanelTab(tab: string): boolean {
  return (WORKSTREAM_EXCLUDED_WORKSPACE_PANEL_TABS as readonly string[]).includes(tab);
}

/**
 * Visible panel tabs for the strip: only Overview is pinned first. Every other tab reflects
 * `tabs` (the thread's open tabs) without re-injecting tabs the user closed (TON-320).
 * Non-bot threads drop bot-only tabs; workstreams drop Outcomes and Integrations;
 * Integrations is shown only on managed connector agents (`isConnector = true`, TON-606).
 */
export function visiblePanelTabs(
  tabs: readonly WorkspacePanelTabId[],
  isBot: boolean,
  isWorkstream = false,
  isConnector = false,
): WorkspacePanelTabId[] {
  const out: WorkspacePanelTabId[] = ["overview"];
  for (const tab of tabs) {
    if (tab === "overview" || out.includes(tab)) continue;
    if (!isBot && isBotOnlyWorkspacePanelTab(tab)) continue;
    if (isBot && isWorkstream && isWorkstreamExcludedWorkspacePanelTab(tab)) continue;
    if (tab === "integrations" && (!isBot || !isConnector)) continue;
    out.push(tab);
  }
  return out;
}

/**
 * Migrate v1 persisted captain layouts (where Flows/Outcomes/Issues/Drive/Memory/Integrations
 * were force-injected by `visiblePanelTabs`) to explicit v2 `openTabs`, keeping existing users'
 * tabs open until they close them.
 */
export function seedLegacyCaptainOpenTabs(
  tabs: readonly WorkspacePanelTabId[],
): WorkspacePanelTabId[] {
  const extras = tabs.filter(
    (tab) => !(DEFAULT_CAPTAIN_PANEL_TABS as readonly string[]).includes(tab),
  );
  return [...DEFAULT_CAPTAIN_PANEL_TABS, ...extras];
}
