import { expect, test } from "bun:test";
import { rangeInAddress, usageAddress, usageTab } from "./usage-address";

const read = (address: string) => {
  const url = new URL(address, "https://x.invalid");
  return { tab: usageTab({ searchParams: url.searchParams, hash: url.hash }), range: rangeInAddress(url.searchParams), path: url.pathname };
};

test("an address says the same when it is read again", () => {
  for (const range of [{ range: "24h" }, { range: "7d" }, { range: "30d" }, { range: "90d" }, { range: "all" }, { range: "custom", from: "2026-11-02", to: "2026-12-01" }] as const) {
    for (const tab of ["models", "sandboxes"] as const) expect(read(usageAddress({ range, tab }))).toEqual({ tab, range, path: "/settings/usage" });
    expect(read(usageAddress({ range, page: "turns" }))).toEqual({ tab: "models", range, path: "/settings/usage/turns" });
  }
  expect(usageAddress({ range: { range: "30d" }, tab: "models" })).toBe("/settings/usage");
  expect(usageAddress({ range: { range: "7d" }, tab: "sandboxes", sandbox: "sbx_1&x" })).toBe("/settings/usage?range=7d&sandbox=sbx_1%26x#sandboxes");
  expect(usageAddress({ range: { range: "30d" }, page: "history", sandbox: "sbx_1" })).toBe("/settings/usage/history?sandbox=sbx_1");
});

test("old addresses lead to the Sandboxes tab, and nonsense to the last 30 days", () => {
  expect(read("/settings/usage#sandboxes").tab).toBe("sandboxes");
  expect(read("/settings/usage?sandbox=sbx_1").tab).toBe("sandboxes");
  for (const search of ["?range=5y", "?range=custom", "?from=2026-02-31&to=2026-03-01", "?from=2026-03-01"]) expect(read(`/settings/usage${search}`).range).toEqual({ range: "30d" });
});
