"use client"

import * as React from "react"
import { Check, Copy, Maximize2 } from "lucide-react"

import { cn } from "../lib/utils"
import { copyText } from "../lib/clipboard"
import { CodeBlock } from "./CodeBlock"
import { DiagramPicture } from "./diagram-picture"
import { getDiagramLabel } from "./diagram-utils"
import { ZoomPanLightbox } from "./ZoomPanLightbox"

type MermaidApi = (typeof import("mermaid"))["default"]
type DiagramTheme = "light" | "dark"
type DiagramView = "diagram" | "code"

export interface DiagramBlockProps {
  /** Mermaid source. */
  code: string
  /** Fence language, shown in the code view. Defaults to `mermaid`. */
  language?: string
  /**
   * `false` while the source is still streaming (the fence is not closed yet):
   * the block shows the source as code and does not try to render.
   */
  complete?: boolean
  className?: string
}

/* ── Mermaid loading & rendering ─────────────────────────────────────────── */

let mermaidPromise: Promise<MermaidApi> | null = null

/** Mermaid is ~1 MB; it is only fetched the first time a diagram renders. */
function loadMermaid(): Promise<MermaidApi> {
  if (!mermaidPromise) {
    mermaidPromise = import("mermaid").then(
      (mod) => mod.default,
      (error: unknown) => {
        mermaidPromise = null
        throw error
      }
    )
  }
  return mermaidPromise
}

let renderSeq = 0
const nextRenderId = () => `ton618-mermaid-${++renderSeq}z`

interface RenderedDiagram {
  svg: string
  /** Element id baked into the SVG (ids, `url(#…)` refs and scoped CSS). */
  id: string
}

const CACHE_MAX = 64
/** Finished renders by theme + source; also covers remounts while streaming. */
const svgCache = new Map<string, RenderedDiagram>()
/** Parse errors by theme + source, so a broken diagram is not re-parsed on remount. */
const errorCache = new Map<string, string>()

const diagramCacheKey = (theme: DiagramTheme, code: string) => `${theme}\u0000${code}`

function remember<V>(cache: Map<string, V>, key: string, value: V): void {
  if (cache.size >= CACHE_MAX) {
    const oldest = cache.keys().next().value
    if (oldest !== undefined) cache.delete(oldest)
  }
  cache.set(key, value)
}

/** Settings that the source of a diagram can't change: Mermaid's own list, which this one replaces, and the style sheet. */
const LOCKED_SETTINGS = ["secure", "securityLevel", "startOnLoad", "maxTextSize", "suppressErrorRendering", "maxEdges", "themeCSS"]

// `mermaid.initialize` is global, so renders with different themes must not
// interleave. Chain them.
let renderQueue: Promise<unknown> = Promise.resolve()

function renderDiagram(
  code: string,
  theme: DiagramTheme,
  fontFamily: string
): Promise<RenderedDiagram> {
  const cacheKey = diagramCacheKey(theme, code)

  const run = async (): Promise<RenderedDiagram> => {
    const cached = svgCache.get(cacheKey)
    if (cached) return cached
    const cachedError = errorCache.get(cacheKey)
    if (cachedError !== undefined) throw new Error(cachedError)

    const mermaid = await loadMermaid()
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: "strict",
      theme: theme === "dark" ? "dark" : "neutral",
      fontFamily,
      suppressErrorRendering: true,
      secure: LOCKED_SETTINGS,
    })
    const id = nextRenderId()
    // Mermaid measures the picture in the page before its styles are cleaned: out of sight, in a frame of its own.
    const host = document.createElement("div")
    host.style.cssText = "position:fixed;top:0;left:-300vw;width:100vw;height:100vh;overflow:hidden;contain:strict;pointer-events:none"
    document.body.appendChild(host)
    try {
      const { svg } = await mermaid.render(id, code, host)
      const result = { svg, id }
      remember(svgCache, cacheKey, result)
      return result
    } catch (error) {
      remember(errorCache, cacheKey, errorMessage(error))
      throw error
    } finally {
      host.remove()
    }
  }

  if (svgCache.has(cacheKey) || errorCache.has(cacheKey)) return run()
  const job = renderQueue.then(run, run)
  renderQueue = job.catch(() => undefined)
  return job
}

