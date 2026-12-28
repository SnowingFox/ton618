import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, useWorkspaceStore } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { CaptainDialogHost } from "../../captains/captain-dialog";
import { CaptainSettingsHost } from "../../captains/captain-settings";
import { WebNavigationProvider } from "../../navigation/web";
import { CaptainsPage } from "../../outcomes/captains-page";

const queryClient = createDefaultQueryClient();
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

const initialPath = new URLSearchParams(location.search).get("path") || "/captains";

useWorkspaceStore.getState().setLastUserId("user-1");
useWorkspaceStore.getState().setActiveWorkspaceId("ws-1");
queryClient.setQueryData(queryKeys.auth.me(), {
  userId: "user-1",
  name: "Alex Kim",
  kind: "user",
  role: "owner",
  signedIn: true,
  activeWorkspaceId: "ws-1",
  workspaces: [{ id: "ws-1", name: "Acme", role: "owner" }],
});

createRoot(document.getElementById("root")!).render(
  <MemoryRouter initialEntries={[initialPath]}>
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <Routes>
              <Route path="/captains" element={<CaptainsPage tab="captains" />} />
              <Route path="/captains/connectors" element={<CaptainsPage tab="connectors" />} />
              <Route path="/captains/outcomes" element={<CaptainsPage tab="outcomes" />} />
              <Route path="/captains/automations" element={<CaptainsPage tab="automations" />} />
              <Route path="*" element={<CaptainsPage tab="captains" />} />
            </Routes>
          </div>
          <CaptainDialogHost />
          <CaptainSettingsHost />
          <Toaster />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
