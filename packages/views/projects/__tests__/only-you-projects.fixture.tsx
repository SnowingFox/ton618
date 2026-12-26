import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { applyWorkspaceEventToQueryClient, CoreProvider, createDefaultQueryClient, openPersonStorage, useComposerStore, useProjects, type ExecutionTarget, type PlatformAdapter, type Thread } from "@ton618/core";
import { Button, Toaster, TooltipProvider } from "@ton618/ui";
import { CaptainDialogHost } from "../../captains/captain-dialog";
import { openEditCaptainDialog, openNewCaptainDialog } from "../../captains/captain-dialog-store";
import { HomePage } from "../../home/home-page";
import { WebNavigationProvider } from "../../navigation/web";
import { TargetFooterPopover } from "../../thread/target-footer-popover";
import { NewThreadPalette, openNewThreadPalette } from "../../threads/new-thread-palette";
import { NewWorkstreamDialogHost } from "../../workstreams/new-workstream-dialog";
import { openNewWorkstreamDialog } from "../../workstreams/workstream-dialog-store";
import { SetupRuntimeCard } from "../../workspace-panel/setup-runtime-card";
import { NewProjectDialog } from "../new-project-dialog";
import { ProjectGitAddressRow } from "../project-git-address-row";

// Every place that starts work in a project, on the real hooks: scripts/only-you-projects.test.mjs
// picks one by the path and answers its requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: (url) => {
    document.body.dataset.opened = url;
  },
};
const MAC = { id: "mac", kind: "local", name: "Mac", status: "online", defaultCwd: "/home/mac" } as ExecutionTarget;
const CAPTAIN = { id: "c", title: "Review", targetId: "mac", projectId: "p", harness: "claude-code", modelKey: "m", routeId: "r", botConfig: { crewTargetId: "linux", branchPrefix: "lee" } } as Thread;
const THREAD = { id: "t", targetId: "mac", projectId: "p", runOn: "target", cwd: "/w/notes", branch: "main" } as Thread;

function Opened({ open, children }: { open: () => void; children: React.ReactNode }): React.JSX.Element {
  return (
    <>
      <Button variant="outline" onClick={open}>Open it</Button>
      {children}
    </>
  );
}

const remember = (targetId: string | null = new URLSearchParams(window.location.search).get("device")): void => {
  useComposerStore.getState().setModel("m", "r");
  useComposerStore.getState().setSelectedProjectId("p");
  useComposerStore.getState().setSelectedTargetId(targetId);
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

function Settings(): React.JSX.Element | null {
  const project = useProjects().data?.find((p) => p.id === "p");
  return project ? <ProjectGitAddressRow project={project} /> : null;
}

function Page(): React.JSX.Element {
  switch (window.location.pathname.slice(1)) {
    case "home":
      return <Opened open={() => remember()}><HomePage /></Opened>;
    case "palette":
      return <Opened open={() => { useComposerStore.getState().setModel("m", "r"); openNewThreadPalette({ projectId: "p" }); }}><NewThreadPalette /></Opened>;
    case "resume":
      return <Opened open={() => { remember(); openNewThreadPalette(); }}><NewThreadPalette /></Opened>;
    case "workstream":
      return <Opened open={openNewWorkstreamDialog}><NewWorkstreamDialogHost /></Opened>;
    case "captain":
      return <Opened open={openNewCaptainDialog}><CaptainDialogHost /></Opened>;
    case "remembered-captain":
      return <Opened open={() => { remember(); openNewCaptainDialog(); }}><CaptainDialogHost /></Opened>;
    case "edit-captain":
      return <Opened open={() => openEditCaptainDialog("c")}><CaptainDialogHost /></Opened>;
    case "captain-card":
      return <SetupRuntimeCard botId="c" bot={CAPTAIN} loadingCaptains={false} />;
    case "settings":
      return <Settings />;
    case "footer":
      return <Footer />;
    default:
      return <Folder />;
  }
}

openPersonStorage("u", "u"); // the app does it before it shows any page: drafts are kept per person
const queryClient = createDefaultQueryClient();
/** A test calls it when it changed a project "in another tab": what the server's event does here. */
(window as unknown as { projectsUpdated: () => void }).projectsUpdated = () => applyWorkspaceEventToQueryClient(queryClient, { type: "projects.updated" } as never);
/** The same for a computer that goes offline or comes back. */
(window as unknown as { computerChanged: (status: string) => void }).computerChanged = (status) => applyWorkspaceEventToQueryClient(queryClient, { type: "node.status", nodeId: "n-mac", status } as never);

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <Page />
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
