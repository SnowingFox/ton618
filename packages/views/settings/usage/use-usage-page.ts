import * as React from "react";
import { useCloudConfig, useModels, useUsageSummary, type UsageSummarySource } from "@ton618/core";
import { useNavigation } from "../../navigation";
import { rangeInAddress, usageAddress, type UsagePage } from "./usage-address";
import { rangeBounds } from "./usage-range-control";
import { localTimeZone } from "./usage-summary-model";
import type { UsageRangeState } from "./usage-model";

/** The range that stands in the address. Choosing another one replaces the address, so Back leaves the page. */
export function useUsageRange(at: { tab?: "models" | "sandboxes"; page?: UsagePage }): [UsageRangeState, (range: UsageRangeState) => void] {
  const nav = useNavigation();
  const search = nav.searchParams.toString();
  const range = React.useMemo(() => rangeInAddress(new URLSearchParams(search)), [search]);
  return [range, (next) => nav.replace(usageAddress({ range: next, ...at }))];
}

/** Spend, allowances and the workspace's Cloud time. Both tabs ask for the same, so it is one answer. */
export function useRangeSummary(range: UsageRangeState, source: UsageSummarySource = "all") {
  const bounds = React.useMemo(() => rangeBounds(range), [range]);
  return useUsageSummary({ ...bounds, source, tz: localTimeZone() });
}

/** Whether there is a Cloud here for this person. Undefined: not known yet. */
export function useCloudHere(): boolean | undefined {
  const config = useCloudConfig();
  return config.data ? config.data.enabled === true : config.isError ? false : undefined;
}

/** The names of models, by the keys that usage is counted under. */
export function useModelNames(): (key: string, otherwise?: string) => string {
  const models = useModels({ staleTime: 5 * 60_000 }).data;
  return React.useMemo(() => {
    const names = new Map<string, string>();
    for (const m of models ?? []) {
      names.set(m.key, m.name);
      if (m.providerModelId) names.set(m.providerModelId, m.name);
    }
    return (key, otherwise) => names.get(key) ?? otherwise ?? key;
  }, [models]);
}
