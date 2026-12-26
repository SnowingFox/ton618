import type * as React from "react";
import { ViewTabs } from "@ton618/ui";
import { DateRangePicker } from "./date-range-picker";
import { RANGE_PRESETS, type UsageRangeState } from "./usage-model";

const SHOWN = RANGE_PRESETS.filter(({ id }) => id === "7d" || id === "30d" || id === "90d");
const IN_CALENDAR = [{ id: "24h", label: "24 hours" }, { id: "1y", label: "1 year" }] as const;

export function UsageRangeControl({ range, onRange }: {
  range: UsageRangeState;
  onRange: (range: UsageRangeState) => void;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 max-w-full items-center gap-1.5">
      <ViewTabs
        label="Range"
        items={SHOWN}
        value={range.range as (typeof SHOWN)[number]["id"]}
        onValueChange={(id) => onRange({ range: id })}
      />
      <DateRangePicker
        active={range.range === "custom"}
        presets={IN_CALENDAR}
        preset={range.range}
        onPreset={(id) => onRange({ range: id })}
        from={range.from}
        to={range.to}
        onApply={({ from, to }) => onRange({ range: "custom", from, to })}
      />
    </div>
  );
}
