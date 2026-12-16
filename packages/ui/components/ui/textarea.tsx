import type * as React from "react"

import { fieldFocus } from "../../lib/field-focus"
import { cn } from "../../lib/utils"

function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        fieldFocus,
        "flex field-sizing-content min-h-16 w-full rounded-md border-[0.5px] border-input bg-field-bg px-2.5 py-2 text-label text-foreground outline-none placeholder:text-muted-foreground-2 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/20",
        className
      )}
      {...props}
    />
  )
}

export { Textarea }
