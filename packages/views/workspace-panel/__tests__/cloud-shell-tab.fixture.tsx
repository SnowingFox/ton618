/** The Shell tab of a Cloud thread, the real component in a real browser (TON-431). The page answers its socket and requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { DesktopTab } from "../desktop-tab";
import { ShellTab } from "../shell-tab";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false } });
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <TooltipProvider>
      <div className="flex h-dvh flex-col">
        {location.search === "?desktop-reader" ? <DesktopTab threadId="t-1" sandboxId="sbx_1" canEdit={false} /> : <ShellTab tabId="shell:sbx_1" threadId="t-1" sandboxId="sbx_1" instance={1} active readOnly={location.search === "?reader"} onSandboxResolved={() => undefined} />}
      </div>
    </TooltipProvider>
  </CoreProvider>,
);
