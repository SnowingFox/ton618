import { describe, expect, test } from "bun:test";
import { formatAllowance, formatCost, formatMicrosCompact } from "./usage-summary-model";

describe("formatting", () => {
  test("micros", () => {
    expect(formatMicrosCompact(0)).toBe("$0");
    expect(formatMicrosCompact(16_160_000)).toBe("$16.16");
    expect(formatMicrosCompact(1_234_000_000)).toBe("$1,234");
    expect(formatMicrosCompact(4_000)).toBe("<$0.01");
    expect(formatCost(412.6)).toBe("$412.60");
  });
  test("allowances", () => {
    expect(formatAllowance(3_840_000, "micros")).toBe("$3.84");
    expect([0, 1, 9_999, 10_000].map((n) => formatAllowance(n, "micros"))).toEqual(["$0", "<$0.01", "<$0.01", "$0.01"]);
    expect(formatAllowance(20_000_000, "micros")).toBe("$20");
    expect(formatAllowance(29_328, "minutes")).toBe("29,328");
  });
});
