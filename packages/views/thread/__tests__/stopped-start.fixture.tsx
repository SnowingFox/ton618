import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, useThread, type PlatformAdapter, type ThreadCheckoutStatus } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { useLeavingCloud } from "../../cloud/use-leaving-cloud";
import { WebNavigationProvider } from "../../navigation/web";
import { SetupEnvironmentLine } from "../setup-environment-block";
import { setupEnvironmentView } from "../setup-environment-model";
import { turnSetupNote } from "../turn-setup-note";

// The line of a cloud start that stopped (TON-372): scripts/stopped-start.test.mjs answers its requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const status = JSON.parse(new URLSearchParams(window.location.search).get("status") ?? "{}") as ThreadCheckoutStatus;
const THREAD = { id: "t", projectId: "p", targetId: "cloud", title: "New" };

/** The line as the thread shows it, with what the page learned since. */
function Line(): React.ReactNode {
  const stored = useThread("t");
  const view = setupEnvironmentView(stored.data?.thread.checkoutStatus ?? status, { isCloud: true });
  if (view?.phase === "ready") return turnSetupNote(view, THREAD, []);
  return view && <SetupEnvironmentLine view={view} thread={THREAD} />;
}

/** What both menus that move a thread go by. */
function Leaving(): React.JSX.Element {
  return <output data-leaving={useLeavingCloud({ id: "t", runOn: "cloud" }).leaving} />;
}

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="mx-auto max-w-[720px] p-6">
            <Line />
            <Leaving />
          </div>
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
