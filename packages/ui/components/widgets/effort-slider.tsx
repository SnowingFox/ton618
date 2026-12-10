"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import { BayerDitherCanvas } from "./bayer-dither"

const THUMB_ZONE_PX = 18

export interface EffortSliderProps<T extends string = string> {
  /** Ordered effort levels from lowest to highest (e.g. ["low", "medium", "high", "max"]). */
  efforts: readonly T[]
  /** Currently selected effort level. */
  value?: T
  /** Called as pointer drags or keyboard steps across levels. */
  onChange: (effort: T) => void
  /** Called when pointer capture ends or keyboard adjustment commits. */
  onCommit?: () => void
  disabled?: boolean
  /** Larger hit area for touch layouts. */
  touch?: boolean
  /** When true, clicking the currently selected step still fires onChange (e.g. to re-enable from off). */
  off?: boolean
  /** Show compact clickable step labels beneath the track (e.g. Low · Med · High · XHigh · Max). Default: true. */
  showLabels?: boolean
  /** Human-readable formatter for aria-valuetext and tooltips. */
  formatLabel?: (effort: T) => string
  ariaLabel?: string
  className?: string
}

function defaultFormatLabel(effort: string): string {
  const lower = effort.toLowerCase()
  if (lower === "xhigh") return "XHigh"
  return effort.charAt(0).toUpperCase() + effort.slice(1)
}

function formatCompactStepLabel(effort: string, fullLabel: string): string {
  const lower = effort.toLowerCase()
  if (lower === "medium") return "Med"
  if (lower === "xhigh") return "XHigh"
  if (lower === "minimal") return "Min"
  return fullLabel
}

/**
 * Restrained monochrome stepped Reasoning Effort slider featuring pointer-capture
 * drag, crisp step notches, an embedded 4x4 Bayer dither fill bar, refined right-aligned
 * thumb, clickable step labels, and full ArrowLeft/ArrowRight keyboard navigation.
 */
