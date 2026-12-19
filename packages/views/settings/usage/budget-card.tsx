import * as React from "react";
import { Pencil } from "lucide-react";
import { useUsage } from "@ton618/core";
import { Button, Input, Skeleton, cn, fieldFocusWithin } from "@ton618/ui";
import { useMonthlyBudget } from "./budget-store";
import { budgetStatus, formatUsd, monthBounds, parseBudgetInput } from "./usage-model";
import { UsageCard } from "./usage-sections";

/** Calendar-month spend against a user-set budget (stored locally). */
export function BudgetCard({ harness }: { harness: string }): React.JSX.Element {
  const [budget, setBudget] = useMonthlyBudget();
  const [editing, setEditing] = React.useState(false);
  const [draft, setDraft] = React.useState("");

  // Stable for the session: month bounds only change at midnight on the 1st.
  const month = React.useMemo(() => monthBounds(new Date()), []);
  const monthQuery = useUsage({
    range: "custom",
    from: month.from,
    to: month.to,
    harness: harness === "all" ? "all" : (harness as never),
    limit: 1,
  });
  const spent = monthQuery.data?.totals.totalCostUsd ?? 0;
  const status = React.useMemo(
    () => budgetStatus(spent, budget ?? 0, new Date()),
    [budget, spent],
  );

  const startEdit = () => {
    setDraft(budget ? String(budget) : "");
    setEditing(true);
  };
  const commit = () => {
    setBudget(parseBudgetInput(draft));
    setEditing(false);
  };

  const meterTone =
    status.level === "over"
      ? "bg-destructive/80"
      : status.level === "warn"
        ? "bg-foreground"
        : "bg-foreground/70";

  return (
    <UsageCard
      title="Monthly budget"
      aside={
        !editing && (
          <Button variant="ghost"
            type="button"
            onClick={startEdit}
            className="inline-flex cursor-pointer items-center gap-1 text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <Pencil className="size-3" />
            {budget ? "Edit" : "Set budget"}
          </Button>
        )
      }
    >
      {editing ? (
        <form
          className="flex items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            commit();
          }}
        >
          <div className={cn("flex h-[var(--h-control-base)] flex-1 items-center rounded-md border-[0.5px] border-input bg-field-bg pl-2.5", fieldFocusWithin)}>
            <span className="text-caption text-muted-foreground-2">$</span>
            <Input
              autoFocus
              inputMode="decimal"
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") setEditing(false);
              }}
              placeholder="200"
              className="h-full border-0 bg-transparent pl-1 tabular-nums focus-visible:ring-0"
            />
            <span className="pr-2.5 text-micro text-muted-foreground-3">/ month</span>
          </div>
          {budget && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => {
                setBudget(null);
                setEditing(false);
              }}
            >
              Clear
            </Button>
          )}
          <Button variant="plate" type="submit" size="sm">
            Save
          </Button>
        </form>
      ) : (
        <div className="flex flex-col gap-2.5">
          <div className="flex items-baseline gap-1.5 tabular-nums">
            {monthQuery.isLoading ? (
              <Skeleton className="h-6 w-20" />
            ) : (
              <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
                {formatUsd(spent)}
              </span>
            )}
            <span className="text-caption text-muted-foreground-2">
              {budget ? `of ${formatUsd(budget)} spent in ${month.label}` : `spent in ${month.label}`}
            </span>
            {budget && (
              <span
                className={cn(
                  "ml-auto text-caption tabular-nums",
                  status.level === "over" ? "text-destructive" : "text-muted-foreground-1",
                )}
              >
                {Math.round(status.percent)}%
              </span>
            )}
          </div>
          <div className="h-1.5 w-full overflow-hidden rounded-full bg-secondary">
            <div
              className={cn("h-full rounded-full transition-[width] duration-700 ease-out", budget ? meterTone : "bg-transparent")}
              style={{ width: `${budget ? Math.min(100, status.percent) : 0}%` }}
            />
          </div>
          <span className="text-micro text-muted-foreground-2 tabular-nums">
            {budget
              ? status.level === "over"
                ? `Over budget by ${formatUsd(spent - budget)}`
                : `${formatUsd(status.remaining)} left · on pace for ${formatUsd(status.projected)}`
              : `On pace for ${formatUsd(status.projected)} this month. Set a budget to track it.`}
          </span>
        </div>
      )}
    </UsageCard>
  );
}
