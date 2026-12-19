"use client"

import dynamic from "next/dynamic"
import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"

// The app touches window, IndexedDB and WebSockets from the first render, so it never runs on
// the server. Same component the Vite host mounts.
const GalaxiaWebApp = dynamic(
  () => import("@galaxia/views").then((m) => m.GalaxiaWebApp),
  { ssr: false, loading: () => <AppSplash /> }
)

/** Same footprint as the app's own session-check splash, so nothing jumps when it mounts. */
function AppSplash() {
  return (
    <div className="flex min-h-dvh w-full items-center justify-center bg-bg text-foreground">
      <GalaxiaMark size={32} />
    </div>
  )
}

export function AppMount() {
  return (
    <GalaxiaWebApp
      devBuild={process.env.NODE_ENV === "development"}
      apiBaseUrl={process.env.NEXT_PUBLIC_API_BASE_URL || undefined}
      wsBaseUrl={process.env.NEXT_PUBLIC_WS_BASE_URL || undefined}
    />
  )
}
