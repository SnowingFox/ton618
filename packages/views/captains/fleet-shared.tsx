import * as React from "react";
import type { ThreadStatus } from "@ton618/core";
import { DotGridLoader, cn } from "@ton618/ui";
import { getThreadStatusMeta } from "../common/format";

export type FleetBucket = "working" | "waiting" | "attention" | "idle";

export function fleetBucketOf(status: ThreadStatus): FleetBucket {
  switch (status) {
    case "running":
      return "working";
    case "awaiting_approval":
    case "awaiting_plan":
    case "awaiting_question":
      return "waiting";
    case "error":
      return "attention";
    default:
      return "idle";
  }
}

export function needsAttention(status: ThreadStatus): boolean {
  return (
    status === "awaiting_approval" ||
    status === "awaiting_plan" ||
    status === "awaiting_question" ||
    status === "error"
  );
}

/** Status glyph: dot-grid loader while working, solid ink when it needs you. */
export function FleetStatusGlyph({
  status,
  size = 10,
  className,
}: {
  status: ThreadStatus;
  size?: number;
  className?: string;
}): React.JSX.Element {
  const meta = getThreadStatusMeta(status);
  if (meta.tone === "working") {
    return (
      <DotGridLoader
        size={size}
        label="Working"
        className={cn("text-foreground/75", className)}
      />
    );
  }
  return (
    <span
      title={meta.label}
      className={cn("grid shrink-0 place-items-center", className)}
      style={{ width: size, height: size }}
    >
      <span
        className={cn(
          "rounded-full",
          meta.dotClass,
          meta.tone === "needs-you" && "ring-2 ring-foreground/15",
        )}
        style={{ width: Math.max(6, size * 0.6), height: Math.max(6, size * 0.6) }}
      />
    </span>
  );
}

/** Collapse markdown-ish previews ("## Fleet", "**bold**", `code`) into plain text. */
export function plainPreview(text: string | undefined | null): string {
  if (!text) return "";
  return text
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/`([^`]*)`/g, "$1")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^\s{0,3}(#{1,6}|>|[-*+]|\d+\.)\s+/gm, "")
    .replace(/(\*\*|__|\*|_|~~)(.*?)\1/g, "$2")
    .replace(/#{1,6}\s+/g, "")
    .replace(/\|/g, " ")
    .replace(/(^|\s)[-=_*]{3,}(?=\s|$)/g, " ")
    // Server previews are byte-truncated; drop replacement chars from split runes.
    .replace(/\uFFFD/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

/** Compact stat tile used by the fleet overview and the crew panel. */
export function FleetStat({
  label,
  value,
  icon,
  emphasis = false,
  onClick,
  active = false,
  compact = false,
}: {
  label: string;
  value: number;
  icon?: React.ReactNode;
  emphasis?: boolean;
  onClick?: () => void;
  active?: boolean;
  compact?: boolean;
}): React.JSX.Element {
  const Comp = onClick ? "button" : "div";
  if (compact) {
    return (
      <div className="flex min-w-0 flex-col items-center gap-0.5 px-1 py-1.5">
        <span
          className={cn(
            "text-label leading-5 font-medium tabular-nums",
            emphasis && value > 0 ? "text-foreground" : "text-foreground/75",
          )}
        >
          {value}
        </span>
        <span className="w-full truncate text-center text-[10px] leading-3 text-muted-foreground-2">
          {label}
        </span>
      </div>
    );
  }
  return (
    <Comp
      type={onClick ? "button" : undefined}
      onClick={onClick}
      className={cn(
        "flex min-w-0 flex-col gap-1 rounded-[var(--radius-card)] border-[0.5px] bg-card px-4 py-3 text-left shadow-card transition-colors",
        active
          ? "border-border-3 ring-1 ring-border-3"
          : "border-card-hairline",
        onClick && "cursor-pointer hover:bg-card-hover",
      )}
    >
      <span className="flex items-center gap-1.5 text-micro text-muted-foreground-2">
        {icon}
        <span className="truncate">{label}</span>
      </span>
      <span
        className={cn(
          "text-title-lg leading-6 font-medium tracking-[-0.01em] tabular-nums",
          emphasis && value > 0 ? "text-foreground" : "text-foreground/80",
        )}
      >
        {value}
      </span>
    </Comp>
  );
}
