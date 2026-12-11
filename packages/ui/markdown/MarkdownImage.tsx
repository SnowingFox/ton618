"use client"

import * as React from "react"
import { ImageOff } from "lucide-react"

import { Dialog, DialogContent, DialogTitle } from "../components/ui/dialog"
import { cn } from "../lib/utils"
import { isLocalImageSrc, localImagePath, type MarkdownImageResolver } from "./image-utils"

interface MarkdownImageContextValue {
  resolve: MarkdownImageResolver | null
  retryKey: number
}

const MarkdownImageResolverContext = React.createContext<MarkdownImageContextValue>({
  resolve: null,
  retryKey: 0,
})

/**
 * Lets Markdown below it render local image paths (`![alt](/tmp/shot.png)`) by mapping
 * them to a loadable URL, e.g. the thread image endpoint that reads the agent's machine.
 */
export function MarkdownImageResolverProvider({
  resolve,
  retryKey = 0,
  children,
}: {
  resolve: MarkdownImageResolver | null
  /** Change it to reload images that failed, e.g. after the server reconnects. */
  retryKey?: number
  children: React.ReactNode
}): React.JSX.Element {
  const value = React.useMemo(() => ({ resolve, retryKey }), [resolve, retryKey])
  return (
    <MarkdownImageResolverContext.Provider value={value}>
      {children}
    </MarkdownImageResolverContext.Provider>
  )
}

/**
 * Image inside chat Markdown. Local paths resolve through the nearest
 * `MarkdownImageResolverProvider`; click opens the full-size image in a lightbox.
 * Renders only phrasing elements because Markdown puts images inside `<p>`.
 */
export function MarkdownImage({
  src,
  alt,
  title,
}: {
  src?: string
  alt?: string
  title?: string
}): React.JSX.Element | null {
  const { resolve, retryKey } = React.useContext(MarkdownImageResolverContext)
  const [failed, setFailed] = React.useState(false)
  const [open, setOpen] = React.useState(false)
  // SVGs with only a viewBox have no intrinsic width and render 0px wide in the button
  const [sizeless, setSizeless] = React.useState(false)
  // Bumped to reload a failed image (server restarted, file written after the message)
  const [attempt, setAttempt] = React.useState(0)

  const rawSrc = typeof src === "string" ? src.trim() : ""
  const local = isLocalImageSrc(rawSrc)
  const url = React.useMemo(() => {
    if (!rawSrc) return null
    if (!local) return rawSrc
    const resolved = resolve?.(rawSrc) ?? null
    if (!resolved || attempt === 0) return resolved
    return `${resolved}${resolved.includes("?") ? "&" : "?"}retry=${attempt}`
  }, [rawSrc, local, resolve, attempt])

  React.useEffect(() => {
    setFailed(false)
    setSizeless(false)
  }, [url])

  const failedRef = React.useRef(failed)
  failedRef.current = failed
  React.useEffect(() => {
    if (retryKey > 0 && failedRef.current) setAttempt((n) => n + 1)
  }, [retryKey])

  if (!rawSrc) return null
  const label = alt?.trim() || (local ? localImagePath(rawSrc) : rawSrc)

  if (!url || failed) {
    const where = local ? localImagePath(rawSrc) : rawSrc
    return (
      <button
        type="button"
        data-slot="markdown-image-missing"
        disabled={!url}
        onClick={() => setAttempt((n) => n + 1)}
        title={url ? `Could not load ${where} — click to retry` : where}
        className="my-1 inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-secondary/40 px-2 py-1 align-middle text-caption text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:hover:text-muted-foreground-2"
      >
        <ImageOff className="size-3.5 shrink-0" />
        <span className="truncate">{label}</span>
      </button>
    )
  }

  return (
    <>
      <button
        type="button"
        data-slot="markdown-image"
        onClick={() => setOpen(true)}
        aria-label={`Open image ${label}`}
        className="my-2 block max-w-full cursor-zoom-in overflow-hidden rounded-md border-[0.5px] border-border-1 bg-secondary/30 outline-none transition-opacity hover:opacity-95 focus-visible:ring-1 focus-visible:ring-ring/40"
      >
        <img
          src={url}
          alt={alt ?? ""}
          title={title}
          loading="lazy"
          decoding="async"
          onError={() => setFailed(true)}
          onLoad={(e) => setSizeless(e.currentTarget.clientWidth === 0)}
          className={cn(
            "block h-auto max-h-[520px] max-w-full object-contain",
            sizeless ? "w-[min(100%,320px)]" : "w-auto",
          )}
        />
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          showCloseButton
          className="max-h-[92dvh] w-max max-w-[min(94vw,1600px)] overflow-auto p-0 sm:max-w-[min(94vw,1600px)]"
        >
          <DialogTitle className="sr-only">{label}</DialogTitle>
          {open && (
            <img
              src={url}
              alt={alt ?? ""}
              className={cn(
                "block max-h-[92dvh] max-w-full object-contain",
                sizeless && "w-[min(80vw,720px)]",
              )}
            />
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
