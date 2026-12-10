"use client"

import * as React from "react"
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible"
import { ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"
import { TextShimmer, type TextShimmerTone } from "./text-shimmer"

export interface CollapsibleStepProps {
  /** Primary action label (e.g. "Thought 4s", "Explored 3 files", "Read"). */
  action: React.ReactNode
  /** Optional secondary detail text beside the action label. */
  details?: React.ReactNode
  /** Whether the step is actively streaming / running. */
  loading?: boolean
  /** Whether to shimmer the details text alongside the action while loading. */
  shimmerDetails?: boolean
  tone?: TextShimmerTone
  /** Leading icon or indicator (optional). */
  icon?: React.ReactNode
  /** Trailing metadata (duration, counts, etc.). */
  trailing?: React.ReactNode
  defaultOpen?: boolean
  open?: boolean
  onOpenChange?: (open: boolean) => void
  /** Disable expand/collapse interaction (renders bare line with no panel). */
  collapsible?: boolean
  className?: string
  triggerClassName?: string
  panelClassName?: string
  children?: React.ReactNode
}

/**
 * Bare borderless collapsible step line (`13px`).
 * The disclosure chevron stays hidden at rest and reveals smoothly on hover,
 * focus, or when expanded.
 */
export function CollapsibleStep({
  action,
  details,
  loading = false,
  shimmerDetails = false,
  tone = "secondary",
  icon,
  trailing,
  defaultOpen = false,
  open,
  onOpenChange,
  collapsible = true,
  className,
  triggerClassName,
  panelClassName,
  children,
}: CollapsibleStepProps): React.JSX.Element {
  const canExpand = collapsible && children !== undefined && children !== null

  const labelContent = (
    <>
      {icon && (
        <span className="flex shrink-0 items-center text-muted-foreground-2">
          {icon}
        </span>
      )}
      <span className="flex min-w-0 items-baseline gap-1.5 truncate">
        {loading ? (
          <TextShimmer tone={tone} className="font-medium">
            {action}
          </TextShimmer>
        ) : (
          <span
            data-slot="collapsible-step-action"
            className={cn(
              "font-medium",
              tone === "primary"
                ? "text-foreground"
                : tone === "tertiary"
                  ? "text-muted-foreground-2"
                  : tone === "inherit"
                    ? "text-inherit"
                    : "text-muted-foreground-1"
            )}
          >
            {action}
          </span>
        )}
        {details !== undefined && details !== null && details !== "" && (
          <span className="truncate text-muted-foreground-2">
            {loading && shimmerDetails ? (
              <TextShimmer tone="tertiary">{details}</TextShimmer>
            ) : (
              details
            )}
          </span>
        )}
      </span>
      {canExpand && (
        <ChevronRight
          aria-hidden="true"
          className="glass-collapsible-chevron size-3.5 shrink-0 text-muted-foreground-2"
        />
      )}
      {trailing && (
        <span className="ml-auto flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
          {trailing}
        </span>
      )}
    </>
  )

  if (!canExpand) {
    return (
      <div
        data-slot="collapsible-step"
        className={cn(
          "group/step flex min-h-6 items-center gap-1.5 text-[13px] leading-[18px]",
          className
        )}
      >
        {labelContent}
      </div>
    )
  }

  return (
    <CollapsiblePrimitive.Root
      data-slot="collapsible-step"
      defaultOpen={defaultOpen}
      open={open}
      onOpenChange={onOpenChange}
      className={cn("group/step flex flex-col", className)}
    >
      <CollapsiblePrimitive.Trigger
        data-slot="collapsible-step-trigger"
        className={cn(
          "flex min-h-6 cursor-pointer items-center gap-1.5 py-0.5 text-left text-[13px] leading-[18px] outline-none select-none focus-visible:[&_[data-slot=collapsible-step-action]]:text-foreground",
          trailing ? "w-full" : "w-fit max-w-full",
          triggerClassName
        )}
      >
        {labelContent}
      </CollapsiblePrimitive.Trigger>
      <CollapsiblePrimitive.Panel
        data-slot="collapsible-step-panel"
        className={cn("glass-collapsible-panel", panelClassName)}
      >
        <div className="pt-1 pb-1.5">{children}</div>
      </CollapsiblePrimitive.Panel>
    </CollapsiblePrimitive.Root>
  )
}
