"use client"

import { useEffect, useState } from "react"
import { ArrowRight } from "lucide-react"
import { cn } from "cn"

import { Button } from "@/components/ui/button"
import { useSession } from "@/components/site/session"
import { pinSiteDownloadUrl } from "@/lib/download-url"
import { APP_URL, DESKTOP_DOWNLOAD_API, LATEST_RELEASE_URL, SIGNIN_URL, type MacArch } from "@/lib/site"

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

type DownloadInfo = {
  assets?: { os?: string; arch?: string; kind?: string; url?: string }[]
  pageUrl?: string
}

/**
 * Where "Download the desktop app" goes: the server on this origin says which build
 * (GET /api/desktop/download, TON-190). A Mac gets the dmg for its architecture: Chromium reports
 * it through User-Agent Client Hints; Safari and Firefox can't tell Apple silicon from Intel, so
 * they get Apple silicon (every Mac sold since 2020). Anything else gets the download page. The
 * server render and first paint use the release page, so the button never moves.
 */
export function useDesktopDownloadHref(): string {
  const [href, setHref] = useState(LATEST_RELEASE_URL)
  useEffect(() => {
    let live = true
    const ua = navigator.userAgent
    const isMac = /Macintosh|Mac OS X/.test(ua) && navigator.maxTouchPoints <= 1
    const uaData = (navigator as Navigator & { userAgentData?: UADataWithArch }).userAgentData
    const arch: Promise<MacArch> = uaData?.getHighEntropyValues
      ? uaData
          .getHighEntropyValues(["architecture"])
          .then(({ architecture }) => (architecture === "x86" ? "x64" : "arm64") as MacArch)
          .catch(() => "arm64" as MacArch)
      : Promise.resolve("arm64")
    fetch(DESKTOP_DOWNLOAD_API, { headers: { Accept: "application/json" } })
      .then((res) => (res.ok ? (res.json() as Promise<DownloadInfo>) : null))
      .then(async (info) => {
        if (!live || !info) return
        const pageOrigin = window.location.origin
        const safePage = pinSiteDownloadUrl(info.pageUrl, pageOrigin)
        if (!isMac) {
          if (safePage) setHref(safePage)
          return
        }
        const want = await arch
        const dmg = (a: string) =>
          pinSiteDownloadUrl(
            info.assets?.find((x) => x.os === "macos" && x.kind === "dmg" && x.arch === a)?.url,
            pageOrigin
          )
        const url = dmg(want) ?? dmg(want === "arm64" ? "x64" : "arm64") ?? safePage
        if (live && url) setHref(url)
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
        className="hidden h-7 items-center rounded-[4px] px-2.5 text-[13px] font-medium text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground lg:inline-flex"
      >
        {signedIn ? "Download" : "Sign in"}
      </a>
      {/* TON-171: the header's main action is a hairline outline button, not a black pill. */}
      <a
        href={signedIn ? APP_URL : SIGNIN_URL}
        className="inline-flex h-7 min-w-[7.5rem] items-center justify-center gap-1.5 rounded-[4px] border-[0.5px] border-border-2 px-2.5 text-[13px] font-medium text-foreground transition-colors duration-100 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/40 active:brightness-97"
      >
        {signedIn ? "Open app" : "Continue in web"}
      </a>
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
