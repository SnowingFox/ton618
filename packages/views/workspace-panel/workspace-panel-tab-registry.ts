import type { WorkspacePanelTab, WorkspacePanelTabId } from "./workspace-panel-store";

export const WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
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
];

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

export function isBotOnlyWorkspacePanelTab(tab: string): boolean {
  return (BOT_ONLY_WORKSPACE_PANEL_TABS as readonly string[]).includes(tab);
}

/**
 * Resident tabs are always first, even for saved layouts predating them: Overview, Flows,
 * Outcomes, Issues, Drive, Memory, then an open Subagent tab (it ranks above Integrations), then Integrations
 * (TON-176: Outcomes is resident; TON-222: Drive is resident; TON-245: Memory is resident on captains & workstreams).
 */
export function visiblePanelTabs(
  tabs: readonly WorkspacePanelTabId[],
  isBot: boolean,
  isWorkstream = false,
): WorkspacePanelTabId[] {
  if (!isBot) return tabs.filter((tab) => !isBotOnlyWorkspacePanelTab(tab));
  const resident: WorkspacePanelTabId[] = tabs.includes("subagent")
    ? ["overview", "flows", "outcomes", "issues", "drive", "memory", "subagent", "integrations"]
    : ["overview", "flows", "outcomes", "issues", "drive", "memory", "integrations"];
  // A workstream (TON-228) keeps only the core collaboration tabs.
  const own = isWorkstream ? resident.filter((tab) => tab !== "outcomes" && tab !== "integrations") : resident;
  return [...own, ...tabs.filter((tab) => !resident.includes(tab))];
}
