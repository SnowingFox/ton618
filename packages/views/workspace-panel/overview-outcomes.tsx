import * as React from "react";
import { Gauge, Target } from "lucide-react";
import type { Outcome } from "@ton618/core";
import { Pressable, Skeleton, Tooltip, TooltipContent, TooltipTrigger } from "@ton618/ui";
import { formatMetricValue, outcomeNeedsYou, outcomeStatusMeta } from "../outcomes/outcome-model";
import { approvedBudget, overviewMetric, overviewTrend, planProgress } from "./overview-outcome-model";
import { OverviewOpenAction, OverviewSection } from "./overview-section";

const ROW = "flex h-11 w-full min-w-0 items-center gap-2 rounded-md px-2 text-left hover:bg-secondary/60 focus-visible:ring-inset";
const ICON = "mb-[18px] size-4 shrink-0 text-muted-foreground-2";
const META = "truncate text-caption text-muted-foreground-2 tabular-nums";

function LoadingRow() {
  return (
    <div className={ROW} aria-hidden>
      <Skeleton className="size-4 rounded-full" />
      <div className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3 w-3/4" />
        <Skeleton className="h-3 w-1/2" />
      </div>
      <Skeleton className="h-5 w-16" />
    </div>
  );
}

function GoalRow({ outcome, onOpen }: { outcome: Outcome; onOpen: () => void }) {
  const trend = React.useMemo(() => overviewTrend(outcome.readings, outcome.target), [outcome.readings, outcome.target]);
  const [hover, setHover] = React.useState<number | null>(null);
  const last = trend?.points.at(-1);
  const sample = hover == null ? last : trend?.points[hover] ?? last;
  const plan = planProgress(outcome.tasks);
  const status = outcomeStatusMeta(outcome.status).label;
  const title = outcome.title || outcome.metric;
  return (
    <>
      <Tooltip>
        <TooltipTrigger
          render={<Pressable type="button" data-outcome={outcome.code} onClick={onOpen} className={ROW} />}
        >
          <Target aria-hidden className={ICON} />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="truncate text-label text-foreground">{title}</span>
            <span className={META}>
              <span className="text-muted-foreground-1">{overviewMetric(outcome)}</span> · {status}
              {plan && <span data-slot="outcome-plan-progress"> · {plan.done}/{plan.total} plan</span>}
              {plan?.needsYou ? ` · ${plan.needsYou} needs you` : outcomeNeedsYou(outcome) && " · Needs you"}
            </span>
          </span>
          {trend && last && (
            <svg
              data-slot="outcome-trend"
              width="64" height="20" viewBox="0 0 64 20" fill="none"
              className="shrink-0 text-muted-foreground-1"
              aria-hidden
              onPointerLeave={() => setHover(null)}
              onPointerMove={(event) => {
                const x = event.clientX - event.currentTarget.getBoundingClientRect().left;
                setHover(trend.points.reduce((best, point, i) =>
                  Math.abs(point.x - x) <= Math.abs(trend.points[best]!.x - x) ? i : best, 0));
              }}
            >
              {trend.targetY != null && (
                <line x1="0" x2="64" y1={trend.targetY} y2={trend.targetY} stroke="currentColor" strokeDasharray="2 3" opacity="0.7" />
              )}
              {trend.points.length > 1 && (
                <polyline stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" points={trend.points.map(({ x, y }) => `${x},${y}`).join(" ")} />
              )}
              {hover != null && sample && <line x1={sample.x} x2={sample.x} y1="0" y2="20" stroke="currentColor" />}
              <circle cx={last.x} cy={last.y} r="2" className="fill-foreground" />
            </svg>
          )}
        </TooltipTrigger>
        <TooltipContent className="flex-col items-start">
          <span>{title}</span>
          <span>{outcome.metric} · {overviewMetric(outcome)} · {status}</span>
          {sample && <span>{formatMetricValue(sample.value, outcome.unit)} · {new Date(sample.time).toLocaleString()}</span>}
        </TooltipContent>
      </Tooltip>
      {trend && (
        <table className="sr-only">
          <caption>{title} · {outcome.metric}</caption>
          <thead><tr><th>Measured</th><th>Value</th></tr></thead>
          <tbody>{trend.points.map((point) => (
            <tr key={point.id}><td>{new Date(point.time).toLocaleString()}</td><td>{formatMetricValue(point.value, outcome.unit)}</td></tr>
          ))}</tbody>
        </table>
      )}
    </>
  );
}

export function OutcomesOverviewList({ outcomes, isLoading = false, onOpen }: {
  outcomes: readonly Outcome[];
  isLoading?: boolean;
  onOpen: (ref?: string) => void;
}) {
  const budgets = outcomes.flatMap((outcome) => {
    const budget = approvedBudget(outcome.budget);
    return budget ? [{ outcome, budget }] : [];
  });
  return (
    <>
      <OverviewSection
        data-slot="outcomes-overview"
        label="Outcomes"
        count={isLoading ? null : outcomes.length}
        actions={<OverviewOpenAction label="Open all outcomes" onOpen={() => onOpen()} />}
      >
        {isLoading ? <LoadingRow /> : outcomes.map((outcome) => (
          <GoalRow key={outcome.id} outcome={outcome} onOpen={() => onOpen(outcome.code || outcome.id)} />
        ))}
      </OverviewSection>
      <OverviewSection
        data-slot="overview-limits"
        label="Limits"
        empty={!isLoading && budgets.length === 0}
        actions={<OverviewOpenAction label="Open outcome budgets" onOpen={() => onOpen()} />}
      >
        {isLoading ? <LoadingRow /> : budgets.map(({ outcome, budget }) => (
          <Pressable key={outcome.id} type="button" className={ROW} onClick={() => onOpen(outcome.code || outcome.id)}>
            <Gauge aria-hidden className={ICON} />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-label">Budget{outcomes.length > 1 && ` · ${outcome.title || outcome.metric}`}</span>
              <span className={META}>
                <span className="text-muted-foreground-1">{budget.spend}</span> · {budget.refill}
              </span>
            </span>
            <span aria-hidden className="h-1.5 w-16 shrink-0 overflow-hidden rounded-full bg-secondary">
              <span data-slot="budget-spent" className="block h-full rounded-full bg-muted-foreground-1" style={{ width: `${100 * budget.fraction}%` }} />
            </span>
          </Pressable>
        ))}
      </OverviewSection>
    </>
  );
}
