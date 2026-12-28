import type { WorkspacePanelTabId, WorkspacePanelThreadState } from "./workspace-panel-store";
import {
  DEFAULT_CAPTAIN_PANEL_TABS,
  DEFAULT_CONNECTOR_PANEL_TABS,
  DEFAULT_WORKSTREAM_PANEL_TABS,
} from "./workspace-panel-tab-registry";

export interface WorkspacePanelDefaults {
  isBot?: boolean;
  hasProject?: boolean;
  isWorkstream?: boolean;
  isConnector?: boolean;
}

function makeDefaultPanelState(
  openTabs: readonly WorkspacePanelTabId[],
): WorkspacePanelThreadState {
  return {
    activeTab: "overview",
    openTabs: [...openTabs],
    activeSubagentTaskId: null,
    focusedIssueId: null,
    focusedBotFilePath: null,
    focusedWorkspaceDir: null,
  };
}

export const DEFAULT_WORKSPACE_PANEL_CAPTAIN: WorkspacePanelThreadState =
  makeDefaultPanelState(DEFAULT_CAPTAIN_PANEL_TABS);

export const DEFAULT_WORKSPACE_PANEL_CONNECTOR: WorkspacePanelThreadState =
  makeDefaultPanelState(DEFAULT_CONNECTOR_PANEL_TABS);

export const DEFAULT_WORKSPACE_PANEL_WORKSTREAM: WorkspacePanelThreadState =
  makeDefaultPanelState(DEFAULT_WORKSTREAM_PANEL_TABS);

export const DEFAULT_WORKSPACE_PANEL_WITH_ISSUES: WorkspacePanelThreadState =
  makeDefaultPanelState(["overview", "issues"]);

export const DEFAULT_WORKSPACE_PANEL_MINIMAL: WorkspacePanelThreadState =
  makeDefaultPanelState(["overview"]);

export function defaultWorkspacePanelState(
  defaults?: WorkspacePanelDefaults,
): WorkspacePanelThreadState {
  if (defaults?.isBot) {
    if (defaults.isWorkstream) return DEFAULT_WORKSPACE_PANEL_WORKSTREAM;
    if (defaults.isConnector) return DEFAULT_WORKSPACE_PANEL_CONNECTOR;
    return DEFAULT_WORKSPACE_PANEL_CAPTAIN;
  }
  if (defaults?.hasProject) {
    return DEFAULT_WORKSPACE_PANEL_WITH_ISSUES;
  }
  return DEFAULT_WORKSPACE_PANEL_MINIMAL;
}
