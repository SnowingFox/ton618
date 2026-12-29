import { createRoot } from "react-dom/client";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { Ton618Shell } from "../../shell/app-shell";
import { SettingsLayout } from "../settings-layout";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

createRoot(document.getElementById("root")!).render(
  <BrowserRouter>
    <CoreProvider platform={platform} autoConnectWorkspaceEvents={false}>
      <WebNavigationProvider>
        <Ton618Shell>
          <Routes>
            <Route path="/settings/*" element={<SettingsLayout />} />
            <Route path="*" element={<p>The page from before</p>} />
          </Routes>
        </Ton618Shell>
        <Toaster />
      </WebNavigationProvider>
    </CoreProvider>
  </BrowserRouter>,
);
