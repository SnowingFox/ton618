import * as React from "react";
import { Pencil } from "lucide-react";
import { useUsage } from "@ton618/core";
import { Button, Input } from "@ton618/ui";
import { useMonthlyBudget } from "./budget-store";
import { budgetStatus, monthBounds, parseBudgetInput } from "./usage-model";
import { DetailLines } from "./usage-overview-parts";
import { formatCost } from "./usage-summary-model";

/** What this calendar month cost, and the budget that the person set for it (kept on this device). */
export function MonthlyBudget(): React.JSX.Element {
  const [budget, setBudget] = useMonthlyBudget();
  const [draft, setDraft] = React.useState<string | null>(null);
  const month = React.useMemo(() => monthBounds(new Date()), []);
  const spent = useUsage({ range: "custom", from: month.from, to: month.to, harness: "all", limit: 1 }).data?.totals.totalCostUsd;
  const status = budgetStatus(spent ?? 0, budget ?? 0, new Date());
  const over = budget !== null && status.level === "over";
  const save = (value: number | null) => {
    setBudget(value);
    setDraft(null);
  };
  return (
    <section aria-label="Budget" className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
      <DetailLines
        lines={[
          [month.label, spent === undefined ? "—" : <span className={over ? "text-destructive" : undefined}>{budget ? `${formatCost(spent)} of ${formatCost(budget)}` : formatCost(spent)}</span>],
          spent !== undefined && ["On pace for", formatCost(status.projected)],
        ]}
      />
      {draft === null ? (
        <Button type="button" variant="ghost" size="xs" onClick={() => setDraft(budget ? String(budget) : "")} className="-ml-2 w-fit text-muted-foreground-1">
          <Pencil className="size-3" /> {budget ? "Edit budget" : "Set budget"}
        </Button>
      ) : (
        <form
          className="flex items-center gap-1.5"
          onSubmit={(e) => {
            e.preventDefault();
            save(parseBudgetInput(draft));
          }}
        >
          <Input
            autoFocus
            inputMode="decimal"
            aria-label="Budget in USD a month"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Escape") return;
              e.stopPropagation(); // only the field closes
              setDraft(null);
            }}
            placeholder="200 USD"
            className="min-w-0 flex-1 tabular-nums"
          />
          {budget !== null && <Button type="button" variant="ghost" size="sm" onClick={() => save(null)}>Clear</Button>}
          <Button variant="plate" type="submit" size="sm">Save</Button>
        </form>
      )}
    </section>
  );
}
