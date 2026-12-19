import type * as React from "react";
import { GalaxiaWebApp } from "@galaxia/views";

/**
 * The Vite SPA host. The app itself (providers, router, shell, routes) is the shared
 * `GalaxiaWebApp` from @galaxia/views, which the Next.js site also mounts.
 */
export function App(): React.JSX.Element {
  return (
    <GalaxiaWebApp
      devBuild={import.meta.env.DEV}
      apiBaseUrl={import.meta.env.VITE_API_BASE_URL as string | undefined}
      wsBaseUrl={import.meta.env.VITE_WS_BASE_URL as string | undefined}
    />
  );
}