export function EffortSlider<T extends string = string>({
  efforts,
  value,
  onChange,
  onCommit,
  disabled = false,
  touch = false,
  off = false,
  showLabels = true,
  formatLabel = defaultFormatLabel,
  ariaLabel = "Reasoning effort",
  className,
}: EffortSliderProps<T>): React.JSX.Element {
  const rawIndex = value === undefined ? 0 : efforts.indexOf(value)
  const activeIndex = Math.max(0, rawIndex)
  const maxStep = Math.max(1, efforts.length - 1)
  const currentEffort = efforts[activeIndex]
  const [hoveredIndex, setHoveredIndex] = React.useState<number | null>(null)

  const resolveIndexFromClientX = React.useCallback(
    (e: React.PointerEvent<HTMLDivElement>): number => {
      const rect = e.currentTarget.getBoundingClientRect()
      const usableWidth = Math.max(1, rect.width - THUMB_ZONE_PX)
      const ratio = Math.min(
        1,
        Math.max(0, (e.clientX - rect.left - THUMB_ZONE_PX / 2) / usableWidth)
      )
      return Math.round(ratio * (efforts.length - 1))
    },
    [efforts.length]
  )

  const pickFromClientX = React.useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (disabled || efforts.length === 0) return
      const next = efforts[resolveIndexFromClientX(e)]
      if (next !== undefined && (off || next !== value)) {
        onChange(next)
      }
    },
    [disabled, efforts, off, value, onChange, resolveIndexFromClientX]
  )

  const tickLeft = (index: number) =>
    `calc(${THUMB_ZONE_PX / 2}px + (100% - ${THUMB_ZONE_PX}px) * ${index / maxStep})`

  const fillWidth = `calc(${THUMB_ZONE_PX}px + (100% - ${THUMB_ZONE_PX}px) * ${activeIndex / maxStep})`

  const handlePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (disabled) return
    e.stopPropagation()
    e.currentTarget.setPointerCapture(e.pointerId)
    pickFromClientX(e)
  }

  const handlePointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (disabled || efforts.length === 0) return
    setHoveredIndex(resolveIndexFromClientX(e))
    if (e.buttons === 1) {
      pickFromClientX(e)
    }
  }

  const handlePointerLeave = () => {
    setHoveredIndex(null)
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (disabled || efforts.length === 0) return
    let nextIndex = activeIndex
    if (e.key === "ArrowLeft" || e.key === "ArrowDown") {
      nextIndex = Math.max(0, activeIndex - 1)
    } else if (e.key === "ArrowRight" || e.key === "ArrowUp") {
      nextIndex = Math.min(efforts.length - 1, activeIndex + 1)
    } else if (e.key === "Home") {
      nextIndex = 0
    } else if (e.key === "End") {
      nextIndex = efforts.length - 1
    } else {
      return
    }

    e.preventDefault()
    const next = efforts[nextIndex]
    if (next !== undefined && (off || next !== value)) {
      onChange(next)
      onCommit?.()
    }
  }

  const handleStepSelect = (effort: T) => {
    if (disabled) return
    if (off || effort !== value) {
      onChange(effort)
      onCommit?.()
    }
  }

  const hoveredEffort =
    hoveredIndex !== null ? efforts[hoveredIndex] : undefined

  return (
    <div
      data-slot="effort-slider-root"
      className={cn("flex w-full flex-col gap-1", className)}
    >
      <div
        role="slider"
        data-slot="effort-slider"
        tabIndex={disabled ? -1 : 0}
        aria-label={ariaLabel}
        aria-disabled={disabled || undefined}
        aria-valuemin={0}
        aria-valuemax={Math.max(0, efforts.length - 1)}
        aria-valuenow={activeIndex}
        aria-valuetext={currentEffort ? formatLabel(currentEffort) : undefined}
        title={hoveredEffort ? formatLabel(hoveredEffort) : currentEffort ? formatLabel(currentEffort) : undefined}
        className={cn(
          "group/slider w-full touch-none rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
          disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer",
          touch && "-my-2 py-2"
        )}
        onMouseDown={(e) => {
          if (!disabled) e.preventDefault()
        }}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerLeave={handlePointerLeave}
        onLostPointerCapture={() => {
          if (!disabled) onCommit?.()
        }}
        onKeyDown={handleKeyDown}
      >
        <div
          className={cn(
            "relative w-full overflow-hidden rounded-md bg-secondary ring-1 ring-inset ring-border-1",
            touch ? "h-9" : "h-7"
          )}
        >
          {/* Subtle step notches */}
          {efforts.map((effort, index) =>
            index <= activeIndex ? null : (
              <span
                key={effort}
                aria-hidden="true"
                className={cn(
                  "absolute top-1/2 h-2 w-px -translate-x-1/2 -translate-y-1/2 transition-colors duration-150",
                  hoveredIndex === index ? "bg-foreground/50" : "bg-border-3"
                )}
                style={{ left: tickLeft(index) }}
              />
            )
          )}

          {/* Active monochrome primary fill + Bayer dither texture + sleek right-aligned thumb */}
          <div
            className="absolute inset-y-0 left-0 overflow-hidden rounded-md bg-primary transition-[width] duration-200 ease-out motion-reduce:transition-none"
            style={{ width: fillWidth }}
          >
            <BayerDitherCanvas
              from={0}
              to={0.45}
              className="inset-y-0 left-0 h-full w-[calc(100%-18px)] text-primary-foreground opacity-35"
            />
            <span
              aria-hidden="true"
              className="absolute inset-y-1 right-1 w-3.5 rounded-[3px] bg-primary-foreground shadow-sm transition-transform duration-150 ease-out group-active/slider:scale-95 motion-reduce:transition-none"
            />
          </div>
        </div>
      </div>

      {showLabels && efforts.length > 1 && (
        <div
          data-slot="effort-slider-labels"
          className="flex items-center justify-between gap-1 px-0.5"
        >
          {efforts.map((effort, index) => {
            const full = formatLabel(effort)
            const compact = formatCompactStepLabel(effort, full)
            const isSelected = index === activeIndex
            const isHovered = index === hoveredIndex
            return (
              <button
                key={effort}
                type="button"
                disabled={disabled}
                title={full}
                onClick={() => handleStepSelect(effort)}
                className={cn(
                  "rounded-xs px-0.5 py-0.5 text-[10.5px] leading-none transition-colors outline-none select-none focus-visible:ring-1 focus-visible:ring-ring/50",
                  disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer",
                  isSelected
                    ? "font-medium text-foreground"
                    : isHovered
                      ? "text-muted-foreground-1"
                      : "text-muted-foreground-3 hover:text-muted-foreground-1"
                )}
              >
                {compact}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
