"use client"

import { Checkbox as CheckboxPrimitive } from "@base-ui/react/checkbox"
import { Check } from "lucide-react"

import { cn } from "../../lib/utils"

/** A box with a check, for choosing several things of a list. For a setting that takes effect at once, use `Switch`. */
function Checkbox({ className, ...props }: CheckboxPrimitive.Root.Props) {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      className={cn(
        "relative inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border-[0.5px] border-border-3 bg-field-bg text-background outline-none transition-colors duration-fast after:absolute after:-inset-2 focus-visible:ring-2 focus-visible:ring-ring/30 data-[checked]:border-transparent data-[checked]:bg-foreground data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50 motion-reduce:transition-none",
        className
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator className="flex data-[unchecked]:hidden">
        <Check className="size-3" strokeWidth={2.5} />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  )
}

export { Checkbox }
