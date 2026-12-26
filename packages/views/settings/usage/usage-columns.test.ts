import { expect, test } from "bun:test";
import { usageColumns } from "./usage-columns";

const days = (n: number) => Array.from({ length: n }, (_, i) => ({ day: `2026-${String(1 + Math.floor(i / 28)).padStart(2, "0")}-${String(1 + (i % 28)).padStart(2, "0")}`, value: i }));

test("a day has its own column until there are too many, and no day is lost", () => {
  expect(usageColumns([], 90)).toEqual([]);
  expect(usageColumns(days(90), 90).length).toBe(90);
  for (const n of [91, 200, 336]) {
    const columns = usageColumns(days(n), 90);
    expect(columns.length).toBeLessThanOrEqual(90);
    expect(columns.reduce((sum, c) => sum + c.value, 0)).toBe((n * (n - 1)) / 2);
    expect([columns[0]!.from, columns.at(-1)!.to]).toEqual([0, n]);
    expect(columns.at(-1)!.to - columns.at(-1)!.from).toBe(columns[1]!.to - columns[1]!.from); // the short one is the oldest
  }
});
