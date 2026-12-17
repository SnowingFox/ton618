import * as React from "react";
import type { Outcome } from "@ton618/core";
import { DotGridLoader, Skeleton, cn } from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { BudgetRing, OutcomeChart } from "./outcome-chart";
import { OutcomeKindChip } from "./outcome-action-card";
import {
  budgetLeftFraction,
  budgetLevel,
  chartKindFor,
  definitionVersion,
  formatMetricNumber,
  formatPeriodChange,
  formatBudgetSpent,
  formatUsd,
  isTargetMet,
  isTowardTarget,
  metricUnitSuffix,
  outcomeNeedsYou,
  outcomeStatusMeta,
  periodChange,
  readingsInRange,
  type OutcomeRange,
} from "./outcome-model";

export interface OutcomeCardProps {
  outcome: Outcome;
  /** Show the captain avatar (board); hidden inside one captain's panel. */
  showCaptain?: boolean;
  onOpen?: (outcome: Outcome) => void;
  /** Captain is working right now (shows the dot grid beside the status). */
  working?: boolean;
  compact?: boolean;
  /** Date range for the sparkline and the change (board control); default 30 days. */
  range?: OutcomeRange;
  className?: string;
}

/**
 * One outcome at a glance: metric and current value with the weekly change (tinted only when it
 * moves toward the target), a small chart with the dashed target line, and the budget ring with
 * what is left. Flat white card on a hairline; the whole card opens the detail.
 */
