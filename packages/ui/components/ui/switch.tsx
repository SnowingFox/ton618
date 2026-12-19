"use client"

import { Switch as SwitchPrimitive } from "@base-ui/react/switch"

import { cn } from "../../lib/utils"

/**
 * On/off switch. `tone="accent"` (default) fills with the one calm accent (`--switch-on`, TON-170);
 * `tone="neutral"` fills with the foreground for quiet settings rows that shouldn't carry colour.
 */
function Switch({
  className,
  size = "default",
  tone = "accent",
  ...props
}: SwitchPrimitive.Root.Props & {
  size?: "sm" | "default"
  tone?: "accent" | "neutral"
}) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      data-size={size}
      data-tone={tone}
      className={cn(
        "peer group/switch relative inline-flex shrink-0 cursor-pointer items-center rounded-full border border-transparent outline-none after:absolute after:-inset-x-2 after:-inset-y-1.5 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/40 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 data-[size=default]:h-4 data-[size=default]:w-7 data-[size=sm]:h-[14px] data-[size=sm]:w-6 data-[checked]:border-transparent data-[checked]:bg-(--switch-on) data-[unchecked]:border-[0.5px] data-[unchecked]:border-border-2 data-[unchecked]:bg-muted transition-colors duration-[120ms] ease-out-quint data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50",
        tone === "neutral" && "data-[checked]:bg-foreground",
        className
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className={cn(
          "pointer-events-none block rounded-full bg-(--switch-thumb-on) shadow-plate ring-0 transition-transform duration-[160ms] ease-out-quint motion-reduce:transition-none group-data-[size=default]/switch:size-3 group-data-[size=sm]/switch:size-2.5 group-data-[size=default]/switch:data-[checked]:translate-x-[13px] group-data-[size=sm]/switch:data-[checked]:translate-x-[11px] group-data-[size=default]/switch:data-[unchecked]:translate-x-[1px] group-data-[size=sm]/switch:data-[unchecked]:translate-x-[1px] data-[checked]:bg-(--switch-thumb-on)",
          tone === "neutral" && "data-[checked]:bg-background"
        )}
      />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
