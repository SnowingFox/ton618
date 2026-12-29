import type { BillingPlan } from "./billing";

const plan = (
  id: BillingPlan["id"],
  name: string,
  usd: number,
  creditsUsd: number,
  minutes: number,
  memoryCapGb: number,
  [maxVcpu, maxMemoryGb]: readonly [number, number],
  driveGb: number,
  snapshotGb: number,
  rest: Pick<BillingPlan, "maxSize" | "apiRpm" | "sortOrder">,
): BillingPlan => ({
  id,
  name,
  monthlyPriceMicros: usd * 1_000_000,
  includedModelMicros: creditsUsd * 1_000_000,
  includedMachineMinutes: minutes,
  memoryCapGb,
  maxVcpu,
  maxMemoryGb,
  driveGb,
  snapshotGb,
  ...rest,
});

/**
 * The plans as migration 144 stores them, for pages that show them before the server answers or
 * without one. `GET /api/billing/plans` is the truth on a server. A test compares the two.
 */
export const BILLING_PLANS: readonly BillingPlan[] = [
  plan("free", "Free", 0, 0, 0, 8, [2, 8], 2, 0, { maxSize: "medium", apiRpm: 30, sortOrder: 0 }),
  plan("lite", "Lite", 20, 10, 12_000, 16, [4, 16], 10, 5, { maxSize: "large", apiRpm: 60, sortOrder: 1 }),
  plan("pro", "Pro", 100, 50, 60_000, 64, [8, 32], 50, 20, { maxSize: "ultra", apiRpm: 300, sortOrder: 2 }),
  plan("max", "Max", 200, 100, 120_000, 128, [8, 64], 200, 50, { maxSize: "ultra", apiRpm: 600, sortOrder: 3 }),
];

/** Machine minutes that one minute of a sandbox takes: its vCPUs, or its memory in 4 GB steps when that is more. */
export function machineMinutesPerMinute(vcpu: number, memoryGb: number): number {
  return Math.max(vcpu, Math.ceil(memoryGb / 4), 1);
}

/** How many sandboxes of this size run at once in a plan. 0: the plan doesn't have the size. */
export function sandboxesAtOnce(p: BillingPlan, vcpu: number, memoryGb: number): number {
  if ((p.maxVcpu > 0 && vcpu > p.maxVcpu) || (p.maxMemoryGb > 0 && memoryGb > p.maxMemoryGb)) return 0;
  return Math.floor(p.memoryCapGb / memoryGb);
}
