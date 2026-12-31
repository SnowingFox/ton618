import type { BillingAccount, PlanLimits } from "@ton618/core";
import { creditSources, formatBytes, formatCount, formatDate, formatMachineMinutes, formatMicros } from "../admin/admin-format";
import { everythingIncluded } from "./billing-checkout-model";
import { formatMemoryGb } from "./billing-plans-model";

export interface AllowanceRow {
  key: "machine_minutes" | "model_credits" | "balance" | "memory" | "drive" | "snapshots";
  label: string;
  /** Beside the label: when it resets, or the cap. */
  aside?: string;
  /** Used share 0..1. Missing: no meter, there is nothing to measure against. */
  share?: number;
  /** In the meter's place. */
  hint?: string;
  value: string;
  /** Below the value. The balance has a button or a word of its own there. */
  note?: string;
}

const GIB = 1024 ** 3;
const gb = (n: number) => String(Number(n.toFixed(1)));

/** The rows of "Plan & allowances". On a server without limits they say what was used, without "of" (TON-630). */
export function allowanceRows(account: BillingAccount, limits: PlanLimits | undefined): AllowanceRow[] {
  const official = account.officialRoutes !== false;
  const limited = account.billingEnforced !== false;
  const rows: AllowanceRow[] = [];
  if (limited) {
    for (const src of creditSources(account)) {
      if (src.key === "balance" || (src.key === "model_credits" && !official)) continue;
      rows.push({
        key: src.key, label: src.label, aside: `Resets ${formatDate(src.resetsAt)}`, share: src.usedShare ?? 0,
        value: `${src.remaining} left`, note: `${src.used} of ${src.total} used`,
      });
    }
  } else {
    const aside = `Since ${formatDate(account.periodStart)}`;
    rows.push({ key: "machine_minutes", label: "Machine minutes", aside, value: formatMachineMinutes(account.machineMinutesUsed), note: "Used" });
    if (official) rows.push({ key: "model_credits", label: "Official models", aside, value: formatMicros(account.modelMicrosUsed), note: "Used" });
  }
  if (account.balanceMicros || !everythingIncluded(account)) {
    rows.push({
      key: "balance", label: "Purchased balance", aside: "Doesn't expire", value: formatMicros(account.balanceMicros),
      hint: official
        ? "Covers machine minutes and official model calls beyond included allowances."
        : "Covers machine minutes beyond the plan allowance.",
    });
  }
  if (!limited) {
    if (limits?.memoryMb.used) rows.push({ key: "memory", label: "Memory at once", value: `${gb(limits.memoryMb.used / 1024)} GB`, note: "Of running sandboxes" });
    if (limits?.driveBytes.used) rows.push({ key: "drive", label: "Drive", value: formatBytes(limits.driveBytes.used), note: "Used" });
    if (limits?.snapshotBytes.used && !limits.snapshotSizeUnknown) rows.push({ key: "snapshots", label: "Snapshots", value: formatBytes(limits.snapshotBytes.used), note: "Used" });
    return rows;
  }
  const { plan } = account;
  const capGb = limits ? limits.memoryMb.limit / 1024 : plan.memoryCapGb;
  const usedGb = limits ? limits.memoryMb.used / 1024 : account.awakeMemoryGb;
  if (capGb > 0) {
    const size = plan.maxVcpu > 0 ? `Up to ${plan.maxVcpu} vCPU, ${formatMemoryGb(plan.maxMemoryGb)}` : "Any size";
    rows.push({
      key: "memory", label: "Memory at once", aside: `${limits?.waiting ? `${formatCount(limits.waiting)} waiting · ` : ""}Plan cap ${formatMemoryGb(capGb)}`, share: usedGb / capGb, value: `${gb(usedGb)} / ${formatCount(capGb)} GB`,
      note: `${size} · ${formatCount(plan.apiRpm)} rpm`,
    });
  }
  for (const [key, label, use] of [["drive", "Drive", limits?.driveBytes], ["snapshots", "Snapshots", limits?.snapshotBytes]] as const) {
    // A size that a provider doesn't say would make the sum too low.
    if (!use?.limit || (key === "snapshots" && limits?.snapshotSizeUnknown)) continue;
    const cap = use.limit / GIB;
    const used = gb(use.used / GIB);
    rows.push({ key, label, aside: `Plan cap ${formatMemoryGb(cap)}`, share: use.used / use.limit, value: `${used === "0" && use.used ? formatBytes(use.used) : used} / ${formatCount(cap)} GB`, note: "Used" });
  }
  return rows;
}
