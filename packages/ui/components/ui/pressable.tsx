"use client"

import { Button as ButtonPrimitive } from "@base-ui/react/button"

import { cn } from "../../lib/utils"

/**
 * An unstyled interactive surface for rows, cards, tabs and disclosures.
 * The caller owns the complete layout and visual treatment through className.
 */
export type PressableProps = ButtonPrimitive.Props

function Pressable({ className, ...props }: PressableProps) {
  return (
    <ButtonPrimitive
      data-slot="pressable"
      className={cn(
        "cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-ring/25 disabled:pointer-events-none disabled:opacity-55",
        className,
      )}
      {...props}
    />
  )
}

export { Pressable }
