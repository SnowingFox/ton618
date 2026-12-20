"use client"

import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "../../lib/utils"

/**
 * The button family (TON-170, Capy study; owner: flat, no black fills). Every variant shares a
 * 4px radius, a 0.5px border, medium text, a colour-only 100ms transition, brightness 97% while
 * pressed and 55% opacity when disabled, plus a 44px hit area on touch. Colours come through
 * intent variables, so `intent="danger"` re-tints ghost / outline / plate in the muted
 * destructive token instead of needing more variants.
 *
 * - ghost: muted text, secondary wash on hover (⋯, "Edit in chat", "Test").
 * - outline: hairline border, foreground text, no fill: the main action ("Run now", "Approve").
 * - plate: white, hairline, faint plate lift ("Save").
 * - soft (alias secondary): a secondary fill.
 * - destructive: soft red wash + muted red text; destructiveGhost: muted red text only.
 * - default / brand map to outline, brandSubtle to soft: nothing renders as a black block.
 * - primary: the ONE exception (owner, TON-181): a solid graphite fill (inverted to light in dark
 *   mode), no border, for the single primary action of a decision card or row ("Approve",
 *   "Track goal", "Complete", "Add $20"), as a pill (`shape="pill"`).
 *   Don't use it anywhere else.
 */
const INTENT_VARS =
  "[--intent-fg:var(--fg)] [--intent-muted:var(--muted-foreground-1)] [--intent-hover:var(--secondary)] data-[intent=danger]:[--intent-fg:var(--destructive)] data-[intent=danger]:[--intent-muted:var(--destructive)] data-[intent=danger]:[--intent-hover:var(--destructive-soft)]"

const OUTLINE =
  "border-border-2 bg-transparent text-(--intent-fg) hover:bg-(--intent-hover) aria-expanded:bg-(--intent-hover)"

const buttonVariants = cva(
  [
    "group/button relative inline-flex shrink-0 cursor-pointer items-center justify-center rounded-[var(--radius-button)] border-[0.5px] border-transparent bg-clip-padding font-medium whitespace-nowrap outline-none select-none",
    "transition-[color,background-color,border-color,box-shadow,transform] duration-150 ease-out active:not-aria-[haspopup]:brightness-97",
    "focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/30 disabled:pointer-events-none disabled:opacity-55",
    "aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/20",
    "pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:size-full pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2",
    "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-(--icon-sm)",
    INTENT_VARS,
  ].join(" "),
  {
    variants: {
      variant: {
        default: OUTLINE,
        outline: OUTLINE,
        plate:
          "border-border-2 bg-button text-(--intent-fg) shadow-[inset_0_1px_0_var(--highlight-top,transparent),var(--sh-plate)] hover:bg-button-hover active:shadow-none aria-expanded:bg-button-hover",
        brand: OUTLINE,
        brandSubtle:
          "bg-secondary text-foreground hover:bg-secondary-hover aria-expanded:bg-secondary-hover",
        soft: "bg-secondary text-(--intent-fg) hover:bg-secondary-hover aria-expanded:bg-secondary-hover",
        secondary:
          "bg-secondary text-(--intent-fg) hover:bg-secondary-hover aria-expanded:bg-secondary-hover",
        ghost:
          "text-(--intent-muted) hover:bg-(--intent-hover) hover:text-(--intent-fg) aria-expanded:bg-(--intent-hover) aria-expanded:text-(--intent-fg)",
        destructive:
          "bg-destructive-soft text-destructive hover:bg-destructive-soft-hover focus-visible:border-destructive/40 focus-visible:ring-destructive/20",
        destructiveGhost:
          "bg-transparent text-destructive hover:bg-destructive-soft focus-visible:border-destructive/40 focus-visible:ring-destructive/20",
        link: "border-0 text-primary-ink underline-offset-4 hover:underline",
        primary:
          "border-transparent bg-primary text-primary-foreground shadow-[inset_0_1px_0_var(--highlight-top,transparent)] hover:bg-[color-mix(in_oklch,var(--primary)_86%,var(--background))] aria-expanded:bg-[color-mix(in_oklch,var(--primary)_86%,var(--background))] focus-visible:ring-offset-1 focus-visible:ring-offset-background",
      },
      /** Corner shape: the family's 4px, or a full pill (decision primaries). */
      shape: {
        default: "",
        pill: "rounded-full px-3.5 md:px-3.5",
      },
      size: {
        // 32px for existing call sites (TON-171 moves screens to sm screen by screen).
        default:
          "h-[var(--button-height-default)] gap-[var(--button-gap-default)] px-[var(--button-padding-default)] text-label",
        // The Capy family size: 28px, 12px medium, px-2.5 (px-2 from md up), 6px gap.
        sm: "h-[var(--button-height-sm)] gap-1.5 px-2.5 text-caption md:px-2",
        xs: "h-[var(--button-height-xs)] gap-1 px-2 text-caption [&_svg:not([class*='size-'])]:size-3.5",
        lg: "h-[var(--button-height-lg)] gap-[var(--button-gap-lg)] rounded-[6px] px-[var(--button-padding-lg)] text-body",
        icon: "size-[var(--button-height-default)]",
        "icon-xs": "size-[var(--button-height-xs)] [&_svg:not([class*='size-'])]:size-3.5",
        "icon-sm": "size-[var(--button-height-sm)] [&_svg:not([class*='size-'])]:size-4",
        "icon-lg": "size-[var(--button-height-lg)] rounded-[6px]",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
      shape: "default",
    },
  }
)

export interface ButtonProps
  extends ButtonPrimitive.Props,
    VariantProps<typeof buttonVariants> {
  /** Re-tints ghost / outline / plate / soft in the muted destructive token. */
  intent?: "default" | "danger"
}

function Button({
  className,
  variant = "default",
  size = "default",
  shape = "default",
  intent,
  ...props
}: ButtonProps) {
  return (
    <ButtonPrimitive
      data-slot="button"
      data-intent={intent === "danger" ? "danger" : undefined}
      data-variant={variant === "primary" ? "primary" : undefined}
      className={cn(buttonVariants({ variant, size, shape, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
