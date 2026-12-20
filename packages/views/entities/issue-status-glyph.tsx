import * as React from "react";
import type { Issue, IssuePriority, IssueStatus } from "@ton618/core";
import { cn } from "@ton618/ui";

export interface IssueStatusMeta {
  label: string;
  textClass: string;
}

function normalizeStatus(status: IssueStatus | string | undefined): IssueStatus {
  switch (status) {
    case "needs_you":
    case "todo":
    case "in_progress":
    case "in_review":
    case "done":
    case "cancelled":
      return status;
    case "canceled":
      return "cancelled";
    default:
      return "todo";
  }
}

/** Lift open issues with `needsYou` into `"needs_you"` while keeping closed issues closed. */
export function resolveEffectiveIssueStatus(
  issue: Pick<Issue, "status" | "needsYou">,
): IssueStatus {
  const st = normalizeStatus(issue.status);
  if (st === "done" || st === "cancelled") return st;
  if (issue.needsYou || st === "needs_you") return "needs_you";
  return st;
}

export function issueStatusMeta(status: IssueStatus | string): IssueStatusMeta {
  switch (normalizeStatus(status)) {
    case "needs_you":
      return {
        label: "Needs you",
        textClass: "text-destructive",
      };
    case "in_progress":
      return {
        label: "In Progress",
        textClass: "text-warning-fg",
      };
    case "in_review":
      return {
        label: "In Review",
        textClass: "text-success",
      };
    case "done":
      return {
        label: "Done",
        textClass: "text-complete",
      };
    case "cancelled":
      return {
        label: "Cancelled",
        textClass: "text-muted-foreground-3",
      };
    case "todo":
    default:
      return {
        label: "Todo",
        textClass: "text-muted-foreground-2",
      };
  }
}

export interface IssuePriorityMeta {
  priority: IssuePriority;
  label: string;
  bars: number;
}

export function issuePriorityMeta(
  priority: IssuePriority | undefined,
): IssuePriorityMeta {
  switch (priority) {
    case "urgent":
      return { priority: "urgent", label: "Urgent", bars: 4 };
    case "high":
      return { priority: "high", label: "High", bars: 3 };
    case "low":
      return { priority: "low", label: "Low", bars: 1 };
    case "normal":
    default:
      return { priority: "normal", label: "Normal", bars: 2 };
  }
}

/** Four ascending priority bars (Urgent 4 in destructive, High 3, Normal 2, Low 1). */
export function IssuePriorityBars({
  priority,
  className,
}: {
  priority: IssuePriority | undefined;
  className?: string;
}): React.JSX.Element {
  const meta = issuePriorityMeta(priority);
  return (
    <span
      role="img"
      aria-label={`${meta.label} priority`}
      data-slot="issue-priority-bars"
      data-priority={meta.priority}
      className={cn(
        "inline-flex h-3 w-3.5 shrink-0 items-end gap-[1.5px]",
        className,
      )}
    >
      {[0, 1, 2, 3].map((i) => (
        <span
          key={i}
          className={cn(
            "w-[2px] rounded-[1px]",
            i < meta.bars
              ? meta.priority === "urgent"
                ? "bg-destructive"
                : "bg-foreground/70"
              : "bg-border-3",
          )}
          style={{ height: `${(i + 1) * 25}%` }}
        />
      ))}
    </span>
  );
}

/* Multica 14×14 progress-ring SVG constants: CX=7, CY=7, OUTER_R=6, FILL_R=3.5 */
const GLYPH_CX = 7;
const GLYPH_CY = 7;
const GLYPH_OUTER_R = 6;
const GLYPH_FILL_R = 3.5;

/** Clockwise pie wedge from 12 o'clock on the 14×14 grid. */
function pieWedgePath(fraction: number): string {
  const startY = GLYPH_CY - GLYPH_FILL_R;
  const angle = -Math.PI / 2 + fraction * 2 * Math.PI;
  const endX = Number((GLYPH_CX + GLYPH_FILL_R * Math.cos(angle)).toFixed(3));
  const endY = Number((GLYPH_CY + GLYPH_FILL_R * Math.sin(angle)).toFixed(3));
  const largeArc = fraction > 0.5 ? 1 : 0;
  return `M ${GLYPH_CX} ${GLYPH_CY} L ${GLYPH_CX} ${startY} A ${GLYPH_FILL_R} ${GLYPH_FILL_R} 0 ${largeArc} 1 ${endX} ${endY} Z`;
}

const HALF_PIE_PATH = pieWedgePath(0.5);
const THREE_QUARTER_PIE_PATH = pieWedgePath(0.75);

/** Crisp Multica-style 14×14 progress-ring SVG glyph for all issue statuses. */
export function IssueStatusGlyph({
  status,
  size = 14,
  className,
}: {
  status: IssueStatus | string;
  size?: number;
  className?: string;
}): React.JSX.Element {
  const st = normalizeStatus(status);
  const meta = issueStatusMeta(st);
  const common = {
    width: size,
    height: size,
    viewBox: "0 0 14 14",
    fill: "none",
    "aria-hidden": true,
    "data-slot": "issue-status-glyph",
    "data-status": st,
    className: cn("shrink-0", meta.textClass, className),
  } as const;

  switch (st) {
    case "in_progress":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path d={HALF_PIE_PATH} fill="currentColor" />
        </svg>
      );
    case "in_review":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path d={THREE_QUARTER_PIE_PATH} fill="currentColor" />
        </svg>
      );
    case "done":
      return (
        <svg {...common}>
          <circle cx={GLYPH_CX} cy={GLYPH_CY} r="6.5" fill="currentColor" />
          <path
            d="M 4.4 7.2 L 6.2 9 L 9.7 5.3"
            stroke="var(--overlay-fg)"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );
    case "needs_you":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          {/* Multica's "blocked": the ring with a slash — waiting on you, nothing moves. */}
          <path
            d="M 4.53 4.53 L 9.47 9.47"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      );
    case "cancelled":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path
            d="M 4.75 4.75 L 9.25 9.25 M 9.25 4.75 L 4.75 9.25"
            stroke="currentColor"
            strokeWidth="1.45"
            strokeLinecap="round"
          />
        </svg>
      );
    case "todo":
    default:
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
        </svg>
      );
  }
}
