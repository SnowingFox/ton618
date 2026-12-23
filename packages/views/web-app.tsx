import * as React from "react";
import { BrowserRouter } from "react-router-dom";
import { CoreProvider, createWebPlatformAdapter, type WebPlatformOptions } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { DevTool } from "./devtool";
import { WebNavigationProvider } from "./navigation/web";
import { Ton618Routes } from "./routes";
import { AuthGate } from "./settings/auth-gate";
import { AppearanceSync } from "./common/appearance-sync";
import {
  AppErrorBoundary,
  CommandPalette,
  RouteErrorBoundary,
  SectionErrorBoundary,
  SilentErrorBoundary,
  Ton618Shell,
} from "./shell/app-shell";

export interface Ton618WebAppProps extends WebPlatformOptions {
  /** Show the developer devtool (dev builds of the host). */
  devBuild?: boolean;
}

/**
 * The whole browser app as one component: platform, query client, router, auth gate, shell and
 * routes. Both web hosts mount it: the Vite SPA (apps/web) as its root, and the Next.js site
 * (apps/site) from a client-only catch-all route, so /new, /threads/:id, /fleet, /settings/*
 * and the rest are the same app on the same origin as the landing pages.
 */
export function Ton618WebApp({
  devBuild = false,
  apiBaseUrl,
  wsBaseUrl,
  answerAds,
}: Ton618WebAppProps): React.JSX.Element {
  const platform = React.useMemo(
    () => createWebPlatformAdapter({ apiBaseUrl, wsBaseUrl, answerAds: { live: answerAds?.live ?? false, sample: answerAds?.sample ?? false } }),
    [apiBaseUrl, wsBaseUrl, answerAds?.live, answerAds?.sample],
  );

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
          {/* Developer devtool: dev builds and dev-auth servers only; outside AuthGate */}
          <SilentErrorBoundary>
            <DevTool kind="web" viteDev={devBuild} apiBaseUrl={platform.apiBaseUrl} />
          </SilentErrorBoundary>
          <Toaster position="bottom-right" />
        </WebNavigationProvider>
      </BrowserRouter>
    </CoreProvider>
  );
}
