"use client"

import type * as React from "react"
import { PreviewCard as PreviewCardPrimitive } from "@base-ui/react/preview-card"

import { cn } from "../../lib/utils"

function PreviewCard({ ...props }: PreviewCardPrimitive.Root.Props) {
  return <PreviewCardPrimitive.Root data-slot="preview-card" {...props} />
}

function PreviewCardTrigger({
  delay = 220,
  closeDelay = 160,
  ...props
}: PreviewCardPrimitive.Trigger.Props) {
  return (
    <PreviewCardPrimitive.Trigger
      data-slot="preview-card-trigger"
      delay={delay}
      closeDelay={closeDelay}
      {...props}
    />
  )
}

function PreviewCardContent({
  className,
  align = "start",
  alignOffset = 0,
  side = "right",
  sideOffset = 8,
  collisionAvoidance,
  keepMounted,
  ...props
}: PreviewCardPrimitive.Popup.Props &
  Pick<
    PreviewCardPrimitive.Positioner.Props,
    "align" | "alignOffset" | "side" | "sideOffset" | "collisionAvoidance"
  > &
  Pick<PreviewCardPrimitive.Portal.Props, "keepMounted">) {
  return (
    <PreviewCardPrimitive.Portal keepMounted={keepMounted}>
      <PreviewCardPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        collisionAvoidance={collisionAvoidance}
        className="isolate z-50"
      >
        <PreviewCardPrimitive.Popup
          data-slot="preview-card-content"
          className={cn(
            "z-50 flex w-80 origin-(--transform-origin) flex-col rounded-xl border-[0.5px] border-border-2/80 bg-popover text-label text-popover-foreground shadow-[0_10px_30px_-10px_oklch(0%_0_0/0.14),0_2px_8px_-2px_oklch(0%_0_0/0.06)] outline-hidden transition-[opacity,transform] duration-150 ease-out data-[starting-style]:translate-y-1 data-[starting-style]:scale-[0.985] data-[starting-style]:opacity-0 data-[ending-style]:translate-y-0.5 data-[ending-style]:scale-[0.985] data-[ending-style]:opacity-0 motion-reduce:transition-none",
            className
          )}
          {...props}
        />
      </PreviewCardPrimitive.Positioner>
    </PreviewCardPrimitive.Portal>
  )
}

export { PreviewCard, PreviewCardTrigger, PreviewCardContent }
