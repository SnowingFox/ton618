"use client"

import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "../../lib/utils"

const buttonVariants = cva(
  "group/button inline-flex shrink-0 items-center justify-center rounded-md border border-transparent bg-clip-padding text-body font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow,transform] outline-none select-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/40 active:not-aria-[haspopup]:translate-y-px disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground hover:bg-primary/90",
        outline:
          "border-[0.5px] border-border-2 bg-button text-foreground shadow-plate hover:bg-button-hover aria-expanded:bg-button-hover",
        brand:
          "border-brand bg-brand text-brand-foreground hover:bg-brand/90 active:bg-brand/85 aria-expanded:bg-brand/90",
        brandSubtle:
          "border-primary/25 bg-primary-soft text-primary-ink hover:bg-primary-soft-hover aria-expanded:bg-primary-soft-hover",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-secondary-hover aria-expanded:bg-secondary-hover",
        ghost:
          "text-foreground hover:bg-secondary aria-expanded:bg-secondary",
        destructive:
          "bg-destructive-soft text-destructive hover:bg-destructive-soft-hover focus-visible:border-destructive/40 focus-visible:ring-destructive/20",
        destructiveGhost:
          "bg-transparent text-destructive hover:bg-destructive-soft focus-visible:border-destructive/40 focus-visible:ring-destructive/20",
        link: "text-primary-ink underline-offset-4 hover:underline",
      },
      size: {
        default:
          "h-[var(--button-height-default)] gap-[var(--button-gap-default)] px-[var(--button-padding-default)]",
        xs: "h-[var(--button-height-xs)] gap-[var(--button-gap-xs)] rounded-md px-[var(--button-padding-xs)] text-caption [&_svg:not([class*='size-'])]:size-3.5",
        sm: "h-[var(--button-height-sm)] gap-[var(--button-gap-sm)] rounded-md px-[var(--button-padding-sm)] text-label [&_svg:not([class*='size-'])]:size-3.5",
        lg: "h-[var(--button-height-lg)] gap-[var(--button-gap-lg)] rounded-lg px-[var(--button-padding-lg)]",
        icon: "size-[var(--button-height-default)]",
        "icon-xs":
          "size-[var(--button-height-xs)] rounded-md [&_svg:not([class*='size-'])]:size-3.5",
        "icon-sm":
          "size-[var(--button-height-sm)] rounded-md [&_svg:not([class*='size-'])]:size-4",
        "icon-lg": "size-[var(--button-height-lg)] rounded-lg",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

export interface ButtonProps
  extends ButtonPrimitive.Props,
    VariantProps<typeof buttonVariants> {}

function Button({
  className,
  variant = "default",
  size = "default",
  ...props
}: ButtonProps) {
  return (
    <ButtonPrimitive
      data-slot="button"
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
