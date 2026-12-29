import * as React from "react";
import { CaptainAutomationsPane } from "../automations/captain-automations-pane";
import { CaptainMemoryTab } from "../memory";
import { PanelScrollArea } from "./panel-scroll-area";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

export interface CaptainSharedContextTabsProps {
  activeTab: WorkspacePanelTabId;
  isBot: boolean;
  captainId: string;
  canEdit: boolean;
}

/** Renders the Captain/Workstream Memory and Automations tabs inside WorkspacePanel. */
export function CaptainSharedContextTabs({
  activeTab,
  isBot,
  captainId,
  canEdit,
}: CaptainSharedContextTabsProps): React.JSX.Element | null {
  if (!isBot) return null;
  if (activeTab === "memory") {
    return <CaptainMemoryTab captainId={captainId} canEdit={canEdit} />;
  }
  if (activeTab === "automations") {
    return (
      <PanelScrollArea contentClassName="px-3 py-3">
        <CaptainAutomationsPane captainId={captainId} canEdit={canEdit} />
      </PanelScrollArea>
    );
  }
  return null;
}
