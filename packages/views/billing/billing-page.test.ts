import { describe, expect, test } from "bun:test";
import { BILLING_PLANS, type BillingAccount, type PlanLimits } from "@ton618/core";
import { planUseRows } from "./plan-use";
import { capFromText, capText } from "./spending-caps";

const lite = BILLING_PLANS.find((plan) => plan.id === "lite")!;
const account = {
  plan: lite, planId: "lite", periodEnd: "2027-01-01T00:00:00Z", modelMicrosUsed: 2_500_000, modelMicrosIncluded: 10_000_000,
  machineMinutesUsed: 1200, machineMinutesIncluded: 12_000,
} as BillingAccount;
const limits: PlanLimits = {
  enforced: true, planId: "lite", memoryMb: { used: 8192, limit: 16_384 }, largestSize: { vcpu: 4, memoryGb: 16 },
  driveBytes: { used: 3.2 * 1024 ** 3, limit: 10 * 1024 ** 3 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 2, automationMinutes: 15,
};

describe("what is used of the plan", () => {
  test("credits, minutes, memory and files, each with its own limit", () => {
    expect(planUseRows(account, limits, true).map((row) => [row.key, row.text])).toEqual([
      ["credits", "$2.50 of $10"], ["minutes", "1,200 of 12,000"], ["memory", "8 GB of 16 GB"], ["drive", "3.2 GB of 10 GB"],
    ]);
    expect(planUseRows(account, limits, true).find((row) => row.key === "memory")?.note).toBe("2 waiting");
  });

  test("a server that doesn't bill has no limits, and one without Official has no credits", () => {
    expect(planUseRows(account, { ...limits, enforced: false }, true).map((row) => row.key)).toEqual(["credits", "minutes"]);
    expect(planUseRows(account, undefined, false).map((row) => row.key)).toEqual(["minutes"]);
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
