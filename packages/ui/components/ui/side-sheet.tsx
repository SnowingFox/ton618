"use client"

import * as React from "react"
import { createPortal } from "react-dom"
import { Dialog as DialogPrimitive } from "@base-ui/react/dialog"
import { ChevronLeft, X } from "lucide-react"

import { cn } from "../../lib/utils"

export const SIDE_SHEET_MIN_WIDTH = 320
export const SIDE_SHEET_MAX_WIDTH = 760
export const SIDE_SHEET_DEFAULT_WIDTH = 420
/** A docked sheet never takes more than this share of its container. */
export const SIDE_SHEET_MAX_SHARE = 0.45

export function clampSideSheetWidth(width: number, maxWidth = SIDE_SHEET_MAX_WIDTH): number {
  if (!Number.isFinite(width)) return SIDE_SHEET_DEFAULT_WIDTH
  const max = Math.max(SIDE_SHEET_MIN_WIDTH, Math.min(SIDE_SHEET_MAX_WIDTH, maxWidth))
  return Math.min(max, Math.max(SIDE_SHEET_MIN_WIDTH, Math.round(width)))
}

/**
 * - `docked`: in-layout right panel, drag-resizable (320px … 45% of the container).
 * - `overlay`: slides over the content from the right with a backdrop (tablets / narrow windows).
 * - `fullscreen`: covers the whole screen like a pushed page, with a back button (phones).
 */
export type SideSheetPresentation = "docked" | "overlay" | "fullscreen"

export interface SideSheetProps extends Omit<React.HTMLAttributes<HTMLElement>, "title"> {
  /** Called on Esc (when focus is not inside an editable field) and by `SideSheetClose`. */
  onClose: () => void
  /** Initial width in px when uncontrolled; also used as double-click reset width. */
  defaultWidth?: number
  /** Controlled width in px; persisted externally via `onWidthChange`. */
  width?: number
  /** Called while dragging the left resize handle or on double-click reset. */
  onWidthChange?: (width: number) => void
  /** Play subtle right-panel exit transition when unmounting via `usePresence`. */
  exiting?: boolean
  /** Accessible name for the panel. */
  label?: string
  /** Close on Escape. Default: true. */
  closeOnEscape?: boolean
  /** How the sheet sits in the layout. Default: `docked`. */
  presentation?: SideSheetPresentation
  /** Portal non-docked presentations to the viewport and contain keyboard focus. */
  modal?: boolean
  children: React.ReactNode
}

const SideSheetCloseContext = React.createContext<(() => void) | null>(null)
const SideSheetPresentationContext = React.createContext<SideSheetPresentation>("docked")

/** Presentation of the enclosing `SideSheet` (headers adapt, e.g. a back button on phones). */
export function useSideSheetPresentation(): SideSheetPresentation {
  return React.useContext(SideSheetPresentationContext)
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable) return true
  const tag = target.tagName
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT"
}

/**
 * Resizable right-hand side panel: hairline left border, `bg-panel`, slides in
 * from the right, and closes on Escape. Docked it sits in the layout and drags
 * from the left edge to resize; as an overlay it slides over the content with a
 * backdrop; full screen it covers the viewport on narrow devices.
 */
