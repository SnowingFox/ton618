import type * as React from "react"

import { cn } from "../../lib/utils"

export interface SectionLabelProps extends Omit<React.ComponentProps<"div">, "title"> {
  /** Optional action on the right of the label ("+ Add trigger", "View threads"). */
  action?: React.ReactNode
}

/**
 * A small muted label ABOVE a white hairline card (TON-170, Capy study): caption size, medium
 * weight, muted-foreground-2, with an optional quiet action on the right. The card below it is
 * a `SettingsCard` (or any `bg-card` hairline frame).
 */
function SectionLabel({ action, className, children, ...props }: SectionLabelProps) {
  return (
    <div
      data-slot="section-label"
      className={cn("flex min-h-6 items-center justify-between gap-3 px-0.5", className)}
      {...props}
    >
      <h3 className="min-w-0 truncate text-label font-medium text-muted-foreground-2">{children}</h3>
      {action && (
        <div className="flex shrink-0 items-center gap-1 text-label text-muted-foreground-2 [&_button]:cursor-pointer [&_button:hover]:text-foreground">
          {action}
        </div>
      )}
    </div>
  )
}

/** One muted centred line inside a card when it has nothing to list ("No events yet"). */
function CardEmpty({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-empty"
      className={cn("px-4 py-5 text-center text-label text-muted-foreground-2", className)}
      {...props}
    />
  )
}

export { SectionLabel, CardEmpty }