/**
 * Give every mounted copy its own element ids: two diagrams with the same id
 * would resolve each other's arrow markers and scoped styles.
 */
function withFreshIds(diagram: RenderedDiagram): RenderedDiagram {
  const id = nextRenderId()
  return { svg: diagram.svg.split(diagram.id).join(id), id }
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === "string") return error
  return "Unknown error"
}

/* ── Theme tracking ──────────────────────────────────────────────────────── */

function readDocumentTheme(): DiagramTheme {
  if (typeof document === "undefined") return "light"
  const root = document.documentElement
  if (root.classList.contains("dark")) return "dark"
  return (root.getAttribute("data-theme") ?? "").includes("dark") ? "dark" : "light"
}

function subscribeDocumentTheme(onChange: () => void): () => void {
  if (typeof MutationObserver === "undefined") return () => {}
  const observer = new MutationObserver(onChange)
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["class", "data-theme"],
  })
  return () => observer.disconnect()
}

function useDocumentTheme(): DiagramTheme {
  return React.useSyncExternalStore(
    subscribeDocumentTheme,
    readDocumentTheme,
    () => "light"
  )
}

/* ── Component ───────────────────────────────────────────────────────────── */

type RenderState =
  | { status: "loading"; shown?: undefined; diagram?: undefined }
  | { status: "ready"; shown: RenderedDiagram; diagram: RenderedDiagram }
  | { status: "error"; message: string; shown?: undefined; diagram?: undefined }

const toolbarButtonClass =
  "inline-flex h-5 cursor-pointer items-center justify-center rounded-[5px] px-1.5 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40"

/**
 * Renders a ```mermaid fence as a diagram. Mermaid is lazy-loaded on first
 * use, re-renders when the app theme flips, and falls back to the source as a
 * normal code block when the diagram cannot be parsed.
 */
