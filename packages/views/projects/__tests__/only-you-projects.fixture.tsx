import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, useComposerStore, useProjects, type ExecutionTarget, type PlatformAdapter, type Thread } from "@ton618/core";
import { Button, Toaster, TooltipProvider } from "@ton618/ui";
import { CaptainDialogHost } from "../../captains/captain-dialog";
import { openNewCaptainDialog } from "../../captains/captain-dialog-store";
import { HomePage } from "../../home/home-page";
import { WebNavigationProvider } from "../../navigation/web";
import { TargetFooterPopover } from "../../thread/target-footer-popover";
import { NewThreadPalette, openNewThreadPalette } from "../../threads/new-thread-palette";
import { NewWorkstreamDialogHost } from "../../workstreams/new-workstream-dialog";
import { openNewWorkstreamDialog } from "../../workstreams/workstream-dialog-store";
import { NewProjectDialog } from "../new-project-dialog";

// Every place that starts work in a project, on the real hooks: scripts/only-you-projects.test.mjs
// picks one by the path and answers its requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const MAC = { id: "mac", kind: "local", name: "Mac", status: "online", defaultCwd: "/home/mac" } as ExecutionTarget;
const THREAD = { id: "t", targetId: "mac", projectId: "p", runOn: "target", cwd: "/w/notes", branch: "main" } as Thread;

function Opened({ open, children }: { open: () => void; children: React.ReactNode }): React.JSX.Element {
  return (
    <>
      <Button variant="outline" onClick={open}>Open it</Button>
      {children}
    </>
  );
}

const remember = (): void => {
  useComposerStore.getState().setModel("m", "r");
  useComposerStore.getState().setSelectedProjectId("p");
};

function Footer(): React.JSX.Element {
  const project = useProjects().data?.find((p) => p.id === "p");
  return (
    <>
      <span data-slot="known">{project?.name}</span>
      <TargetFooterPopover thread={THREAD} target={MAC} project={project} />
    </>
  );
}

function Folder(): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  return (
    <Opened open={() => setOpen(true)}>
      <NewProjectDialog open={open} onOpenChange={setOpen} />
    </Opened>
  );
}

function Page(): React.JSX.Element {
  switch (window.location.pathname.slice(1)) {
    case "home":
      return <Opened open={remember}><HomePage /></Opened>;
    case "palette":
      return <Opened open={() => { useComposerStore.getState().setModel("m", "r"); openNewThreadPalette({ projectId: "p" }); }}><NewThreadPalette /></Opened>;
    case "resume":
      return <Opened open={() => { remember(); openNewThreadPalette(); }}><NewThreadPalette /></Opened>;
    case "workstream":
      return <Opened open={openNewWorkstreamDialog}><NewWorkstreamDialogHost /></Opened>;
    case "captain":
      return <Opened open={openNewCaptainDialog}><CaptainDialogHost /></Opened>;
    case "footer":
      return <Footer />;
    default:
      return <Folder />;
  }
}

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <Page />
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