export function SideSheet({
  onClose,
  defaultWidth = SIDE_SHEET_DEFAULT_WIDTH,
  width: controlledWidth,
  onWidthChange,
  exiting = false,
  label = "Side panel",
  closeOnEscape = true,
  presentation = "docked",
  modal = false,
  className,
  style,
  children,
  ...props
}: SideSheetProps): React.JSX.Element {
  const isNested = React.useContext(SideSheetCloseContext) !== null
  const isModal = modal && presentation !== "docked" && typeof document !== "undefined"
  const [uncontrolledWidth, setUncontrolledWidth] = React.useState(() =>
    clampSideSheetWidth(defaultWidth)
  )
  const isControlled = typeof controlledWidth === "number"
  const width = isControlled ? clampSideSheetWidth(controlledWidth) : uncontrolledWidth
  const asideRef = React.useRef<HTMLElement>(null)
  const dragRef = React.useRef<{ startX: number; startWidth: number; maxWidth: number } | null>(
    null
  )
  const onCloseRef = React.useRef(onClose)
  onCloseRef.current = onClose
  const onWidthChangeRef = React.useRef(onWidthChange)
  onWidthChangeRef.current = onWidthChange

  const commitWidth = React.useCallback(
    (next: number) => {
      if (!isControlled) {
        setUncontrolledWidth(next)
      }
      onWidthChangeRef.current?.(next)
    },
    [isControlled]
  )

  React.useEffect(() => {
    if (isModal || !closeOnEscape || exiting || isNested) return
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return
      if (isEditableTarget(event.target)) return
      onCloseRef.current()
    }
    window.addEventListener("keydown", handleKeyDown)
    return () => window.removeEventListener("keydown", handleKeyDown)
  }, [closeOnEscape, exiting, isNested, isModal])

  // When rendered inside another SideSheet (e.g. SubagentSideView inside WorkspacePanel),
  // fill the enclosing sheet seamlessly without double borders, resize handles, or portals.
  if (isNested) {
    return (
      <SideSheetCloseContext.Provider value={onClose}>
        <SideSheetPresentationContext.Provider value="docked">
          <div
            data-slot="side-sheet-embedded"
            aria-label={label}
            className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel"
          >
            {children}
          </div>
        </SideSheetPresentationContext.Provider>
      </SideSheetCloseContext.Provider>
    )
  }

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.preventDefault()
    const aside = asideRef.current
    const containerWidth = aside?.parentElement?.clientWidth
    const maxWidth = containerWidth ? containerWidth * SIDE_SHEET_MAX_SHARE : SIDE_SHEET_MAX_WIDTH
    // Start from what is rendered (CSS may have capped the stored width)
    const startWidth = aside?.getBoundingClientRect().width ?? width
    dragRef.current = { startX: event.clientX, startWidth, maxWidth }
    event.currentTarget.setPointerCapture(event.pointerId)
  }

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag) return
    commitWidth(
      clampSideSheetWidth(drag.startWidth + (drag.startX - event.clientX), drag.maxWidth)
    )
  }

  const handlePointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return
    dragRef.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }

  const docked = presentation === "docked"
  const fullscreen = presentation === "fullscreen"

  const aside = (
    <aside
      ref={asideRef}
      data-slot="side-sheet"
      data-presentation={presentation}
      data-exiting={exiting ? "true" : undefined}
      aria-label={label}
      role={docked ? undefined : "dialog"}
      aria-modal={fullscreen || isModal ? true : undefined}
      tabIndex={isModal ? -1 : undefined}
      style={docked ? { width, ...style } : style}
      className={cn(
        !exiting && "glass-side-sheet-enter",
        "flex flex-col bg-panel outline-none",
        docked &&
          "relative h-full max-w-[45%] min-w-[320px] shrink-0 border-l-[0.5px] border-border-1 transition-[border-color] has-[>[data-slot=side-sheet-resize]:hover]:border-border-2",
        presentation === "overlay" &&
          (isModal ? "fixed" : "absolute"),
        presentation === "overlay" &&
          "inset-y-0 right-0 z-40 w-[min(420px,calc(100%-48px))] border-l-[0.5px] border-border-1 shadow-overlay",
        fullscreen &&
          "fixed inset-0 z-50 w-full pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]",
        className,
        exiting && "glass-workspace-panel-exit"
      )}
      {...props}
    >
      {docked && (
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize panel"
          data-slot="side-sheet-resize"
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerCancel={handlePointerUp}
          onDoubleClick={() => commitWidth(clampSideSheetWidth(defaultWidth))}
          className="absolute inset-y-0 -left-1 z-10 w-2 cursor-col-resize touch-none"
        />
      )}
      {children}
    </aside>
  )

  return (
    <SideSheetCloseContext.Provider value={onClose}>
      <SideSheetPresentationContext.Provider value={presentation}>
        {isModal ? (
          <DialogPrimitive.Root
            open
            onOpenChange={(open, details) => {
              if (!open && (closeOnEscape || details.reason !== "escape-key")) onCloseRef.current()
            }}
          >
            <DialogPrimitive.Portal>
              {!fullscreen && (
                <DialogPrimitive.Backdrop
                  data-slot="side-sheet-backdrop"
                  className="fixed inset-0 z-40 animate-crossfade-in bg-[color-mix(in_oklch,var(--overlay)_45%,transparent)]"
                />
              )}
              <DialogPrimitive.Popup render={aside} initialFocus={asideRef} />
            </DialogPrimitive.Portal>
          </DialogPrimitive.Root>
        ) : presentation === "overlay" ? (
          <>
            <div
              aria-hidden="true"
              data-slot="side-sheet-backdrop"
              onClick={() => onCloseRef.current()}
              className={cn(
                "absolute inset-0 z-40 bg-[color-mix(in_oklch,var(--overlay)_45%,transparent)]",
                exiting ? "animate-crossfade-out pointer-events-none" : "animate-crossfade-in"
              )}
            />
            {aside}
          </>
        ) : fullscreen && typeof document !== "undefined" ? (
          // Escape the app panel's stacking context so nothing floats above the page
          createPortal(aside, document.body)
        ) : (
          aside
        )}
      </SideSheetPresentationContext.Provider>
    </SideSheetCloseContext.Provider>
  )
}

