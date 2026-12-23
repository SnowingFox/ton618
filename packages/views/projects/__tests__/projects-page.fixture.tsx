import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, applyWorkspaceEventToQueryClient, createDefaultQueryClient, type PlatformAdapter } from "@ton618/core";
import { Toaster, TooltipProvider } from "@ton618/ui";
import { MachinesPage } from "../../machines/machines-page";
import { WebNavigationProvider } from "../../navigation/web";
import { ProjectDetailPage } from "../project-detail-page";
import { ProjectsPage } from "../projects-page";

// The Projects page on its real hooks, and Devices to compare it with: scripts/projects-page.test.mjs
// answers the requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

const queryClient = createDefaultQueryClient();
// The event that the server sends when a project changes.
Object.assign(window, { refetchProjects: () => applyWorkspaceEventToQueryClient(queryClient, { type: "projects.updated" } as never) });

createRoot(document.getElementById("root")!).render(
  <MemoryRouter initialEntries={[window.location.pathname]}>
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="flex h-dvh min-h-0 flex-col bg-panel">
            <Routes>
              <Route path="/devices" element={<MachinesPage />} />
              <Route path="/projects" element={<ProjectsPage />} />
              <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
              <Route path="*" element={null} />
            </Routes>
          </div>
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
