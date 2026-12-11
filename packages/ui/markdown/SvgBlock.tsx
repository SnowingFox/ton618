"use client"

import * as React from "react"
import { Check, Copy, Download, Maximize2 } from "lucide-react"

import { copyText } from "../lib/clipboard"
import { cn } from "../lib/utils"
import { CodeBlock } from "./CodeBlock"
import { getSvgTitle, sanitizeSvg } from "./svg-sanitizer"
import { ZoomPanLightbox } from "./ZoomPanLightbox"

export interface SvgBlockProps {
  /** Raw SVG source. */
  code: string
  /** `false` while the fence is still streaming. */
  complete?: boolean
  className?: string
}

type SvgView = "preview" | "code"

const toolbarButtonClass =
  "inline-flex h-5 cursor-pointer items-center justify-center rounded-[5px] px-1.5 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40"

const iconButtonClass =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"

function toDownloadFilename(label: string): string {
  const slug = label
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
  return `${slug || "graphic"}.svg`
}

/**
 * Renders a ```svg fence inside a bordered card matching `DiagramBlock` chrome,
 * with strict XSS sanitization, `Preview | Code` toggle, copy, `.svg` download,
 * and interactive zoom/pan lightbox.
 */
export function SvgBlock({
  code,
  complete = true,
  className,
}: SvgBlockProps): React.JSX.Element {
  const reactId = React.useId()
  const basePrefix = React.useMemo(
    () => `svg-${reactId.replace(/[^A-Za-z0-9_-]/g, "")}`,
    [reactId]
  )
  const [view, setView] = React.useState<SvgView>("preview")
  const [copied, setCopied] = React.useState(false)
  const [zoomOpen, setZoomOpen] = React.useState(false)

  const sanitized = React.useMemo(() => {
    if (!complete || !code.trim()) return null
    return sanitizeSvg(code, `${basePrefix}-inline-`)
  }, [code, complete, basePrefix])

  // Separate ID prefix for the open lightbox so inline + zoomed SVGs never collide in DOM.
  const zoomedSanitized = React.useMemo(() => {
    if (!zoomOpen || !complete || !code.trim()) return null
    return sanitizeSvg(code, `${basePrefix}-zoom-`)
  }, [zoomOpen, code, complete, basePrefix])

  const label = React.useMemo(() => {
    if (!sanitized || "error" in sanitized) return "SVG"
    return getSvgTitle(sanitized.svg) ?? "SVG"
  }, [sanitized])

  const handleCopy = React.useCallback(async () => {
    const text = sanitized && "svg" in sanitized ? sanitized.svg : code
    if (await copyText(text)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [sanitized, code])

  const handleDownload = React.useCallback(() => {
    if (!sanitized || "error" in sanitized) return
    const blob = new Blob([sanitized.svg], { type: "image/svg+xml;charset=utf-8" })
    const url = URL.createObjectURL(blob)
    const link = document.createElement("a")
    link.href = url
    link.download = toDownloadFilename(label)
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }, [sanitized, label])

  if (!complete || !code.trim()) {
    return <CodeBlock code={code} language="xml" mode="full" className={className} />
  }

  if (!sanitized || "error" in sanitized) {
    const message = sanitized && "error" in sanitized ? sanitized.error : "Invalid SVG"
    return (
      <div data-slot="svg-block" data-state="error" className={cn("my-3 last:mb-0", className)}>
        <CodeBlock code={code} language="xml" mode="full" className="my-0" />
        <p className="mt-1.5 px-0.5 text-[11px] text-muted-foreground-3" title={message}>
          SVG could not be rendered ({message})
        </p>
      </div>
    )
  }

  return (
    <div
      data-slot="svg-block"
      data-state={view}
      className={cn(
        "group relative my-3 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel text-foreground last:mb-0",
        className
      )}
    >
      <div className="flex h-8 items-center justify-between gap-2 border-b-[0.5px] border-border-1 pr-1.5 pl-3">
        <span className="truncate font-mono text-caption text-muted-foreground-2">{label}</span>
        <div
          className={cn(
            "flex shrink-0 items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100",
            (view === "code" || copied || zoomOpen) && "opacity-100"
          )}
        >
          <div
            role="group"
            aria-label="SVG view"
            className="flex items-center rounded-md bg-secondary/70 p-px"
          >
            {(["preview", "code"] as const).map((option) => (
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
                {option === "preview" ? "Preview" : "Code"}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={handleCopy}
            aria-label={copied ? "Copied SVG" : "Copy SVG"}
            title={copied ? "Copied SVG" : "Copy SVG"}
            className={iconButtonClass}
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
          <button
            type="button"
            onClick={handleDownload}
            aria-label="Download SVG"
            title="Download .svg"
            className={iconButtonClass}
          >
            <Download className="size-3.5" />
          </button>
          <button
            type="button"
            onClick={() => setZoomOpen(true)}
            aria-label="Zoom SVG"
            title="Expand"
            className={iconButtonClass}
          >
            <Maximize2 className="size-3.5" />
          </button>
        </div>
      </div>

      {view === "code" ? (
        <div className="overflow-x-auto p-3">
          <CodeBlock code={code} language="xml" mode="minimal" className="text-[13px]" />
        </div>
      ) : (
        <div
          role="img"
          aria-label={label}
          className="flex justify-center overflow-x-auto p-4 [&>svg]:h-auto [&>svg]:max-h-[480px] [&>svg]:max-w-full"
          dangerouslySetInnerHTML={{ __html: sanitized.svg }}
        />
      )}

      <ZoomPanLightbox
        open={zoomOpen}
        onOpenChange={setZoomOpen}
        title={label}
        actions={
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={handleCopy}
              aria-label={copied ? "Copied SVG" : "Copy SVG"}
              title={copied ? "Copied SVG" : "Copy SVG"}
              className={iconButtonClass}
            >
              {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
            </button>
            <button
              type="button"
              onClick={handleDownload}
              aria-label="Download SVG"
              title="Download .svg"
              className={iconButtonClass}
            >
              <Download className="size-3.5" />
            </button>
          </div>
        }
      >
        {zoomedSanitized && "svg" in zoomedSanitized && (
          <div
            role="img"
            aria-label={label}
            className="flex items-center justify-center [&>svg]:h-auto [&>svg]:max-h-[75dvh] [&>svg]:max-w-[82vw]"
            dangerouslySetInnerHTML={{ __html: zoomedSanitized.svg }}
          />
        )}
      </ZoomPanLightbox>
    </div>
  )
}
