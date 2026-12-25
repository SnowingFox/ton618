import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter, type ThreadCheckoutStatus } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { SetupEnvironmentLine } from "../setup-environment-block";
import { setupEnvironmentView } from "../setup-environment-model";

// The line of a cloud start that stopped (TON-372): scripts/stopped-start.test.mjs answers its requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const status = JSON.parse(new URLSearchParams(window.location.search).get("status") ?? "{}") as ThreadCheckoutStatus;
const view = setupEnvironmentView(status, { isCloud: true });

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="mx-auto max-w-[720px] p-6">
            {view && <SetupEnvironmentLine view={view} thread={{ id: "t", projectId: "p", targetId: "cloud", title: "New" }} />}
          </div>
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
