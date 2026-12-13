"use client"

import { useEffect, useState } from "react"
import { ArrowRight } from "lucide-react"
import { cn } from "cn"

import { Button } from "@/components/ui/button"
import { useSession } from "@/components/site/session"
import { APP_URL, LATEST_RELEASE_URL, SIGNIN_URL, macDownloadUrl, type MacArch } from "@/lib/site"

/**
 * Where "Continue in web" goes: the app (/new) with a session, the app's own sign-in page
 * otherwise. While the check runs it points at sign-in, which forwards to /new anyway.
 */
export function useWebHref(): string {
  return useSession() === "signed-in" ? APP_URL : SIGNIN_URL
}

type UADataWithArch = {
  getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string }>
}

/**
 * Where "Download the desktop app" goes. A Mac gets the dmg for its architecture: Chromium
 * reports it through User-Agent Client Hints; Safari and Firefox can't tell Apple silicon from
 * Intel, so they get Apple silicon (every Mac sold since 2020). Anything else gets the release
 * page. The server render and first paint use the Apple silicon link, so the button never moves.
 */
export function useDesktopDownloadHref(): string {
  const [href, setHref] = useState(() => macDownloadUrl("arm64"))
  useEffect(() => {
    const ua = navigator.userAgent
    const isMac = /Macintosh|Mac OS X/.test(ua) && navigator.maxTouchPoints <= 1
    if (!isMac) {
      setHref(LATEST_RELEASE_URL)
      return
    }
    const uaData = (navigator as Navigator & { userAgentData?: UADataWithArch }).userAgentData
    if (!uaData?.getHighEntropyValues) return
    let live = true
    uaData
      .getHighEntropyValues(["architecture"])
      .then(({ architecture }) => {
        const arch: MacArch = architecture === "x86" ? "x64" : "arm64"
        if (live) setHref(macDownloadUrl(arch))
      })
      .catch(() => {})
    return () => {
      live = false
    }
  }, [])
  return href
}

/**
 * The hero's two actions: "Download the desktop app" and "Continue in web". The label never
 * changes with the session, only the link, so nothing moves when the check returns.
 */
export function HeroActions({ className }: { className?: string }) {
  const href = useWebHref()
  const downloadHref = useDesktopDownloadHref()
  return (
    <div className={cn("flex flex-wrap items-center gap-2.5", className)}>
      <Button size="pill" nativeButton={false} render={<a href={downloadHref} />}>
        <DownloadGlyph />
        Download the desktop app
      </Button>
      <Button
        size="pill"
        variant="outline"
        nativeButton={false}
        render={<a href={href} />}
        className="border-border-2 bg-background/60 backdrop-blur dark:bg-background/40"
      >
        Continue in web
        <ArrowRight aria-hidden className="size-4" />
      </Button>
    </div>
  )
}

/** A pixel down-arrow in the mark's 1-bit style. */
function DownloadGlyph() {
  return (
    <svg aria-hidden viewBox="0 0 8 8" className="size-3.5" fill="currentColor" shapeRendering="crispEdges">
      <rect x="3" y="0" width="2" height="4" />
      <rect x="1" y="3" width="6" height="1" />
      <rect x="2" y="4" width="4" height="1" />
      <rect x="3" y="5" width="2" height="1" />
      <rect x="0" y="7" width="8" height="1" />
    </svg>
  )
}

/**
 * The header's primary action. Signed in: "Open app" into the product (/new). Signed out:
 * "Sign in" plus "Continue in web" (both to /signin). The button keeps one width either way,
 * and the slot is held invisible while the session check runs, so the header never shifts.
 */
export function HeaderCta({ className }: { className?: string }) {
  const session = useSession()
  const signedIn = session === "signed-in"
  const pending = session === "unknown"
  const downloadHref = useDesktopDownloadHref()

  return (
    <span
      className={cn("flex items-center gap-1", pending && "opacity-0", className)}
      aria-hidden={pending || undefined}
    >
      <a
        href={signedIn ? downloadHref : SIGNIN_URL}
        className="hidden h-9 items-center rounded-full px-3 text-[14px] text-muted-foreground transition-colors hover:text-foreground lg:inline-flex"
      >
        {signedIn ? "Download" : "Sign in"}
      </a>
      <Button
        size="pill"
        nativeButton={false}
        render={<a href={signedIn ? APP_URL : SIGNIN_URL} />}
        className="h-9 min-w-[8.75rem] px-4 text-[14px]"
      >
        {signedIn ? "Open app" : "Continue in web"}
      </Button>
    </span>
  )
}

/** Full-width variant for the mobile sheet. */
export function MobileCta() {
  const session = useSession()
  const signedIn = session === "signed-in"
  const downloadHref = useDesktopDownloadHref()
  return (
    <div className="mt-6 flex flex-col gap-2">
      <Button
        size="pill-lg"
        nativeButton={false}
        render={<a href={signedIn ? APP_URL : SIGNIN_URL} />}
        className="w-full"
      >
        {signedIn ? "Open app" : "Continue in web"}
        <ArrowRight aria-hidden className="size-[18px]" />
      </Button>
      <Button
        size="pill-lg"
        variant="outline"
        nativeButton={false}
        render={<a href={downloadHref} />}
        className="w-full border-border-2 bg-transparent dark:bg-transparent"
      >
        Download the desktop app
      </Button>
    </div>
  )
}
