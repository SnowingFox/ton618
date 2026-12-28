import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { MachinesPage } from "../machines-page";

const queryClient = createDefaultQueryClient();
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const nav = {
  pathname: "/devices",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

queryClient.setQueryData(queryKeys.auth.me(), {
  userId: "user-1",
  kind: "user",
  role: "owner",
  signedIn: true,
  activeWorkspaceId: "ws-1",
  workspaces: [{ id: "ws-1", name: "Acme", role: "owner" }],
});

createRoot(document.getElementById("root")!).render(
  <MemoryRouter initialEntries={["/devices"]}>
    <NavigationProvider adapter={nav}>
      <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <TooltipProvider>
          <MachinesPage />
        </TooltipProvider>
      </CoreProvider>
    </NavigationProvider>
  </MemoryRouter>,
);
