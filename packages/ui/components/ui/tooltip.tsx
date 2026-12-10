"use client"

import { useEffect } from "react"
import { Tooltip as TooltipPrimitive } from "@base-ui/react/tooltip"

import { cn } from "../../lib/utils"

const TOOLTIP_OPEN_DELAY = 450
const TOOLTIP_INSTANT_WINDOW = 400

let openPopups = 0
let lastPopupClosedAt = Number.NEGATIVE_INFINITY

function isTooltipInstantPhase(): boolean {
  return (
    openPopups > 0 ||
    Date.now() - lastPopupClosedAt < TOOLTIP_INSTANT_WINDOW
  )
}

function TooltipActivity() {
  useEffect(() => {
    openPopups += 1
    return () => {
      openPopups -= 1
      lastPopupClosedAt = Date.now()
    }
  }, [])
  return null
}

function TooltipProvider({
  delay = TOOLTIP_OPEN_DELAY,
  timeout = TOOLTIP_INSTANT_WINDOW,
  ...props
}: TooltipPrimitive.Provider.Props) {
  return (
    <TooltipPrimitive.Provider
      data-slot="tooltip-provider"
      delay={delay}
      timeout={timeout}
      {...props}
    />
  )
}

function Tooltip({ ...props }: TooltipPrimitive.Root.Props) {
  return <TooltipPrimitive.Root data-slot="tooltip" {...props} />
}

function TooltipTrigger({ ...props }: TooltipPrimitive.Trigger.Props) {
  return <TooltipPrimitive.Trigger data-slot="tooltip-trigger" {...props} />
}

function TooltipContent({
  className,
  side = "top",
  sideOffset = 5,
  align = "center",
  alignOffset = 0,
  anchor,
  children,
  ...props
}: TooltipPrimitive.Popup.Props &
  Pick<
    TooltipPrimitive.Positioner.Props,
    "align" | "alignOffset" | "side" | "sideOffset" | "anchor"
  >) {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        anchor={anchor}
        className="isolate z-50 [--tooltip-fill:var(--tooltip)] [--tooltip-elevation:var(--tooltip-shadow)]"
      >
        <TooltipPrimitive.Popup
          data-slot="tooltip-content"
          className={cn(
            "dark z-50 inline-flex w-fit max-w-xs origin-(--transform-origin) items-center gap-1.5 rounded-md bg-(--tooltip-fill) px-2.5 py-1 text-caption text-foreground shadow-(--tooltip-elevation) transition duration-100 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[starting-style]:scale-95 data-[starting-style]:opacity-0 motion-reduce:transition-none has-data-[slot=kbd]:pr-1.5",
            className
          )}
          {...props}
        >
          <TooltipActivity />
          {children}
        </TooltipPrimitive.Popup>
      </TooltipPrimitive.Positioner>
    </TooltipPrimitive.Portal>
  )
}

export {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
  TooltipProvider,
  TOOLTIP_OPEN_DELAY,
  TOOLTIP_INSTANT_WINDOW,
  isTooltipInstantPhase,
}
