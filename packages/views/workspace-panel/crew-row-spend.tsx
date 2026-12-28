import type { Thread, ThreadUsageSummary } from "@ton618/core";
import { DurationRoll, formatDuration } from "@ton618/ui";
import { useNow } from "../machines/use-live-ui";
import { formatCompactCost } from "../thread/thread-metrics";
import { crewRowSpend, paidByPlan } from "./crew-activity-model";

/**
 * Meta-line part of a crew row: time worked and cost so far ("· 12m 4s · $3.20"). The time
 * ticks while the thread works; nothing spent yet shows nothing.
 */
export function CrewRowSpend({
  member,
  usage,
  running,
  leadingDot = true,
}: {
  member: Thread;
  usage: ThreadUsageSummary | undefined;
  running: boolean;
  leadingDot?: boolean;
}) {
  const ticking = running && Boolean(usage?.runningSince);
  const now = useNow(1000, ticking);
  const spend = crewRowSpend(usage, running, now, member.totalCostUsd);
  if (spend.workedMs === undefined && spend.costUsd === undefined) return null;
  const estimated = paidByPlan(member.routeId);
  const cost =
    spend.costUsd !== undefined ? `${estimated ? "≈" : ""}${formatCompactCost(spend.costUsd)}` : undefined;
  return (
    <>
      {leadingDot && <span aria-hidden="true" className="text-muted-foreground-3">·</span>}
      <span
        data-slot="crew-spend"
        title={[
          spend.workedMs !== undefined ? `Worked ${formatDuration(spend.workedMs)}` : "",
          cost ? (estimated ? "Estimated API value, paid by your plan" : `Cost ${cost}`) : "",
        ]
          .filter(Boolean)
          .join(" · ")}
        className="inline-flex shrink-0 items-baseline gap-1 whitespace-nowrap tabular-nums"
      >
        {spend.workedMs !== undefined &&
          (ticking ? <DurationRoll ms={spend.workedMs} /> : <span>{formatDuration(spend.workedMs)}</span>)}
        {spend.workedMs !== undefined && cost && (
          <span aria-hidden="true" className="text-muted-foreground-3">·</span>
        )}
        {cost && <span>{cost}</span>}
      </span>
    </>
  );
}
