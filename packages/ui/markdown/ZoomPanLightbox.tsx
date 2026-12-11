"use client"

import * as React from "react"
import { Minus, Plus, RotateCcw, X } from "lucide-react"

import { Dialog, DialogClose, DialogContent, DialogTitle } from "../components/ui/dialog"
import { cn } from "../lib/utils"

export interface ZoomPanLightboxProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  children: React.ReactNode
  actions?: React.ReactNode
}

const MIN_SCALE = 0.25
const MAX_SCALE = 4.0
const STEP_SCALE = 0.25

function clampScale(value: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, Math.round(value * 100) / 100))
}

function isInteractiveTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false
  return Boolean(
    target.closest("button, a, input, select, textarea, [role='button'], [role='tab']")
  )
}

const iconButtonClass =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:pointer-events-none disabled:opacity-40"

/**
 * Full-viewport zoom & pan lightbox shared across SVG, Mermaid diagram, and Chart blocks.
 * Supports pointer-captured drag-to-pan, toolbar zoom controls, and Ctrl/Cmd+wheel zoom
 * clamped to 25%..400%.
 */
export function ZoomPanLightbox({
  open,
  onOpenChange,
  title,
  children,
  actions,
}: ZoomPanLightboxProps): React.JSX.Element {
  const [scale, setScale] = React.useState(1)
  const [offset, setOffset] = React.useState({ x: 0, y: 0 })
  const [dragging, setDragging] = React.useState(false)
  const viewportRef = React.useRef<HTMLDivElement>(null)
  const dragRef = React.useRef<{
    pointerId: number
    startX: number
    startY: number
    originX: number
    originY: number
  } | null>(null)

  const handleReset = React.useCallback(() => {
    setScale(1)
    setOffset({ x: 0, y: 0 })
  }, [])

  React.useEffect(() => {
    if (!open) return
    setScale(1)
    setOffset({ x: 0, y: 0 })
    setDragging(false)
    dragRef.current = null
  }, [open])

  // Attach a non-passive wheel listener so Ctrl/Cmd+wheel suppresses browser zoom cleanly.
  React.useEffect(() => {
    if (!open) return
    const viewport = viewportRef.current
    if (!viewport) return

    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return
      event.preventDefault()
      const factor = Math.exp(-event.deltaY * 0.002)
      setScale((prev) => clampScale(prev * factor))
    }

    viewport.addEventListener("wheel", onWheel, { passive: false })
    return () => {
      viewport.removeEventListener("wheel", onWheel)
    }
  }, [open])

  const handleZoomIn = React.useCallback(() => {
    setScale((prev) => clampScale(prev + STEP_SCALE))
  }, [])

  const handleZoomOut = React.useCallback(() => {
    setScale((prev) => clampScale(prev - STEP_SCALE))
  }, [])

  const handlePointerDown = React.useCallback(
    (event: React.PointerEvent<HTMLDivElement>) => {
      if (event.button !== 0) return
      if (isInteractiveTarget(event.target)) return
      event.currentTarget.setPointerCapture(event.pointerId)
      dragRef.current = {
        pointerId: event.pointerId,
        startX: event.clientX,
        startY: event.clientY,
        originX: offset.x,
        originY: offset.y,
      }
      setDragging(true)
    },
    [offset.x, offset.y]
  )

  const handlePointerMove = React.useCallback((event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return
    const dx = event.clientX - drag.startX
    const dy = event.clientY - drag.startY
    setOffset({ x: drag.originX + dx, y: drag.originY + dy })
  }, [])

  const finishDrag = React.useCallback((event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return
    dragRef.current = null
    setDragging(false)
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }, [])

  const zoomPercent = Math.round(scale * 100)
  const isDefault = scale === 1 && offset.x === 0 && offset.y === 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        className="flex h-[min(90dvh,880px)] w-[min(94vw,1440px)] max-w-[min(94vw,1440px)] flex-col gap-0 overflow-hidden bg-panel p-0 sm:max-w-[min(94vw,1440px)]"
      >
        <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 pr-2 pl-3.5">
          <DialogTitle className="truncate font-mono text-caption font-medium text-foreground">
            {title}
          </DialogTitle>
          <div className="flex shrink-0 items-center gap-1.5">
            {actions}
            <div
              role="group"
              aria-label="Zoom controls"
              className="flex items-center gap-0.5 rounded-md border-[0.5px] border-border-1 bg-card px-1 py-0.5"
            >
              <button
                type="button"
                onClick={handleZoomOut}
                disabled={scale <= MIN_SCALE}
                aria-label="Zoom out"
                title="Zoom out"
                className={iconButtonClass}
              >
                <Minus className="size-3.5" />
              </button>
              <span
                aria-live="polite"
                className="min-w-11 text-center font-mono text-micro text-muted-foreground-1 tabular-nums"
              >
                {zoomPercent}%
              </span>
              <button
                type="button"
                onClick={handleZoomIn}
                disabled={scale >= MAX_SCALE}
                aria-label="Zoom in"
                title="Zoom in"
                className={iconButtonClass}
              >
                <Plus className="size-3.5" />
              </button>
              <button
                type="button"
                onClick={handleReset}
                disabled={isDefault}
                aria-label="Reset zoom and pan"
                title="Reset"
                className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:pointer-events-none disabled:opacity-40"
              >
                <RotateCcw className="size-3" />
                <span>Reset</span>
              </button>
            </div>
            <DialogClose
              render={
                <button
                  type="button"
                  aria-label="Close lightbox"
                  title="Close"
                  className={iconButtonClass}
                />
              }
            >
              <X className="size-4" />
            </DialogClose>
          </div>
        </div>

        <div
          ref={viewportRef}
          data-slot="zoom-pan-viewport"
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={finishDrag}
          onPointerCancel={finishDrag}
          className={cn(
            "relative flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-bg/50 select-none touch-none",
            dragging ? "cursor-grabbing" : "cursor-grab"
          )}
        >
          {open && (
            <div
              className={cn(
                "flex max-h-full max-w-full items-center justify-center p-6",
                !dragging && "transition-transform duration-100 ease-out motion-reduce:transition-none"
              )}
              style={{
                transform: `translate3d(${offset.x}px, ${offset.y}px, 0) scale(${scale})`,
                transformOrigin: "center center",
              }}
            >
              {children}
            </div>
          )}
          <span className="pointer-events-none absolute right-3 bottom-2 text-micro text-muted-foreground-3">
            Drag to pan · Ctrl/Cmd + scroll to zoom
          </span>
        </div>
      </DialogContent>
    </Dialog>
  )
}
