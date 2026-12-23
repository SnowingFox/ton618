import type { CloudConfig, CloudPeriodUsage } from "@ton618/core";

/** Counted minutes per minute that a sandbox of this size runs, as billing.SandboxUnits on the server. */
export function cloudUnits(vcpu: number, memoryMb: number): number {
  return Math.max(1, vcpu, Math.ceil(memoryMb / 4096));
}

function defaultSize(config: CloudConfig | undefined): { label: string; article: "a" | "an"; name: string; units: number } | undefined {
  const size = config?.sizes.find((s) => s.id === config.defaultSize);
  if (!size) return undefined;
  const label = /^[A-Z]+$/.test(size.label) ? size.label : size.label.toLowerCase();
  return { label, article: /^(X|[aeio])/i.test(label) ? "an" : "a", name: `${label} sandbox`, units: cloudUnits(size.vcpu, size.memoryMb) };
}

/** How Cloud minutes are counted, with the default size as the example. */
export function countingHint(config: CloudConfig | undefined): string {
  const size = defaultSize(config);
  const rule = "1 minute = 1 vCPU for a minute.";
  return size ? `${rule} ${size.article === "an" ? "An" : "A"} ${size.name} uses ${size.units}.` : rule;
}

export interface FreeCloudTime {
  left: string;
  total: string;
  unit: "hours" | "minutes";
  /** Whose hours these are: "small sandbox", and "small" where there is little room. */
  size?: string;
  sizeLabel?: string;
}

/** The free Cloud time as hours that a sandbox of the default size runs. Without a known size, the counted minutes. */
export function freeCloudTime(free: NonNullable<CloudPeriodUsage["free"]>, config: CloudConfig | undefined): FreeCloudTime {
  const left = Math.max(0, free.allowedMinutes - free.usedMinutes);
  const size = defaultSize(config);
  if (!size) return { left: left.toLocaleString("en-US"), total: free.allowedMinutes.toLocaleString("en-US"), unit: "minutes" };
  const hours = (minutes: number) => String(Math.round(minutes / size.units / 6) / 10);
  return { left: hours(left), total: hours(free.allowedMinutes), unit: "hours", size: size.name, sizeLabel: size.label };
}

/** Whose hours the free time is given in, for a tooltip. */
export function freeHoursHint(config: CloudConfig | undefined): string | undefined {
  const size = defaultSize(config);
  return size && `The hours ${size.article} ${size.name} can run. ${countingHint(config)}`;
}
