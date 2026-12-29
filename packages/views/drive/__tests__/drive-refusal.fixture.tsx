/** A captain's Drive tab in a real browser. The test answers its requests and refuses them later. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, queryKeys } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { PanelDocumentTabs } from "../../workspace-panel/panel-document-tabs";
import { getWorkspacePanelStore, useThreadWorkspacePanelState } from "../../workspace-panel/workspace-panel-store";

const queryClient = createDefaultQueryClient();
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };

declare global {
  interface Window {
    /** Reads what is on screen again, as after an event of the Drive. */
    readAgain: () => Promise<void>;
    showDrive: () => void;
  }
}
window.readAgain = () => queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain("cap") });

const DEFAULTS = { isBot: true };
const FOLDER = { byServer: false, isLoading: false, error: null, retry: () => undefined };

/** The Drive tab, and the tab of a file that is opened from it. */
function DriveTabs(): React.JSX.Element {
  const state = useThreadWorkspacePanelState("cap", DEFAULTS);
  return <PanelDocumentTabs threadId="cap" folder={FOLDER} isBot canEdit defaults={DEFAULTS} activeTab={state.activeTab} state={state} />;
}
window.showDrive = () => getWorkspacePanelStore().openTab("cap", "drive", DEFAULTS);
window.showDrive();

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <div className="flex h-dvh flex-col"><DriveTabs /></div>
    <Toaster />
  </CoreProvider>,
);
