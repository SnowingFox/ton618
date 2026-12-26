/** The page behind Settings > Usage > Sandboxes, for scripts/disk-copies.test.mjs. The test answers its requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient } from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../../navigation";
import { SandboxHistoryPage } from "../usage/sandbox-history-page";

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const nav: NavigationAdapter = { pathname: "/settings/usage/history", searchParams: new URLSearchParams(), hash: "", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined };

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={nav}>
      <div className="mx-auto max-w-3xl p-4"><SandboxHistoryPage /></div>
    </NavigationProvider>
  </CoreProvider>,
);
