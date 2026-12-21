import * as React from "react";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  resetClientStateForWorkspaceSwitch,
  useDevices,
} from "@ton618/core";
import { Button } from "@ton618/ui";
import { DeviceConfigDrawer } from "../device-config-drawer";
import { useNewDevice } from "../device-pairing";

const queryClient = createDefaultQueryClient();
window.addEventListener("devices.changed", () => {
  void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
});
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

// Leave the watcher mounted across the production workspace reset.
function Fixture() {
  const [open, setOpen] = React.useState(false);
  const { data, refetch } = useDevices();
  const fresh = useNewDevice(true, "personal");
  const device = data?.[0];
  return (
    <>
      <output>{fresh?.name ?? "Waiting"}</output>
      <Button onClick={() => void refetch()}>Refresh</Button>
      <Button onClick={() => resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "next" })}>
        Switch workspace
      </Button>
      {device && <Button onClick={() => setOpen(true)}>Configure</Button>}
      {open && device && <DeviceConfigDrawer device={device} onClose={() => setOpen(false)} />}
    </>
  );
}

queryClient.setQueryData(queryKeys.auth.me(), {
  userId: "owner",
  kind: "user",
  role: "owner",
  activeWorkspaceId: "team",
  workspaces: [
    { id: "team", role: "owner" },
    { id: "next", role: "owner" },
  ],
});
createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <Fixture />
  </CoreProvider>,
);
