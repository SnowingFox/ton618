"use client"

import dynamic from "next/dynamic"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

// The app touches window, IndexedDB and WebSockets from the first render, so it never runs on
// the server. Same component the Vite host mounts.
const Ton618WebApp = dynamic(
  () => import("@ton618/views").then((m) => m.Ton618WebApp),
  { ssr: false, loading: () => <AppSplash /> }
)

/** Same footprint as the app's own session-check splash, so nothing jumps when it mounts. */
function AppSplash() {
  return (
    <div className="flex min-h-dvh w-full items-center justify-center bg-bg text-foreground">
      <Ton618Mark size={32} />
    </div>
  )
}

export function AppMount() {
  return (
    <Ton618WebApp
      devBuild={process.env.NODE_ENV === "development"}
      apiBaseUrl={process.env.NEXT_PUBLIC_API_BASE_URL || undefined}
      wsBaseUrl={process.env.NEXT_PUBLIC_WS_BASE_URL || undefined}
      answerAds={{ live: process.env.NEXT_PUBLIC_ADS_LIVE === "1", sample: process.env.NEXT_PUBLIC_ADS_SAMPLE === "1" }}
    />
  )
}
