import * as React from "react";
import { ChevronDown } from "lucide-react";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { SECTION_BAR_INTERACTIVE } from "./section-bar";

export interface SectionHeaderProps {
  label: React.ReactNode;
  /** Count after the label; `null` renders a same-size skeleton while loading. */
  count?: number | null;
  open: boolean;
  onToggle: () => void;
  controls?: string;
  disabled?: boolean;
  /** Small icon actions on the right (kept outside the toggle button). */
  actions?: React.ReactNode;
  icon?: React.ReactNode;
  className?: string;
  "data-section"?: string;
}

/** Full-width rounded grey bar: label, muted count, chevron; click toggles collapse. */
export function SectionHeader({
  label,
  count,
  open,
  onToggle,
  controls,
  disabled,
  actions,
  icon,
  className,
  ...rest
}: SectionHeaderProps): React.JSX.Element {
  return (
    <div
      data-slot="panel-section-header"
      data-section={rest["data-section"]}
      className={cn(
        "group/sect flex h-8 shrink-0 items-center gap-1 rounded-lg pr-1 transition-colors",
        "in-[.ton-panel-home]:h-7 in-[.ton-panel-home]:rounded-md in-[.ton-panel-home]:[--secondary:var(--section)]",
        SECTION_BAR_INTERACTIVE,
        disabled && "hover:bg-secondary",
        className,
      )}
    >
      <Pressable
        type="button"
        aria-expanded={open}
        aria-controls={controls}
        disabled={disabled}
        onClick={onToggle}
        className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-lg pl-2.5 text-left text-label font-medium text-foreground disabled:opacity-100 in-[.ton-panel-home]:pl-2 in-[.ton-panel-home]:text-caption"
      >
        {icon}
        <span className="truncate">{label}</span>
        {count === null ? (
          <Skeleton className="h-3 w-4 rounded-[3px]" />
        ) : count !== undefined ? (
          <span className="min-w-[1.5ch] text-caption text-muted-foreground-2 in-[.ton-panel-home]:min-w-0 in-[.ton-panel-home]:font-normal tabular-nums">
            {count}
          </span>
        ) : null}
        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-3.5 shrink-0 text-muted-foreground-2 transition-transform duration-150 motion-reduce:transition-none in-[.ton-panel-home]:size-3",
            !open && "-rotate-90 in-[.ton-panel-home]:duration-120",
          )}
        />
      </Pressable>
      {actions && <div className="flex shrink-0 items-center gap-0.5">{actions}</div>}
    </div>
  );
}

export function CollapsibleGroup({
  id,
  open,
  children,
  className,
  innerClassName,
}: {
  id?: string;
  open: boolean;
  children: React.ReactNode;
  className?: string;
  innerClassName?: string;
}): React.JSX.Element {
  return (
    <div
      id={id}
      data-slot="collapsible-group"
      data-open={open ? "true" : undefined}
      aria-hidden={!open || undefined}
      inert={!open || undefined}
      className={cn(
        "ton-collapse-grid min-w-0",
        open ? "motion-safe:in-[.ton-panel-home]:duration-150!" : "motion-safe:in-[.ton-panel-home]:duration-120!",
        className,
      )}
    >
      <div className={cn("min-h-0 overflow-hidden", innerClassName)}>{children}</div>
    </div>
  );
}
