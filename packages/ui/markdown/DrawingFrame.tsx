"use client"

import * as React from "react"

import { cn } from "../lib/utils"

/**
 * The frame of a drawing keeps it to itself, whatever the drawing says (TON-642). It clips what goes over its edge, it is the page
 * for everything in it that is placed (`contain`), and its layers stay below those of the page (`isolate`). This doesn't depend on
 * the filter of the drawing's CSS, so every drawing in the page goes into one.
 */
export const DRAWING_FRAME_CLASS = "relative isolate overflow-hidden contain-content"

export interface DrawingFrameProps {
  /** SVG from `sanitizeSvg`. */
  svg: string
  label?: string
  className?: string
}

export function DrawingFrame({ svg, label, className }: DrawingFrameProps): React.JSX.Element {
  return (
    <div
      data-slot="drawing-frame"
      role="img"
      aria-label={label}
      className={cn(className, DRAWING_FRAME_CLASS)}
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  )
}
