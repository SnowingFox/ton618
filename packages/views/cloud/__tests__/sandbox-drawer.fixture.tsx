/** The drawer of Usage > Sandboxes with the app's own resets, for scripts/sandbox-action-answers.test.mjs. HTTP is mocked by the test. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, resetClientStateForAuthChange, resetClientStateForWorkspaceSwitch } from "@ton618/core";
import { forgetThread } from "../../../core/queries/thread-access-loss";
import { NavigationProvider } from "../../navigation";
import { SandboxDrawer } from "../sandbox-drawer";

declare global {
  interface Window {
    drawer: { enter: (userId: string) => void; leave: () => void; move: () => void; reread: () => void; forget: (threadId: string) => void };
  }
}

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const nav = { pathname: "/settings/usage", searchParams: new URLSearchParams(location.search), hash: "#sandboxes", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined };
const root = createRoot(document.getElementById("root")!);
const queryClient = createDefaultQueryClient();

window.drawer = {
  enter: (userId) => {
    resetClientStateForAuthChange({ queryClient, nextSession: { workspaceId: "ws", userId } });
    root.render(
      <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={nav}>
          <SandboxDrawer sandboxId="sbx_1" onOpen={() => undefined} onClose={() => undefined} />
        </NavigationProvider>
      </CoreProvider>,
    );
  },
  leave: () => {
    resetClientStateForAuthChange({ queryClient });
    root.render(<p>Signed out</p>);
  },
  move: () => resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "other" }),
  reread: () => void queryClient.invalidateQueries({ queryKey: ["cloud", "sandbox"] }),
  forget: (threadId) => forgetThread(queryClient, threadId),
};
window.drawer.enter("ada");
