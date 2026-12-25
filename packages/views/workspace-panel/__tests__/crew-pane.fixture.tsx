/**
 * The chip of a crew thread and the crew pane, real components in a real browser (TON-357
 * review): where a tap goes, and what the pane shows for a thread the viewer can no longer load.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, useShellStore, type Thread } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { ThreadEntityChip } from "../../entities/entity-chips";
import { ThreadPageScope } from "../../entities/open-thread-beside";
import { NavigationProvider } from "../../navigation";
import { SideThreadView } from "../side-thread-view";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false } });
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const pushed: string[] = [];
const navigation = {
  pathname: "/captains/cap-1", searchParams: new URLSearchParams(), hash: "",
  push: (to: string) => void pushed.push(to), replace: () => undefined, back: () => undefined, forward: () => undefined,
};
const captain = { id: "cap-1", title: "Atlas", isCaptain: true } as Thread;

declare global {
  interface Window {
    crewPane: { pushed: string[]; opened: () => string | null };
  }
}
window.crewPane = {
  pushed,
  opened: () => {
    const panel = useShellStore.getState().rightPanel;
    return panel?.kind === "thread" ? panel.openThreadId : null;
  },
};

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <ThreadPageScope threadId="cap-1">
          <ThreadEntityChip variant="reference" thread={{ id: "crew-7", code: "TH-7", title: "Fix migrations" }} />
        </ThreadPageScope>
        <div style={{ height: 600, display: "flex", flexDirection: "column" }}>
          <SideThreadView sideThreadId="crew-7" parent={captain} />
        </div>
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
