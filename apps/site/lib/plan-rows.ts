import type { BillingPlan } from "@ton618/core/protocol"

const usd = (micros: number) => `$${(micros / 1_000_000).toLocaleString("en-US")}`
const gb = (n: number) => (n > 0 ? `${n.toLocaleString("en-US")} GB` : "—")

export function planPrice(plan: BillingPlan): string {
  return usd(plan.monthlyPriceMicros)
}

/** The lines of a plan's card, the same as in Settings → Billing (packages/views/billing/site-plans.test.tsx compares them). */
export function planRows(plan: BillingPlan): { label: string; value: string }[] {
  return [
    { label: "Credits", value: plan.includedModelMicros > 0 ? usd(plan.includedModelMicros) : "—" },
    { label: "Machine minutes", value: plan.includedMachineMinutes > 0 ? plan.includedMachineMinutes.toLocaleString("en-US") : "—" },
    { label: "Memory at once", value: gb(plan.memoryCapGb) },
    { label: "Largest sandbox", value: plan.maxVcpu > 0 ? `${plan.maxVcpu} vCPU, ${gb(plan.maxMemoryGb)}` : "Any" },
    { label: "Drive", value: gb(plan.driveGb) },
    { label: "Snapshots", value: gb(plan.snapshotGb) },
  ]
}
