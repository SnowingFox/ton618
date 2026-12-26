import { expect, test } from "bun:test";
import type { BillingAccount, UsageAllowanceCard, UsageSummary } from "@ton618/core";
import { creditsLeft } from "./credits-left";

const resetsAt = "2097-01-01T00:00:00Z";
const account = (over: Partial<BillingAccount> = {}) => ({ billingEnforced: true, officialRoutes: true, ...over }) as BillingAccount;
const free = (left: number) => ({ modelFree: { micros: 1_000_000, left, resetsAt } });
const summary = (over: Partial<UsageAllowanceCard> = {}) => ({ allowances: [{ key: "credits", unit: "micros", label: "", remaining: 0, total: 0, fractionLeft: 0, resetsAt, runsOutFirst: false, ...over }] }) as unknown as UsageSummary;
const funded = (remaining: number) => summary({ remaining, total: 120e6, fractionLeft: remaining / 120e6, includedRemaining: remaining - 20e6, balanceMicros: 20e6 });

test("credits of the plan and the balance", () => {
  expect(creditsLeft(account(), funded(87.4e6))).toEqual({ label: "Credits left", value: "$87.40", low: false, lines: [["Plan", "$67.40 of $100, again Jan 1"], ["Balance", "$20"]] });
});

test("nothing is yellow while more than a tenth is left", () => {
  expect([12.1e6, 12e6, 1e6].map((left) => creditsLeft(account(), funded(left))?.low)).toEqual([false, true, true]);
  expect([101_000, 100_000].map((left) => creditsLeft(account(free(left)), summary())?.low)).toEqual([false, true]);
});

test("without credits the free models are what is left, and with some they stand behind them", () => {
  expect(creditsLeft(account(free(620_000)), summary())).toEqual({ label: "Free models left", value: "$0.62", low: false, lines: [["Free models", "$0.62 of $1, again Jan 1"]] });
  expect(creditsLeft(account(free(620_000)), funded(87.4e6))?.lines.at(-1)).toEqual(["Free models", "$0.62 of $1, again Jan 1"]);
});

test("at the cap of the service nothing free is left, and it says when it goes on", () => {
  const paused = creditsLeft(account({ ...free(620_000), officialPausedUntil: resetsAt }), summary());
  expect([paused?.value, paused?.lines.at(-1)]).toEqual(["$0", ["Official models start again", "Jan 1"]]);
});

test("no number where nothing is sold: Official is off, or nobody has credits and nothing is charged", () => {
  expect(creditsLeft(account({ officialRoutes: false, ...free(1) }), funded(5e6))).toBeNull();
  expect(creditsLeft(account({ billingEnforced: false }), summary())).toBeNull();
  expect(creditsLeft(account(), undefined)).toBeNull();
  expect(creditsLeft(account(), summary())).toEqual({ label: "Credits left", value: "$0", low: false, lines: [["Your plan", "No credits"]] });
});
