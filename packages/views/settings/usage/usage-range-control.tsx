import type * as React from "react";
import { ViewTabs } from "@ton618/ui";
import { DateRangePicker } from "./date-range-picker";
import { RANGE_PRESETS, localDayBounds, type UsageRangeState } from "./usage-model";

const DAY_MS = 86_400_000;

/** The range as whole hours. The server answers at most 400 days, so "All" is the last 399. */
export function rangeBounds(state: UsageRangeState, at = new Date()): { from: string; to: string } {
  const now = new Date(at);
  now.setMinutes(0, 0, 0);
  const custom = state.range === "custom" && state.from && state.to ? localDayBounds(state.from, state.to) : undefined;
  const to = custom?.to ?? new Date(now.getTime() + 3_600_000).toISOString();
  const days = { "24h": 1, "7d": 7, "30d": 30, "90d": 90, all: 399, custom: 30 }[state.range];
  const from = custom?.from ?? new Date(Date.parse(to) - days * DAY_MS).toISOString();
  const first = Date.parse(to) - 399 * DAY_MS;
  return { from: Date.parse(from) < first ? new Date(first).toISOString() : from, to };
}

export function UsageRangeControl({ label, range, onRange }: {
  label: string;
  range: UsageRangeState;
  onRange: (range: UsageRangeState) => void;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 max-w-full items-center gap-1.5">
      <ViewTabs
        label={label}
        items={RANGE_PRESETS}
        value={range.range === "custom" ? ("custom" as const) : range.range}
        onValueChange={(id) => {
          if (id !== "custom") onRange({ range: id });
        }}
      />
      <DateRangePicker
        active={range.range === "custom"}
        from={range.from}
        to={range.to}
        onApply={({ from, to }) => onRange({ range: "custom", from, to })}
      />
    </div>
  );
}
