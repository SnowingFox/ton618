import type * as React from "react";
import { Ton618WebApp } from "@ton618/views";

/**
 * The Vite SPA host. The app itself (providers, router, shell, routes) is the shared
 * `Ton618WebApp` from @ton618/views, which the Next.js site also mounts.
 */
export function App(): React.JSX.Element {
  return (
    <Ton618WebApp
      devBuild={import.meta.env.DEV}
      apiBaseUrl={import.meta.env.VITE_API_BASE_URL as string | undefined}
      wsBaseUrl={import.meta.env.VITE_WS_BASE_URL as string | undefined}
      adEndpoint={import.meta.env.VITE_AD_ENDPOINT as string | undefined}
    />
  );
}
