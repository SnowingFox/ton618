import * as React from "react";
import { CaptainAutomationsPane } from "../automations/captain-automations-pane";
import { CaptainDriveTab } from "../drive";
import { CaptainMemoryTab } from "../memory";
import { PanelScrollArea } from "./panel-scroll-area";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

export interface CaptainSharedContextTabsProps {
  activeTab: WorkspacePanelTabId;
  isBot: boolean;
  captainId: string;
  focusedDrivePath?: string | null;
  onDrivePathHandled: () => void;
  canEdit: boolean;
}

/** Renders the Captain/Workstream Drive, Memory, and Automations tabs inside WorkspacePanel. */
export function CaptainSharedContextTabs({
  activeTab,
  isBot,
  captainId,
  focusedDrivePath,
  onDrivePathHandled,
  canEdit,
}: CaptainSharedContextTabsProps): React.JSX.Element | null {
  if (!isBot) return null;
  if (activeTab === "drive") {
    return (
      <CaptainDriveTab
        captainId={captainId}
        initialPath={focusedDrivePath}
        onInitialPathHandled={onDrivePathHandled}
        canEdit={canEdit}
      />
    );
  }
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
