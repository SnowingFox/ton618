"use client"

import * as React from "react"

import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "../../lib/utils"
import { DotGridLoader } from "../glass/dot-grid-loader"

/**
 * The button family (TON-170, Capy study). Every variant uses a pill shape, a 0.5px border,
 * medium text, a short colour/transform transition, brightness 97% while pressed and 55% opacity
 * when disabled, plus a 44px hit area on touch.
 *
 * The visual hierarchy has four roles. `primary` is the single solid action, `secondary` is one
 * hairline plate treatment, `ghost` is text with a quiet hover wash, and `destructive` is a muted
 * text action with a very soft wash on hover. Legacy names remain aliases to these roles so old
 * call sites keep their behavior while the system stays visually consistent.
 */
const INTENT_VARS =
  "[--intent-fg:var(--fg)] [--intent-muted:var(--muted-foreground-1)] [--intent-hover:var(--secondary)] data-[intent=danger]:[--intent-fg:var(--destructive)] data-[intent=danger]:[--intent-muted:var(--destructive)] data-[intent=danger]:[--intent-hover:var(--destructive-soft)]"

const OUTLINE =
  "border-border-2 bg-button text-(--intent-fg) shadow-[inset_0_1px_0_var(--highlight-top,transparent),var(--sh-plate)] hover:bg-button-hover aria-expanded:bg-button-hover"

const GHOST =
  "text-(--intent-muted) hover:bg-(--intent-hover) hover:text-(--intent-fg) aria-expanded:bg-(--intent-hover) aria-expanded:text-(--intent-fg)"

const DESTRUCTIVE =
  "text-destructive hover:bg-destructive-soft/40 hover:text-destructive focus-visible:ring-destructive/20"

const buttonVariants = cva(
  [
    "ton-button group/button relative inline-flex shrink-0 cursor-pointer items-center justify-center rounded-full border-[0.5px] border-transparent bg-clip-padding font-medium whitespace-nowrap outline-none select-none",
    "active:not-aria-[haspopup]:scale-[.97] active:not-aria-[haspopup]:brightness-97 active:shadow-none",
    "focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:ring-offset-1 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-55",
    "data-[loading=true]:cursor-wait data-[loading=true]:active:scale-100 data-[loading=true]:active:brightness-100",
    "motion-reduce:active:not-aria-[haspopup]:scale-100 motion-reduce:transition-none",
    "aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/20",
    "pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:size-full pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2",
    "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-(--icon-sm)",
    INTENT_VARS,
  ].join(" "),
  {
    variants: {
      variant: {
        default: OUTLINE,
        outline: `${OUTLINE} data-[legacy-outline=true]:bg-transparent`,
        brand: OUTLINE,
        brandSubtle: OUTLINE,
        soft: OUTLINE,
        secondary: OUTLINE,
        ghost: GHOST,
        destructive: DESTRUCTIVE,
        destructiveGhost: DESTRUCTIVE,
        plate: OUTLINE,
        link: "border-0 text-primary-ink underline-offset-4 hover:underline",
        primary:
          "border-primary-border bg-primary text-primary-foreground shadow-[inset_0_1px_0_var(--primary-highlight),var(--sh-plate)] hover:bg-primary-hover aria-expanded:bg-primary-hover active:not-aria-[haspopup]:shadow-none",
      },
      /** Corner shape: pill by default. `square` is available for rare legacy compact controls. */
      shape: {
        default: "",
        pill: "rounded-full",
        square: "rounded-(--radius-button)",
      },
      size: {
        // 32px for existing call sites (TON-171 moves screens to sm screen by screen).
        default:
          "h-[var(--button-height-default)] gap-[var(--button-gap-default)] px-[var(--button-padding-default)] text-label",
        // The Capy family size: 28px, 12px medium, px-2.5 (px-2 from md up), 6px gap.
        sm: "h-[var(--button-height-sm)] gap-1.5 px-2.5 text-caption md:px-2",
        xs: "h-[var(--button-height-xs)] gap-1 px-2 text-caption [&_svg:not([class*='size-'])]:size-3.5",
        lg: "h-[var(--button-height-lg)] gap-[var(--button-gap-lg)] px-[var(--button-padding-lg)] text-body",
        icon: "size-[var(--button-height-default)] rounded-full",
        "icon-xs": "size-[var(--button-height-xs)] rounded-full [&_svg:not([class*='size-'])]:size-3.5",
        "icon-sm": "size-[var(--button-height-sm)] rounded-full [&_svg:not([class*='size-'])]:size-4",
        "icon-lg": "size-[var(--button-height-lg)] rounded-full",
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
  /** Re-tints secondary and ghost aliases with the muted destructive token. */
  intent?: "default" | "danger"
  /** Replaces a leading icon with the shared dot-grid loader without changing the button width. */
  loading?: boolean
  /** Accessible status text announced while loading. */
  loadingLabel?: string
}

function Button({
  className,
  variant = "default",
  size = "default",
  shape = "default",
  intent,
  loading = false,
  loadingLabel = "Loading",
  children,
  ...props
}: ButtonProps) {
  const childNodes = React.Children.toArray(children)
  const firstChild = childNodes[0]
  const hasLeadingIcon = React.isValidElement(firstChild) && typeof firstChild.type !== "string"
  const loader = (
    <DotGridLoader
      key="button-loading"
      size={12}
      label={loadingLabel}
      aria-hidden="true"
      className="shrink-0"
    />
  )
  const renderedChildren = loading && hasLeadingIcon
    ? [loader, ...childNodes.slice(1)]
    : loading
      ? <>
          <span className="invisible">{children}</span>
          <span className="pointer-events-none absolute inset-0 grid place-items-center" aria-hidden="true">
            {loader}
          </span>
        </>
      : children

  return (
    <ButtonPrimitive
      data-slot="button"
      data-loading={loading ? "true" : undefined}
      data-intent={intent === "danger" ? "danger" : undefined}
      data-variant={variant ?? "default"}
      aria-busy={loading || undefined}
      className={cn(buttonVariants({ variant, size, shape, className }), shape === "pill" && size === "sm" ? "px-3.5 md:px-3.5" : undefined)}
      {...props}
    >
      {renderedChildren}
    </ButtonPrimitive>
  )
}

export { Button, buttonVariants }
