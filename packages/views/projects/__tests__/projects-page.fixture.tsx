import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, applyWorkspaceEventToQueryClient, createDefaultQueryClient, type PlatformAdapter } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { MachinesPage } from "../../machines/machines-page";
import { WebNavigationProvider } from "../../navigation/web";
import { ProjectDetailPage } from "../project-detail-page";
import { projectSources, type SourceStepProps } from "../project-sources";
import { ProjectsPage } from "../projects-page";
import { SettingsLayout } from "../../settings/settings-layout";

// The Projects page on its real hooks, and Devices to compare it with: scripts/projects-page.test.mjs
// answers the requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

// A source that creates the project itself, as another package can add it. It asks with a question of its own.
function ForgeStep({ scope, chosenScope, machines, defaultMachine, pending, setPending, created, askBeforeLeaving, back }: SourceStepProps) {
  const [answer, setAnswer] = React.useState<((yes: boolean) => void) | null>(null);
  React.useEffect(() => askBeforeLeaving(() => new Promise<boolean>((resolve) => setAnswer(() => resolve))), [askBeforeLeaving]);
  const reply = (yes: boolean) => {
    answer?.(yes);
    setAnswer(null);
  };
  return (
    <div className="flex flex-col gap-2 p-4">
      <p>{`Forge on ${defaultMachine?.name} of ${machines.map((m) => m.name).join(", ")} as ${chosenScope}${pending ? ", working" : ""}`}</p>
      {answer && (
        <p>
          Leave the forge? <button onClick={() => reply(true)}>Leave</button> <button onClick={() => reply(false)}>Stay</button>
        </p>
      )}
      <button onClick={() => setPending(true)}>Start</button>
      <button onClick={() => created({ id: "docs", name: "Handbook", targetId: "", cwd: "", createdAt: "", updatedAt: "" } as never)}>Done</button>
      <button onClick={back}>Back</button>
      {scope}
    </div>
  );
}
if (new URLSearchParams(window.location.search).get("new") === "forge") {
  projectSources.add({ id: "forge", label: "Forge", icon: null, Step: ForgeStep });
}

const queryClient = createDefaultQueryClient();
// The event that the server sends when a project changes.
Object.assign(window, { refetchProjects: () => applyWorkspaceEventToQueryClient(queryClient, { type: "projects.updated" } as never) });

createRoot(document.getElementById("root")!).render(
  <MemoryRouter initialEntries={[window.location.pathname + window.location.search]}>
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="flex h-dvh min-h-0 flex-col bg-panel">
            <Routes>
              <Route path="/devices" element={<MachinesPage />} />
              <Route path="/projects" element={<ProjectsPage />} />
              <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
              <Route path="/settings/*" element={<SettingsLayout />} />
              <Route path="*" element={null} />
            </Routes>
          </div>
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
