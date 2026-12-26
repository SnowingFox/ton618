import type { CloudConfig, UsageSummary } from "@ton618/core";
import { gbText } from "../../cloud/cloud-model";
import { LITTLE_LEFT, monthDay } from "./credits-left";
import { formatRunningTime } from "./usage-model";

/** Counted minutes per minute that a sandbox of this size runs, as billing.SandboxUnits on the server. */
export function cloudUnits(vcpu: number, memoryMb: number): number {
  return Math.max(1, vcpu, Math.ceil(memoryMb / 4096));
}

function defaultSize(config: CloudConfig | undefined): { label: string; article: "a" | "an"; name: string; spec: string; units: number } | undefined {
  const size = config?.sizes.find((s) => s.id === config.defaultSize);
  if (!size) return undefined;
  const label = /^[A-Z]+$/.test(size.label) ? size.label : size.label.toLowerCase();
  return { label, article: /^(X|[aeio])/i.test(label) ? "an" : "a", name: `${label} sandbox`, spec: `${size.vcpu} vCPU, ${gbText(size.memoryMb)} GB`, units: cloudUnits(size.vcpu, size.memoryMb) };
}

/** How Cloud minutes are counted, with the default size as the example. A service can give a size other resources, so it names them. */
export function countingHint(config: CloudConfig | undefined): string {
  const size = defaultSize(config);
  const rule = "1 minute = 1 vCPU or 4 GB for a minute, whichever is more.";
  return size ? `${rule} ${size.article === "an" ? "An" : "A"} ${size.name} (${size.spec}) uses ${size.units}.` : rule;
}

export interface CloudTimeLeft {
  value: string;
  low: boolean;
  lines: (readonly [string, string])[];
}

/** The Cloud time that is left, as hours that a sandbox of the default size runs: the plan's, and after that the free time. */
export function cloudTimeLeft(period: Pick<UsageSummary, "allowances" | "cloudPeriod">, config: CloudConfig | undefined): CloudTimeLeft {
  const size = defaultSize(config);
  const time = (minutes: number) => (size && minutes <= 0 ? "0h" : size ? formatRunningTime((minutes / size.units) * 60) : `${Math.round(minutes).toLocaleString("en-US")} min`);
  const plan = period.allowances.find((a) => a.key === "machine_minutes");
  const free = period.cloudPeriod?.free, freeLeft = free ? Math.max(0, free.allowedMinutes - free.usedMinutes) : 0;
  const lines: (readonly [string, string])[] = [];
  if (plan && plan.total > 0) lines.push(["Plan", `${time(plan.remaining)} of ${time(plan.total)}, again ${monthDay(plan.resetsAt)}`]);
  if (free) lines.push(["Free", `${time(freeLeft)} of ${time(free.allowedMinutes)}, again ${monthDay(free.startsAgainAt)}`]);
  if (lines.length === 0) lines.push(["Your plan", "No Cloud time"]);
  const usesPlan = Boolean(plan && plan.remaining > 0);
  const left = usesPlan ? plan!.remaining : freeLeft, total = usesPlan ? plan!.total : (free?.allowedMinutes ?? plan?.total ?? 0);
  return { value: time(left), low: total > 0 && left <= total * LITTLE_LEFT, lines };
}