export function DiagramBlock({
  code,
  language = "mermaid",
  complete = true,
  className,
}: DiagramBlockProps): React.JSX.Element {
  const theme = useDocumentTheme()
  const hostRef = React.useRef<HTMLDivElement>(null)
  const [view, setView] = React.useState<DiagramView>("diagram")
  const [copied, setCopied] = React.useState(false)
  const [zoomOpen, setZoomOpen] = React.useState(false)
  // Cache key of the result currently on screen (diagram or error), if any.
  const shownKeyRef = React.useRef<string | null>(null)
  const [state, setState] = React.useState<RenderState>(() => {
    // Remounts (streaming re-keys blocks, then swaps to the final render) reuse
    // the cached result synchronously instead of flashing the skeleton.
    if (!complete) return { status: "loading" }
    const key = diagramCacheKey(readDocumentTheme(), code)
    const hit = svgCache.get(key)
    if (hit) {
      shownKeyRef.current = key
      return { status: "ready", shown: withFreshIds(hit), diagram: hit }
    }
    const failed = errorCache.get(key)
    if (failed !== undefined) {
      shownKeyRef.current = key
      return { status: "error", message: failed }
    }
    return { status: "loading" }
  })

  const shouldRender = complete && view === "diagram" && code.trim().length > 0

  React.useEffect(() => {
    if (!shouldRender) return
    const key = diagramCacheKey(theme, code)
    if (shownKeyRef.current === key) return

    let cancelled = false
    const host = hostRef.current
    const fontFamily = host ? getComputedStyle(host).fontFamily : "inherit"
    const settle = (next: RenderState) => {
      if (cancelled) return
      shownKeyRef.current = key
      setState(next)
    }
    const run = () => {
      renderDiagram(code, theme, fontFamily).then(
        (diagram) => settle({ status: "ready", shown: withFreshIds(diagram), diagram }),
        (error: unknown) => settle({ status: "error", message: errorMessage(error) })
      )
    }

    // The first result renders right away. Later ones (theme flip, source
    // edited in place) keep the current result up and are debounced, so typing
    // does not queue one render per keystroke.
    if (shownKeyRef.current === null) {
      run()
      return () => {
        cancelled = true
      }
    }
    const timer = window.setTimeout(run, 200)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [code, theme, shouldRender])

  const handleCopy = React.useCallback(async () => {
    if (await copyText(code)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [code])

  // Fresh IDs for the open lightbox so inline + zoomed Mermaid SVGs never collide.
  const zoomed = React.useMemo(() => {
    if (!zoomOpen || state.status !== "ready") return null
    return withFreshIds(state.diagram)
  }, [zoomOpen, state])

  // Still streaming (or empty): show the source exactly like any other fence.
  if (!complete || !code.trim()) {
    return <CodeBlock code={code} language={language} mode="full" className={className} />
  }

  if (state.status === "error" && view === "diagram") {
    return (
      <div data-slot="diagram-block" data-state="error" className={cn("my-3 last:mb-0", className)}>
        <CodeBlock code={code} language={language} mode="full" className="my-0" />
        <p
          className="mt-1.5 px-0.5 text-[11px] text-muted-foreground-3"
          title={state.message}
        >
          Diagram failed to render
        </p>
      </div>
    )
  }

  const label = getDiagramLabel(code)

  return (
    <div
      ref={hostRef}
      data-slot="diagram-block"
      data-state={view === "code" ? "code" : state.status}
      className={cn(
        "group relative my-3 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel text-foreground last:mb-0",
        className
      )}
    >
      <div className="flex h-8 items-center justify-between gap-2 border-b-[0.5px] border-border-1 pr-1.5 pl-3">
        <span className="truncate font-mono text-caption text-muted-foreground-2">
          {label}
        </span>
        <div
          className={cn(
            "flex shrink-0 items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100",
            (view === "code" || copied || zoomOpen) && "opacity-100"
          )}
        >
          <div
            role="group"
            aria-label="Diagram view"
            className="flex items-center rounded-md bg-secondary/70 p-px"
          >
            {(["diagram", "code"] as const).map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={view === option}
                onClick={() => setView(option)}
                className={cn(
                  toolbarButtonClass,
                  view === option
                    ? "bg-card text-foreground shadow-xs"
                    : "text-muted-foreground-2 hover:text-foreground"
                )}
              >
                {option === "diagram" ? "Diagram" : "Code"}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={handleCopy}
            aria-label="Copy source"
            title="Copy source"
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
          {state.status === "ready" && (
            <button
              type="button"
              onClick={() => setZoomOpen(true)}
              aria-label="Expand diagram"
              title="Expand"
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <Maximize2 className="size-3.5" />
            </button>
          )}
        </div>
      </div>

      {view === "code" ? (
        <div className="overflow-x-auto p-3">
          <CodeBlock code={code} language={language} mode="minimal" className="text-[13px]" />
        </div>
      ) : state.status === "ready" ? (
        <DiagramPicture {...state.shown} label={label} className="flex justify-center p-4 [&>svg]:h-auto [&>svg]:max-w-full" />
      ) : (
        <div className="p-4" aria-busy="true" aria-label="Rendering diagram">
          <div className="mx-auto h-28 max-w-md animate-pulse rounded-md bg-secondary/50 motion-reduce:animate-none" />
        </div>
      )}

      <ZoomPanLightbox
        open={zoomOpen}
        onOpenChange={setZoomOpen}
        title={label}
        actions={
          <button
            type="button"
            onClick={handleCopy}
            aria-label="Copy source"
            title="Copy source"
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
        }
      >
        {zoomed && (
          <DiagramPicture
            {...zoomed}
            label={label}
            className="flex items-center justify-center [&>svg]:h-auto [&>svg]:max-h-[75dvh] [&>svg]:max-w-[82vw]"
          />
        )}
      </ZoomPanLightbox>
    </div>
  )
}
