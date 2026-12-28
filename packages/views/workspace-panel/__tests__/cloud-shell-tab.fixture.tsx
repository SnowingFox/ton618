/** The Shell tab of a Cloud thread, the real component in a real browser (TON-431). The page answers its socket and requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, type CloudSandbox } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { DesktopTab } from "../desktop-tab";
import { askForScreen } from "../screen-asks";
import { ShellTab } from "../shell-tab";

declare global {
  interface Window {
    setCanEdit?: (may: boolean) => void;
    setPanelOpen?: (open: boolean) => void;
    setSandboxState?: (state: CloudSandbox["state"]) => void;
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
  return <DesktopTab threadId="t-1" sandboxId="sbx_1" sandbox={useSandbox(query.has("paused") ? "paused" : "running")} canEdit={canEdit} />;
}

/** ?asked: somebody clicked for the tab. Without it the page opens it by itself, as after a reload. */
const query = new URLSearchParams(location.search);
if (query.has("asked")) for (const screen of ["shell", "desktop"] as const) askForScreen("t-1", screen, "sbx_1");

/** The thread's sandbox, as the app hears about it. */
function useSandbox(first: CloudSandbox["state"]): CloudSandbox {
  const [state, setState] = React.useState(first);
  React.useEffect(() => {
    window.setSandboxState = setState;
  }, []);
  return React.useMemo(() => ({ id: "sbx_1", state }) as CloudSandbox, [state]);
}

/** The panel is closed and opened again. */
function Shell() {
  const sandbox = useSandbox("running");
  const [open, setOpen] = React.useState(true);
  React.useEffect(() => {
    window.setPanelOpen = setOpen;
  }, []);
  if (!open) return null;
  return <ShellTab tabId="shell:sbx_1" threadId="t-1" sandboxId="sbx_1" sandbox={sandbox} sandboxLoaded instance={1} active readOnly={query.has("reader")} onSandboxResolved={() => undefined} />;
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <TooltipProvider>
      <div className="flex h-dvh flex-col">
        {query.has("beside") && <textarea aria-label="Chat" />}
        {query.has("desktop") || query.has("desktop-reader") ? <Desktop may={!query.has("desktop-reader")} /> : <Shell />}
      </div>
      <Toaster />
    </TooltipProvider>
  </CoreProvider>,
);
