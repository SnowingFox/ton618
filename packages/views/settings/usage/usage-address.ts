import { customRange, parseLocalISODate, type UsageRangeState } from "./usage-model";

/** The addresses of the Usage page. The range stands in them, so both tabs and the pages behind them share one. */
export const USAGE_PATH = "/settings/usage";
export type UsageTab = "models" | "sandboxes";
export type UsagePage = "turns" | "history";

const IN_ADDRESS = ["24h", "7d", "90d", "1y"] as const;

/** `#sandboxes` and `?sandbox=` are in messages and bookmarks from before there were tabs. */
export function usageTab({ searchParams, hash }: { searchParams: URLSearchParams; hash: string }): UsageTab {
  return hash === "#sandboxes" || searchParams.has("sandbox") ? "sandboxes" : "models";
}

export function rangeInAddress(params: URLSearchParams): UsageRangeState {
  const from = params.get("from") ?? undefined, to = params.get("to") ?? undefined;
  if (from && to && parseLocalISODate(from) && parseLocalISODate(to)) return customRange(from, to);
  return { range: IN_ADDRESS.find((id) => id === params.get("range")) ?? "30d" };
}

export function usageAddress({ range, tab, page, sandbox }: { range: UsageRangeState; tab?: UsageTab; page?: UsagePage; sandbox?: string }): string {
  const params = new URLSearchParams();
  if (range.range === "custom" && range.from && range.to) {
    params.set("from", range.from);
    params.set("to", range.to);
  } else if (range.range !== "30d" && range.range !== "custom") params.set("range", range.range);
  if (sandbox) params.set("sandbox", sandbox);
  const search = params.toString();
  return `${USAGE_PATH}${page ? `/${page}` : ""}${search && `?${search}`}${!page && tab === "sandboxes" ? "#sandboxes" : ""}`;
}

/** Where the way back from a page behind a tab leads: its tab, with the same range. */
export function usageParent(pathname: string, params: URLSearchParams): string {
  return usageAddress({ range: rangeInAddress(params), tab: pathname.replace(/\/+$/, "").endsWith("/history") ? "sandboxes" : "models" });
}