export function SideSheetHeader({
  className,
  children,
  ...props
}: React.ComponentProps<"div">): React.JSX.Element {
  return (
    <div
      data-slot="side-sheet-header"
      className={cn(
        "flex min-h-12 shrink-0 items-start gap-2 border-b-[0.5px] border-border-1 px-4 py-2.5",
        className
      )}
      {...props}
    >
      {children}
    </div>
  )
}

export function SideSheetBody({
  className,
  children,
  ...props
}: React.ComponentProps<"div">): React.JSX.Element {
  return (
    <div
      data-slot="side-sheet-body"
      className={cn("min-h-0 flex-1 overflow-y-auto px-4 py-3", className)}
      {...props}
    >
      {children}
    </div>
  )
}

/**
 * Back button for the full-screen (phone) presentation, placed at the start of
 * the header like a pushed page. Renders nothing in the other presentations.
 */
export function SideSheetBack({
  className,
  onClick,
  always = false,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & {
  /** Also beside a page: the way back is inside the sheet. */
  always?: boolean
}): React.JSX.Element | null {
  const close = React.useContext(SideSheetCloseContext)
  const presentation = React.useContext(SideSheetPresentationContext)
  if (presentation !== "fullscreen" && !always) return null
  return (
    <button
      type="button"
      aria-label="Back"
      data-slot="side-sheet-back"
      onClick={(event) => {
        onClick?.(event)
        if (!event.defaultPrevented) close?.()
      }}
      className={cn(
        "-ml-2 inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground",
        className
      )}
      {...props}
    >
      <ChevronLeft className="size-5" />
    </button>
  )
}

/** Close (✕) button; hidden in the full-screen presentation, where `SideSheetBack` closes. */
export function SideSheetClose({
  className,
  onClick,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement>): React.JSX.Element | null {
  const close = React.useContext(SideSheetCloseContext)
  const presentation = React.useContext(SideSheetPresentationContext)
  if (presentation === "fullscreen") return null
  return (
    <button
      type="button"
      aria-label="Close panel"
      data-slot="side-sheet-close"
      onClick={(event) => {
        onClick?.(event)
        if (!event.defaultPrevented) close?.()
      }}
      className={cn(
        "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground",
        className
      )}
      {...props}
    >
      <X className="size-4" />
    </button>
  )
}
