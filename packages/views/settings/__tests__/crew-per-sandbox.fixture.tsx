/** The memory card of Settings > Usage > Sandboxes with both settings. The test answers its requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, queryKeys, resetClientStateForWorkspaceSwitch, useWorkspaceStore } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { NavigationProvider, type NavigationAdapter } from "../../navigation";
import { SandboxMemoryCard } from "../usage/sandbox-memory-card";

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const nav: NavigationAdapter = { pathname: "/settings/usage", searchParams: new URLSearchParams(), hash: "", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined };

const queryClient = createDefaultQueryClient();
useWorkspaceStore.getState().setLastUserId("ada");
useWorkspaceStore.getState().setActiveWorkspaceId("first");
Object.assign(window, {
  readAgain: () => void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() }),
  switchWorkspace: () => resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "second" }),
});

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={nav}>
      <div className="mx-auto max-w-3xl p-4"><SandboxMemoryCard onOpenSandbox={() => undefined} /></div>
    </NavigationProvider>
    <Toaster />
  </CoreProvider>,
);
