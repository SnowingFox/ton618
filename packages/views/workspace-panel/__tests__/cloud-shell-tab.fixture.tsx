/** The Shell tab of a Cloud thread, the real component in a real browser (TON-431). The page answers its socket and requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, type CloudSandbox } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { DesktopTab } from "../desktop-tab";
import { ShellTab } from "../shell-tab";

declare global {
  interface Window {
    setCanEdit?: (may: boolean) => void;
    /** noVNC takes no replaced socket, so a desktop needs a real server. */
    desktopServer?: string;
  }
}

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false } });
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: window.desktopServer ?? "wss://fixture.invalid", openExternal: () => undefined };

/** ?desktop: the test gives and takes the right to edit while the tab stays open. */
function Desktop({ may }: { may: boolean }) {
  const [canEdit, setCanEdit] = React.useState(may);
  React.useEffect(() => {
    window.setCanEdit = setCanEdit;
  }, []);
  return <DesktopTab threadId="t-1" sandboxId="sbx_1" sandbox={{ id: "sbx_1", state: "running" } as CloudSandbox} canEdit={canEdit} />;
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <TooltipProvider>
      <div className="flex h-dvh flex-col">
        {location.search.startsWith("?desktop") ? <Desktop may={location.search !== "?desktop-reader"} /> : <ShellTab tabId="shell:sbx_1" threadId="t-1" sandboxId="sbx_1" instance={1} active readOnly={location.search === "?reader"} onSandboxResolved={() => undefined} />}
      </div>
    </TooltipProvider>
  </CoreProvider>,
);
