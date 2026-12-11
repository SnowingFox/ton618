import * as React from "react";
import { BrowserRouter } from "react-router-dom";
import { CoreProvider } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import {
  AppErrorBoundary,
  AppearanceSync,
  CommandPalette,
  DevTool,
  RouteErrorBoundary,
  SectionErrorBoundary,
  SilentErrorBoundary,
  Ton618Routes,
  AuthGate,
  Ton618Shell,
} from "@ton618/views";
import { WebNavigationProvider } from "./platform/web-navigation";
import { createWebPlatformAdapter } from "./platform/web-platform";

export function App(): React.JSX.Element {
  const platform = React.useMemo(() => createWebPlatformAdapter(), []);

  return (
    <CoreProvider platform={platform}>
      <BrowserRouter>
        <WebNavigationProvider>
          {/* Render-less; an error here must never blank the app */}
          <SilentErrorBoundary>
            <AppearanceSync />
          </SilentErrorBoundary>
          <AppErrorBoundary>
            {/* W14: /signin and the signed-out redirect (remote servers only) */}
            <AuthGate>
              <Ton618Shell>
                {/* Resets on route change; a crashing page never white-screens the app */}
                <RouteErrorBoundary>
                  <Ton618Routes />
                </RouteErrorBoundary>
              </Ton618Shell>
              <SectionErrorBoundary>
                <CommandPalette />
              </SectionErrorBoundary>
            </AuthGate>
          </AppErrorBoundary>
          {/* Developer devtool: Vite dev builds and dev-auth servers only; outside AuthGate */}
          <SilentErrorBoundary>
            <DevTool kind="web" viteDev={import.meta.env.DEV} apiBaseUrl={platform.apiBaseUrl} />
          </SilentErrorBoundary>
          <Toaster position="bottom-right" />
        </WebNavigationProvider>
      </BrowserRouter>
    </CoreProvider>
  );
}
