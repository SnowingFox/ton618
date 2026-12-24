import { createRoot } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { SettingsLayout } from "../settings-layout";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

createRoot(document.getElementById("root")!).render(
  <MemoryRouter initialEntries={[window.location.pathname]}>
    <CoreProvider platform={platform} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <TooltipProvider>
          <div className="flex h-dvh min-h-0 flex-col bg-panel">
            <Routes>
              <Route path="/settings/*" element={<SettingsLayout />} />
            </Routes>
          </div>
        </TooltipProvider>
      </WebNavigationProvider>
    </CoreProvider>
  </MemoryRouter>,
);
