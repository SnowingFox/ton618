import { formatDuration } from "@ton618/ui";
import type {
  MachineMetricSample,
  MachineSize,
  MachineView,
  TurnRecord,
} from "@ton618/core";
import { formatRelativeTimeAgo } from "../common/format";
import {
  formatBytes,
  hasAgentRun,
  isMachineAwake,
  keepAwakeRemainingMs,
  machineStageCopy,
  machineStatusMeta,
  resolveDisplayStatus,
  sleepCountdownMs,
} from "../machines/machine-model";

const GIB = 1024 ** 3;

function capitalize(value: string): string {
  if (!value) return "";
  return value.charAt(0).toUpperCase() + value.slice(1);
}

function lowercaseFirst(value: string): string {
  if (!value) return "";
  return value.charAt(0).toLowerCase() + value.slice(1);
}

/** Full machine hardware spec for the popover header ("4 vCPU · 16 GB · 64 GB disk"). */
export function formatMachineFullSpec(
  size?: Pick<MachineSize, "vcpu" | "memoryGb" | "diskGb">,
): string {
  if (!size) return "";
  return `${size.vcpu} vCPU · ${size.memoryGb} GB · ${size.diskGb} GB disk`;
}

/** Compact hardware spec for runtime switcher rows ("Large · 4 vCPU · 16 GB · 64 GB"). */
export function formatMachineRowSpec(
  size?: Pick<MachineSize, "label" | "vcpu" | "memoryGb" | "diskGb">,
  fallbackSize?: string,
): string {
  if (!size) return fallbackSize ? capitalize(fallbackSize) : "";
  return `${size.label} · ${size.vcpu} vCPU · ${size.memoryGb} GB · ${size.diskGb} GB`;
}

function formatGbNumber(gb: number): string {
  if (!Number.isFinite(gb) || gb <= 0) return "0";
  if (gb < 0.1) return gb.toFixed(2);
  const rounded = Math.round(gb * 10) / 10;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1);
}

/** Capy-style resource usage pair ("0.5 of 15.6 GB", "8 of 64 GB"). */
export function formatGiBOf(usedBytes: number, totalBytes: number): string {
  const safeUsed = Number.isFinite(usedBytes) && usedBytes > 0 ? usedBytes : 0;
  if (!Number.isFinite(totalBytes) || totalBytes <= 0) {
    return formatBytes(safeUsed);
  }
  return `${formatGbNumber(safeUsed / GIB)} of ${formatGbNumber(totalBytes / GIB)} GB`;
}

export interface CloudTriggerStatus {
  label: string;
  shimmer: boolean;
  dotClass: string;
}

/** Live status label + dot shown next to "Cloud" in the composer footer trigger. */
export function resolveCloudFooterTrigger(
  machine: Pick<MachineView, "displayStatus" | "state" | "activeLeases" | "generation">,
  turnMachineStatus?: TurnRecord["machineStatus"],
): CloudTriggerStatus {
  if (turnMachineStatus && turnMachineStatus.stage !== "ready") {
    const failed = turnMachineStatus.stage === "failed";
    const label =
      turnMachineStatus.message?.trim() || machineStageCopy(turnMachineStatus.stage);
    return {
      label,
      shimmer: !failed,
      dotClass: failed ? "bg-destructive" : "animate-pulse bg-success/70",
    };
  }

  const display = resolveDisplayStatus(machine);
  const meta = machineStatusMeta(machine);
  switch (display) {
    case "active":
      return { label: "Awake", shimmer: false, dotClass: meta.dotClass };
    case "idle":
      return { label: "Idle", shimmer: false, dotClass: meta.dotClass };
    case "starting":
    case "waking":
    case "saving":
    case "deleting":
      return { label: `${meta.label}…`, shimmer: true, dotClass: meta.dotClass };
    default:
      return { label: meta.label, shimmer: false, dotClass: meta.dotClass };
  }
}

export interface CloudPopoverStatus {
  badgeLabel: string;
  dotClass: string;
  detailLine: string;
  detailShimmer: boolean;
  isError: boolean;
}

