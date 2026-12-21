/**
 * The real Add a device dialog for the short-screen audience popover test (TON-340 review M1).
 * The test mounts it with the app stylesheet and a populated member roster.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, queryKeys } from "@ton618/core";
import { NavigationProvider } from "../../navigation";
import { AddDeviceDialog } from "../desktop-device-cards";

const queryClient = createDefaultQueryClient();
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const navigation = {
  pathname: "/devices",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

queryClient.setQueryData(queryKeys.auth.me(), {
  userId: "owner",
  kind: "user",
  role: "owner",
  activeWorkspaceId: "team",
  workspaceId: "team",
  workspaces: [{ id: "team", role: "owner" }],
});
createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <AddDeviceDialog open onOpenChange={() => undefined} />
    </NavigationProvider>
  </CoreProvider>,
);
