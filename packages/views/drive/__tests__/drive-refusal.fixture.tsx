/** A captain's Drive tab in a real browser. The test answers its requests and refuses them later. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, queryKeys } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { CaptainDriveTab } from "../captain-drive-tab";

const queryClient = createDefaultQueryClient();
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };

declare global {
  interface Window {
    /** Reads what is on screen again, as after an event of the Drive. */
    readAgain: () => Promise<void>;
  }
}
window.readAgain = () => queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain("cap") });

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <div className="flex h-dvh flex-col"><CaptainDriveTab captainId="cap" /></div>
    <Toaster />
  </CoreProvider>,
);