/** Real-time status badge + live sub-status line inside the cloud popover header. */
export function resolveCloudPopoverStatus(
  machine: Pick<
    MachineView,
    | "displayStatus"
    | "state"
    | "stateReason"
    | "activeLeases"
    | "generation"
    | "keepAwakeUntil"
    | "sleepsAtMs"
    | "sleptAt"
    | "error"
  >,
  nowMs: number,
  opts?: {
    isStreaming?: boolean;
    turnMachineStatus?: TurnRecord["machineStatus"];
  },
): CloudPopoverStatus {
  const display = resolveDisplayStatus(machine);
  const meta = machineStatusMeta(machine);
  const awake = isMachineAwake(display);
  const badgeLabel = awake ? "Awake" : meta.label;
  const turnStatus = opts?.turnMachineStatus;

  if (turnStatus && turnStatus.stage !== "ready") {
    const failed = turnStatus.stage === "failed";
    const stageCopy = turnStatus.message?.trim() || machineStageCopy(turnStatus.stage);
    return {
      badgeLabel: failed ? "Error" : badgeLabel,
      dotClass: failed ? "bg-destructive" : "animate-pulse bg-success/70",
      detailLine: failed ? stageCopy : `${badgeLabel} · ${lowercaseFirst(stageCopy)}`,
      detailShimmer: !failed,
      isError: failed,
    };
  }

  if (display === "active") {
    const keepRem = keepAwakeRemainingMs(machine, nowMs);
    if (opts?.isStreaming || hasAgentRun(machine)) {
      return {
        badgeLabel: "Awake",
        dotClass: meta.dotClass,
        detailLine: "Awake · running",
        detailShimmer: false,
        isError: false,
      };
    }
    if (keepRem !== undefined) {
      return {
        badgeLabel: "Awake",
        dotClass: meta.dotClass,
        detailLine: `Awake · kept awake ${formatDuration(keepRem)}`,
        detailShimmer: false,
        isError: false,
      };
    }
    return {
      badgeLabel: "Awake",
      dotClass: meta.dotClass,
      detailLine: "Awake · active",
      detailShimmer: false,
      isError: false,
    };
  }

  if (display === "idle") {
    const sleepMs = sleepCountdownMs(machine, nowMs);
    return {
      badgeLabel: "Awake",
      dotClass: meta.dotClass,
      detailLine:
        sleepMs !== undefined
          ? `Awake · idle · sleeps in ${formatDuration(sleepMs)}`
          : "Awake · idle",
      detailShimmer: false,
      isError: false,
    };
  }

  if (display === "starting" || display === "waking" || display === "saving") {
    const reason = machine.stateReason?.trim();
    return {
      badgeLabel: meta.label,
      dotClass: meta.dotClass,
      detailLine: reason ? `${meta.label} · ${lowercaseFirst(reason)}` : `${meta.label}…`,
      detailShimmer: true,
      isError: false,
    };
  }

  if (display === "sleeping" || display === "hibernated" || display === "reclaimed") {
    const sleptAgo = machine.sleptAt ? formatRelativeTimeAgo(machine.sleptAt) : "";
    return {
      badgeLabel: meta.label,
      dotClass: meta.dotClass,
      detailLine: sleptAgo ? `${meta.label} · slept ${sleptAgo}` : meta.label,
      detailShimmer: false,
      isError: false,
    };
  }

  if (display === "error") {
    return {
      badgeLabel: "Error",
      dotClass: meta.dotClass,
      detailLine: machine.error?.trim() || "Something went wrong · wake to retry",
      detailShimmer: false,
      isError: true,
    };
  }

  return {
    badgeLabel: meta.label,
    dotClass: meta.dotClass,
    detailLine: meta.label,
    detailShimmer: display === "deleting",
    isError: false,
  };
}

/** Merge metrics series + latest sample, deduplicated by second and capped for sparklines. */
export function combineMachineSamples(
  series?: readonly MachineMetricSample[],
  latest?: MachineMetricSample,
  maxPoints = 48,
): MachineMetricSample[] {
  const combined: MachineMetricSample[] = [];
  if (series) {
    for (const s of series) {
      if (s && s.time) combined.push(s);
    }
  }
  if (latest && latest.time) {
    combined.push(latest);
  }
  if (combined.length === 0) return [];

  combined.sort((a, b) => Date.parse(a.time) - Date.parse(b.time));
  const deduped: MachineMetricSample[] = [];
  let lastSec = Number.NaN;
  for (const s of combined) {
    const ms = Date.parse(s.time);
    const sec = Number.isNaN(ms) ? Number.NaN : Math.floor(ms / 1000);
    if (!Number.isNaN(sec) && sec === lastSec) {
      deduped[deduped.length - 1] = s;
    } else {
      deduped.push(s);
      lastSec = sec;
    }
  }
  return deduped.length > maxPoints ? deduped.slice(-maxPoints) : deduped;
}

export function formatSampleTime(iso: string): string {
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return new Date(ms).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}
