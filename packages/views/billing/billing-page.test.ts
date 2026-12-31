import { describe, expect, test } from "bun:test";
import { BILLING_PLANS, type BillingAccount, type PlanLimits } from "@ton618/core";
import { allowanceRows, type AllowanceRow } from "./plan-allowances-model";
import { capFromText, capText } from "./spending-caps";

const lite = BILLING_PLANS.find((plan) => plan.id === "lite")!;
const account = {
  plan: lite, planId: "lite", periodEnd: "2027-01-01T00:00:00Z", modelMicrosUsed: 2_500_000, modelMicrosIncluded: 10_000_000,
  machineMinutesUsed: 1200, machineMinutesIncluded: 12_000, billingEnforced: true, balanceMicros: -1_250_000,
} as BillingAccount;
const limits: PlanLimits = {
  enforced: true, planId: "lite", memoryMb: { used: 8192, limit: 16_384 }, largestSize: { vcpu: 4, memoryGb: 16 },
  driveBytes: { used: 3.2 * 1024 ** 3, limit: 10 * 1024 ** 3 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 2, automationMinutes: 15,
};

const texts = (rows: AllowanceRow[]) => rows.map((row) => [row.key, row.value, row.note]);

describe("Plan & allowances", () => {
  test("minutes, credits, balance, memory and files, each with its own cap", () => {
    const rows = allowanceRows(account, limits);
    expect(texts(rows)).toEqual([
      ["machine_minutes", "10,800 min left", "1,200 of 12,000 min used"],
      ["model_credits", "$7.50 left", "$2.50 of $10.00 used"],
      ["balance", "-$1.25", undefined],
      ["memory", "8 / 16 GB", "Up to 4 vCPU, 16 GB · 60 rpm"],
      ["drive", "3.2 / 10 GB", "Used"],
    ]);
    expect(rows.find((row) => row.key === "memory")!.share).toBe(0.5);
    const beside = (waiting: number) => allowanceRows(account, { ...limits, waiting }).find((row) => row.key === "memory")!.aside;
    expect([beside(2), beside(0)]).toEqual(["2 waiting · Plan cap 16 GB", "Plan cap 16 GB"]);
    // A little is not nothing.
    const small = { ...limits, driveBytes: { used: 40 * 1024 ** 2, limit: limits.driveBytes.limit } };
    expect(allowanceRows(account, small).find((row) => row.key === "drive")!.value).toBe("40 MB / 10 GB");
  });

  test("one without Official has no credits", () => {
    expect(allowanceRows({ ...account, officialRoutes: false }, limits).map((row) => row.key)).toEqual(["machine_minutes", "balance", "memory", "drive"]);
  });

  test("a server without limits says only what was used (TON-630)", () => {
    const free: PlanLimits = { ...limits, enforced: false, snapshotBytes: { used: 5 * 1024 ** 3, limit: 0 } };
    const open = { ...account, billingEnforced: false, balanceMicros: 0, periodStart: "2026-12-01T12:00:00Z" };
    const rows = allowanceRows(open, free);
    expect(rows.map((row) => [row.key, row.value])).toEqual([
      ["machine_minutes", "1,200 min"], ["model_credits", "$2.50"], ["memory", "8 GB"], ["drive", "3.2 GB"], ["snapshots", "5 GB"],
    ]);
    expect(rows.some((row) => row.share !== undefined || /left|of \d/.test(`${row.value} ${row.note}`))).toBe(false);
    expect(allowanceRows(open, { ...free, snapshotSizeUnknown: true }).map((row) => row.key)).not.toContain("snapshots");
    // Where credits can be bought the balance has its row, also at zero.
    expect(allowanceRows({ ...open, checkout: "stripe" }, free).map((row) => row.key)).toContain("balance");
    expect(allowanceRows({ ...open, balanceMicros: 5_000_000 }, free).map((row) => row.key)).toContain("balance");
  });

  test("a size that the provider doesn't say is no size", () => {
    const stored: PlanLimits = { ...limits, snapshotBytes: { used: 0, limit: 5 * 1024 ** 3 } };
    expect(allowanceRows(account, stored).map((row) => row.key)).toContain("snapshots");
    expect(allowanceRows(account, { ...stored, snapshotSizeUnknown: true }).map((row) => row.key)).not.toContain("snapshots");
  });
});

test("an empty limit is no limit, and a word is refused", () => {
  expect(capFromText("  ")).toBeNull();
  expect(capFromText("$50")).toBe(50_000_000);
  expect(() => capFromText("much")).toThrow();
  // Saved at once, so nothing that reads differently elsewhere is guessed.
  for (const unclear of ["12,50", "7,5", "1.000", "1.000,50"]) expect(() => capFromText(unclear)).toThrow("Enter an amount in dollars");
  expect([capFromText("1,000"), capFromText("12.50")]).toEqual([1_000_000_000, 12_500_000]);
  expect([capText(null), capText(0), capText(50_000_000)]).toEqual(["No limit", "$0.00", "$50"]);
});
