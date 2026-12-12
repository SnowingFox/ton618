"use client"

import * as React from "react"
import { ImageOff } from "lucide-react"

import { Dialog, DialogContent, DialogTitle } from "../components/ui/dialog"
import { Skeleton } from "../components/ui/skeleton"
import { cn } from "../lib/utils"
import { isLocalImageSrc, localImagePath, type MarkdownImageResolver } from "./image-utils"

interface CachedImageSize {
  width: number
  height: number
  sizeless: boolean
}

const MAX_IMAGE_CACHE = 300
const loadedImageCache = new Map<string, CachedImageSize>()

function rememberLoadedImage(url: string, info: CachedImageSize): void {
  if (loadedImageCache.has(url)) loadedImageCache.delete(url)
  loadedImageCache.set(url, info)
  if (loadedImageCache.size > MAX_IMAGE_CACHE) {
    const oldest = loadedImageCache.keys().next().value
    if (oldest !== undefined) loadedImageCache.delete(oldest)
  }
}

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

  const cached = url ? loadedImageCache.get(url) : undefined
  const [loaded, setLoaded] = React.useState(() => Boolean(cached))
  // SVGs with only a viewBox have no intrinsic width and render 0px wide in the button
  const [sizeless, setSizeless] = React.useState(() => Boolean(cached?.sizeless))
  const [cachedSize, setCachedSize] = React.useState<CachedImageSize | undefined>(cached)
  const imgRef = React.useRef<HTMLImageElement>(null)

  React.useLayoutEffect(() => {
    const nextCached = url ? loadedImageCache.get(url) : undefined
    setFailed(false)
    setCachedSize(nextCached)
    if (nextCached) {
      setLoaded(true)
      setSizeless(nextCached.sizeless)
      return
    }
    // Images already decoded in browser memory fire synchronously on remount.
    const el = imgRef.current
    if (el && el.complete && el.naturalWidth > 0) {
      const info: CachedImageSize = {
        width: el.naturalWidth,
        height: el.naturalHeight,
        sizeless: el.clientWidth === 0,
      }
      if (url) rememberLoadedImage(url, info)
      setCachedSize(info)
      setLoaded(true)
      setSizeless(info.sizeless)
      return
    }
    setLoaded(false)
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

  const aspectStyle: React.CSSProperties | undefined =
    cachedSize && cachedSize.width > 0 && cachedSize.height > 0
      ? { aspectRatio: `${cachedSize.width} / ${cachedSize.height}` }
      : undefined

  return (
    <>
      <button
        type="button"
        data-slot="markdown-image"
        data-loaded={loaded ? "true" : "false"}
        onClick={() => setOpen(true)}
        aria-label={`Open image ${label}`}
        style={aspectStyle}
        className={cn(
          "relative my-2 block max-w-full cursor-zoom-in overflow-hidden rounded-md border-[0.5px] border-border-1 bg-secondary/30 outline-none transition-opacity hover:opacity-95 focus-visible:ring-1 focus-visible:ring-ring/40",
          // Reserve a calm footprint before first decode so the transcript never jumps from 0px.
          !loaded && !aspectStyle && "h-[220px] w-[min(100%,420px)]",
        )}
      >
        {!loaded && (
          <Skeleton
            data-slot="markdown-image-skeleton"
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 size-full rounded-none"
          />
        )}
        <img
          ref={imgRef}
          src={url}
          alt={alt ?? ""}
          title={title}
          width={cachedSize?.width || undefined}
          height={cachedSize?.height || undefined}
          loading="lazy"
          decoding="async"
          onError={() => {
            loadedImageCache.delete(url)
            setCachedSize(undefined)
            setLoaded(false)
            setFailed(true)
          }}
          onLoad={(e) => {
            const el = e.currentTarget
            const info: CachedImageSize = {
              width: el.naturalWidth,
              height: el.naturalHeight,
              sizeless: el.clientWidth === 0,
            }
            rememberLoadedImage(url, info)
            setCachedSize(info)
            setSizeless(info.sizeless)
            setLoaded(true)
          }}
          className={cn(
            "block h-auto max-h-[520px] max-w-full object-contain transition-opacity duration-150 motion-reduce:transition-none",
            sizeless ? "w-[min(100%,320px)]" : "w-auto",
            loaded ? "opacity-100" : "opacity-0",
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
