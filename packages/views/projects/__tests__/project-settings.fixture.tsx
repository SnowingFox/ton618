import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, useProject, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { ProjectSettingsTab } from "../project-settings-tab";

// The real settings form on the real query and mutation hooks. scripts/project-settings.test.mjs
// answers its requests.
const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

function Settings(): React.JSX.Element | null {
  const project = useProject("p").data;
  return project ? <ProjectSettingsTab project={project} onDeleted={() => undefined} /> : null;
}

createRoot(document.getElementById("root")!).render(
  <MemoryRouter>
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <Settings />
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