export function OutcomeCard({
  outcome,
  showCaptain = true,
  onOpen,
  working = false,
  compact = false,
  range = "30d",
  className,
}: OutcomeCardProps): React.JSX.Element {
  const status = outcomeStatusMeta(outcome.status);
  const needsYou = outcomeNeedsYou(outcome);
  const suffix = metricUnitSuffix(outcome.unit);
  const trackingStart = outcome.approvedAt ? Date.parse(outcome.approvedAt) : null;
  const shownReadings = React.useMemo(
    () => readingsInRange(outcome.readings, range, Date.now(), trackingStart),
    [outcome.readings, range, trackingStart],
  );
  const delta = periodChange(shownReadings, definitionVersion(outcome));
  const change = formatPeriodChange(delta, outcome.unit, range);
  const toward = delta != null && isTowardTarget(delta, outcome.direction);
  const met = isTargetMet(outcome) || outcome.status === "met_monitoring" || outcome.status === "completed";
  const closed = outcome.status === "completed" || outcome.status === "stopped";
  const level = budgetLevel(outcome.budget);
  const scoping = outcome.status === "scoping" || outcome.status === "proposed";

  const content = (
    <>
      <div className="flex items-start gap-3">
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="truncate text-label text-muted-foreground-1" title={outcome.title}>
            {outcome.metric}
          </span>
          <span className="flex min-w-0 items-baseline gap-2">
            {outcome.current != null ? (
              <span className="text-[22px] leading-7 font-medium tracking-[-0.01em] text-foreground tabular-nums">
                {formatMetricNumber(outcome.current)}
                {suffix && (
                  <span className={cn("text-[15px] font-normal text-muted-foreground-1", suffix === "%" ? "" : "ml-1")}>
                    {suffix}
                  </span>
                )}
              </span>
            ) : (
              <span className="flex h-7 items-center gap-1.5 text-label text-muted-foreground-2">
                {scoping && <DotGridLoader size={9} intervalMs={260} label="Measuring" className="text-foreground/55" />}
                {scoping ? "Measuring baseline" : "No readings yet"}
              </span>
            )}
            {change && (
              <span
                data-toward={toward ? "" : undefined}
                className={cn(
                  "shrink-0 truncate text-caption tabular-nums",
                  toward ? "text-[var(--chart-6)]" : "text-muted-foreground-2",
                )}
              >
                {change.arrow} {change.text}
              </span>
            )}
          </span>
        </div>
        <span className="flex shrink-0 items-center gap-2">
          <OutcomeKindChip kind={outcome.kind} className="my-0 pointer-events-none" />
          {showCaptain && outcome.captain && (
            <span className="shrink-0" title={outcome.captain.title}>
              <CaptainAvatar
                avatar={outcome.captain.avatar ?? undefined}
                name={outcome.captain.title}
                seed={outcome.captain.id}
                size={24}
              />
            </span>
          )}
        </span>
      </div>

      <OutcomeChart
        readings={shownReadings}
        target={outcome.target}
        baseline={outcome.baseline}
        unit={outcome.unit}
        direction={outcome.direction}
        kind={chartKindFor(outcome)}
        definitionVersion={definitionVersion(outcome)}
        met={met}
        height={compact ? 56 : 72}
        className={cn(closed && "opacity-70")}
      />

      <div className="-mx-4 -mb-3 mt-0.5 flex min-w-0 items-center gap-2 border-t-[0.5px] border-border-1 px-4 py-2.5 text-caption text-muted-foreground-2 tabular-nums">
        <BudgetRing leftFraction={budgetLeftFraction(outcome.budget)} level={level} />
        <span className="min-w-0 truncate">
          {level === "none" ? (
            outcome.budget.pendingRequest ? (
              <>Budget {formatUsd(outcome.budget.pendingRequest.oneTimeUsd)} requested</>
            ) : (
              <>No budget yet</>
            )
          ) : (
            <span data-slot="outcome-budget-spent" className={cn(level === "out" && "font-medium text-foreground")}>
              {capitalize(formatBudgetSpent(outcome.budget).text)}
            </span>
          )}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-1.5">
          {working && <DotGridLoader size={8} label="Working" className="text-foreground/60" />}
          <span
            data-tone={status.tone}
            className={cn(
              "inline-flex items-center gap-1.5",
              needsYou ? "font-medium text-foreground" : "text-muted-foreground-2",
            )}
          >
            <StatusDot tone={status.tone} needsYou={needsYou} />
            {status.label}
          </span>
        </span>
      </div>
    </>
  );

  const classes = cn(
    "group/outcome flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 pt-3.5 pb-3 text-left",
    onOpen && "cursor-pointer transition-colors duration-150 hover:bg-card-hover focus-visible:ring-2 focus-visible:ring-ring/25 outline-none",
    className,
  );

  if (onOpen) {
    return (
      <button
        type="button"
        data-slot="outcome-card"
        data-outcome={outcome.code}
        data-status={outcome.status}
        onClick={() => onOpen(outcome)}
        className={classes}
      >
        {content}
      </button>
    );
  }
  return (
    <div data-slot="outcome-card" data-outcome={outcome.code} data-status={outcome.status} className={classes}>
      {content}
    </div>
  );
}

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export function StatusDot({
  tone,
  needsYou = false,
  className,
}: {
  tone: "neutral" | "active" | "attention" | "done" | "muted";
  needsYou?: boolean;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "size-1.5 shrink-0 rounded-full",
        needsYou
          ? "bg-foreground"
          : tone === "active"
            ? "bg-foreground/70"
            : tone === "done"
              ? "bg-[var(--chart-6)]"
              : tone === "attention"
                ? "bg-warning-fg"
                : tone === "muted"
                  ? "bg-muted-foreground-3/60"
                  : "bg-muted-foreground-3",
        className,
      )}
    />
  );
}

/** Card skeleton with the same footprint (header, chart, footer). */
export function OutcomeCardSkeleton({ compact = false }: { compact?: boolean }): React.JSX.Element {
  return (
    <div
      aria-hidden="true"
      data-slot="outcome-card-skeleton"
      className="flex flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 pt-3.5 pb-3"
    >
      <div className="flex flex-col gap-1">
        <Skeleton className="h-[18px] w-32 rounded-[3px]" />
        <Skeleton className="h-7 w-24 rounded-[3px]" />
      </div>
      <div className="flex flex-col gap-1.5">
        <Skeleton className="w-full rounded-md" style={{ height: compact ? 56 : 72 }} />
        <span className="h-2.5" />
      </div>
      <div className="-mx-4 -mb-3 mt-0.5 flex items-center gap-2 border-t-[0.5px] border-border-1 px-4 py-2.5">
        <Skeleton className="size-3.5 rounded-full" />
        <Skeleton className="h-4 w-28 rounded-[3px]" />
      </div>
    </div>
  );
}
