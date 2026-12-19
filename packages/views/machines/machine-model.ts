import { formatDuration } from "@galaxia/ui";
/**
 * Pure presentation logic for cloud machines:
 * display status labels and dots, sleep / keep-awake countdowns, the size table with
 * plan and provider locks, the wake-stage copy shown in the transcript, and friendly
 * copy for machine-related turn failures.
 */
import type {
  LeaseKind,
  MachineDetail,
  MachineDisplayStatus,
  MachinePolicy,
  MachineProviderId,
  MachineProviderInfo,
  MachineSize,
  MachineState,
  MachineStatusStage,
} from "@galaxia/core";

// ---------------------------------------------------------------------------
// Display status
// ---------------------------------------------------------------------------

export type MachineStatusTone =
  | "awake"
  | "idle"
  | "transition"
  | "asleep"
  | "gone"
  | "error";

export interface MachineStatusMeta {
  label: string;
  tone: MachineStatusTone;
  /** Tailwind classes for the 6px status dot. */
  dotClass: string;
  /** One line explaining the state (tooltips, detail sheet). */
  description: string;
}

export const MACHINE_STATUS_META: Record<MachineDisplayStatus, MachineStatusMeta> = {
  starting: {
    label: "Starting",
    tone: "transition",
    dotClass: "animate-pulse bg-muted-foreground-2",
    description: "Creating the machine and running setup.",
  },
  active: {
    label: "Active",
    tone: "awake",
    dotClass: "bg-success",
    description: "Awake and held by an agent run or keep-awake.",
  },
  idle: {
    label: "Idle",
    tone: "idle",
    dotClass: "bg-success/45",
    description: "Awake with nothing running; it sleeps when the idle timer runs out.",
  },
  saving: {
    label: "Saving",
    tone: "transition",
    dotClass: "animate-pulse bg-muted-foreground-2",
    description: "Checkpointing your work before the machine sleeps.",
  },
  sleeping: {
    label: "Sleeping",
    tone: "asleep",
    dotClass: "bg-muted-foreground-3",
    description: "Stopped with its disk kept. Costs nothing; wakes on the next message.",
  },
  hibernated: {
    label: "Hibernated",
    tone: "asleep",
    dotClass: "border border-muted-foreground-3 bg-transparent",
    description: "Asleep for over a day. Waking recreates it from its disk.",
  },
  reclaimed: {
    label: "Reclaimed",
    tone: "gone",
    dotClass: "border border-dashed border-muted-foreground-3 bg-transparent",
    description: "Disk deleted after 14 days asleep. Waking restores the latest checkpoint.",
  },
  waking: {
    label: "Waking",
    tone: "transition",
    dotClass: "animate-pulse bg-success/70",
    description: "Starting back up and refreshing the checkout.",
  },
  error: {
    label: "Error",
    tone: "error",
    dotClass: "bg-destructive",
    description: "Something went wrong. Wake it to retry.",
  },
  deleting: {
    label: "Deleting",
    tone: "transition",
    dotClass: "animate-pulse bg-muted-foreground-3",
    description: "Removing the machine.",
  },
};

const STATE_TO_DISPLAY: Record<MachineState, MachineDisplayStatus> = {
  provisioning: "starting",
  booting: "starting",
  ready: "idle",
  checkpointing: "saving",
  stopping: "saving",
  sleeping: "sleeping",
  hibernated: "hibernated",
  reclaimed: "reclaimed",
  waking: "waking",
  error: "error",
  deleting: "deleting",
  deleted: "deleting",
};

/** Leases that hold a machine awake ("active"); boot/checkpoint leases are internal. */
const HOLDING_LEASES: ReadonlySet<LeaseKind> = new Set([
  "agent_run",
  "manual",
  "prebuild",
  "terminal",
  "preview",
]);

/**
 * The server sends `displayStatus`; fall back to deriving it from `state` and leases for
 * placeholders and older payloads. A `waking` machine that has booted again but not yet
 * reached ready still reads as "Waking" (generation > 0 distinguishes it from a first boot).
 */
export function resolveDisplayStatus(
  machine: Pick<MachineDetail, "displayStatus" | "state" | "activeLeases" | "generation">,
): MachineDisplayStatus {
  if (machine.displayStatus) return machine.displayStatus;
  if (machine.state === "ready") {
    const held = (machine.activeLeases ?? []).some((l) => HOLDING_LEASES.has(l.kind));
    return held ? "active" : "idle";
  }
  if (machine.state === "booting" && machine.generation > 1) return "waking";
  return STATE_TO_DISPLAY[machine.state] ?? "error";
}

export function machineStatusMeta(
  machine: Pick<MachineDetail, "displayStatus" | "state" | "activeLeases" | "generation">,
): MachineStatusMeta {
  return MACHINE_STATUS_META[resolveDisplayStatus(machine)];
}

export function isMachineAwake(status: MachineDisplayStatus): boolean {
  return status === "active" || status === "idle";
}

export function isMachineAsleep(status: MachineDisplayStatus): boolean {
  return status === "sleeping" || status === "hibernated" || status === "reclaimed";
}

// ---------------------------------------------------------------------------
// Timers
// ---------------------------------------------------------------------------

function parseMs(iso?: string | null): number | undefined {
  if (!iso) return undefined;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? undefined : ms;
}

/** Milliseconds until an idle machine sleeps; undefined when no idle timer is running. */
export function sleepCountdownMs(
  machine: Pick<MachineDetail, "displayStatus" | "state" | "activeLeases" | "generation"> & {
    sleepsAtMs?: number | null;
  },
  nowMs: number,
): number | undefined {
  if (resolveDisplayStatus(machine) !== "idle") return undefined;
  if (typeof machine.sleepsAtMs !== "number") return undefined;
  return Math.max(0, machine.sleepsAtMs - nowMs);
}

/** The active manual keep-awake lease's expiry (or `keepAwakeUntil`), if still in the future. */
export function keepAwakeUntilMs(
  machine: Pick<MachineDetail, "keepAwakeUntil" | "activeLeases">,
  nowMs: number,
): number | undefined {
  const lease = (machine.activeLeases ?? []).find(
    (l) => l.kind === "manual" && !l.releasedAt,
  );
  const until = parseMs(lease?.expiresAt) ?? parseMs(machine.keepAwakeUntil);
  return until !== undefined && until > nowMs ? until : undefined;
}

export function keepAwakeRemainingMs(
  machine: Pick<MachineDetail, "keepAwakeUntil" | "activeLeases">,
  nowMs: number,
): number | undefined {
  const until = keepAwakeUntilMs(machine, nowMs);
  return until === undefined ? undefined : until - nowMs;
}

export function hasAgentRun(machine: Pick<MachineDetail, "activeLeases">): boolean {
  return (machine.activeLeases ?? []).some((l) => l.kind === "agent_run" && !l.releasedAt);
}

export interface MachineActionState {
  canWake: boolean;
  canSleep: boolean;
  canKeepAwake: boolean;
  /** Why "Keep awake 4h" is unavailable (shown as a hint), if it is. */
  keepAwakeHint?: string;
  canCancelKeepAwake: boolean;
  canCheckpoint: boolean;
  canDelete: boolean;
}

/**
 * Which actions a machine offers right now. "Keep awake 4h" is disabled while the
 * agent is working and becomes available after the turn ends; it can be renewed once
 * it has expired.
 */
export function machineActionState(
  machine: Pick<
    MachineDetail,
    "displayStatus" | "state" | "activeLeases" | "generation" | "keepAwakeUntil"
  > & { optimistic?: boolean },
  nowMs: number,
): MachineActionState {
  const status = resolveDisplayStatus(machine);
  if (machine.optimistic) {
    return {
      canWake: false,
      canSleep: false,
      canKeepAwake: false,
      canCancelKeepAwake: false,
      canCheckpoint: false,
      canDelete: false,
    };
  }
  const awake = isMachineAwake(status);
  const keptAwake = keepAwakeUntilMs(machine, nowMs) !== undefined;
  const agentRunning = hasAgentRun(machine);
  return {
    canWake: isMachineAsleep(status) || status === "error",
    canSleep: awake,
    canKeepAwake: awake && !keptAwake && !agentRunning,
    keepAwakeHint: !awake
      ? "Available while the machine is awake"
      : agentRunning
        ? "Available after the current turn ends"
        : undefined,
    canCancelKeepAwake: keptAwake,
    canCheckpoint: awake,
    canDelete: status !== "deleting",
  };
}

// ---------------------------------------------------------------------------
// Sizes, pricing, providers
// ---------------------------------------------------------------------------

export const MACHINE_PROVIDER_LABEL: Record<MachineProviderId, string> = {
  // Retired (TON-207): kept so machines made before render; never offered as a choice.
  docker: "Docker",
  cloudflare: "Cloudflare",
  aws: "AWS",
};

/** Providers no longer offered for new machines (TON-207: the docker provider is retired). */
const RETIRED_PROVIDERS: ReadonlySet<string> = new Set(["docker"]);

export function providerLabel(id: string): string {
  return MACHINE_PROVIDER_LABEL[id as MachineProviderId] ?? id;
}

const PLAN_LABEL: Record<string, string> = {
  free: "Free",
  lite: "Lite",
  pro: "Pro",
  max: "Max",
  enterprise: "Enterprise",
};

export function planLabel(id: string): string {
  return PLAN_LABEL[id] ?? id.charAt(0).toUpperCase() + id.slice(1);
}

/** Integer micro-USD → "$0.40". Display only; money stays integer everywhere else. */
export function formatMicrosUsd(micros: number): string {
  const cents = Math.round(micros / 10_000);
  const sign = cents < 0 ? "-" : "";
  const abs = Math.abs(cents);
  return `${sign}$${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
}

export function formatSizeSpec(size: Pick<MachineSize, "vcpu" | "memoryGb">): string {
  return `${size.vcpu} vCPU · ${size.memoryGb} GB`;
}

export interface MachineSizeOption {
  size: MachineSize;
  disabled: boolean;
  /** Why the size can't be picked (plan or provider limits). */
  reason?: string;
}

/**
 * The size table for one provider: sizes the plan doesn't include show a lock and the
 * plan that unlocks them; sizes above the provider's limits (or outside its explicit size
 * list) are disabled with the provider named.
 */
export function resolveSizeOptions(
  sizes: readonly MachineSize[],
  provider?: Pick<MachineProviderInfo, "id" | "capabilities">,
): MachineSizeOption[] {
  return sizes.map((size) => {
    if (size.locked) {
      return {
        size,
        disabled: true,
        reason: size.lockedReason || `Requires ${planLabel(size.minPlan)}`,
      };
    }
    if (provider) {
      const caps = provider.capabilities;
      const listed = caps.sizes && caps.sizes.length > 0 ? caps.sizes.includes(size.id) : true;
      const fits =
        (!caps.maxVcpu || size.vcpu <= caps.maxVcpu) &&
        (!caps.maxMemoryGb || size.memoryGb <= caps.maxMemoryGb) &&
        (!caps.maxDiskGb || size.diskGb <= caps.maxDiskGb);
      if (!listed || !fits) {
        return {
          size,
          disabled: true,
          reason: `Not available on ${providerLabel(provider.id)}`,
        };
      }
    }
    return { size, disabled: false };
  });
}

/** Preferred size if it can be picked, else Large (default), else the first open size. */
export function pickDefaultSize(
  options: readonly MachineSizeOption[],
  preferred?: string,
): string | undefined {
  const open = options.filter((o) => !o.disabled);
  return (
    open.find((o) => o.size.id === preferred)?.size.id ??
    open.find((o) => o.size.id === "large")?.size.id ??
    open[0]?.size.id
  );
}

/** Providers the user can pick; Cloudflare appears only when the server has it configured. */
export function availableProviders(
  providers: readonly MachineProviderInfo[],
): MachineProviderInfo[] {
  return providers.filter((p) => p.available && !RETIRED_PROVIDERS.has(p.id));
}

// ---------------------------------------------------------------------------
// Lifecycle policy
// ---------------------------------------------------------------------------

/** Policy spans in the app's one duration format, seconds included ("2m 0s", "1d 0h 0m 0s"). */
export function humanizeSpan(seconds: number): string {
  return formatDuration(Math.max(0, seconds) * 1000);
}

export function describeLifecyclePolicy(
  policy: Pick<
    MachinePolicy,
    "idleSleepAfterSeconds" | "hibernateAfterSeconds" | "reclaimAfterSeconds"
  >,
): string {
  // A zero or missing span is "no policy" (machines off), never "after 1s" (TON-130 F6).
  if (!(policy.idleSleepAfterSeconds > 0) || !(policy.hibernateAfterSeconds > 0) || !(policy.reclaimAfterSeconds > 0)) {
    return "";
  }
  return [
    `Sleeps after ${humanizeSpan(policy.idleSleepAfterSeconds)} idle`,
    `hibernates after ${humanizeSpan(policy.hibernateAfterSeconds)}`,
    `deleted after ${humanizeSpan(policy.reclaimAfterSeconds)} asleep; your latest checkpoint is kept`,
  ].join(" · ");
}

// ---------------------------------------------------------------------------
// Transcript: wake stages and machine failures
// ---------------------------------------------------------------------------

export const MACHINE_STAGE_COPY: Record<MachineStatusStage, string> = {
  admission: "Checking machine credits…",
  scheduling: "Finding room for the machine…",
  provisioning: "Starting machine…",
  waking: "Waking machine…",
  restoring: "Restoring checkpoint…",
  booting: "Booting machine…",
  setup: "Running setup…",
  ready: "Machine ready",
  failed: "Machine couldn't start",
};

export function machineStageCopy(stage: MachineStatusStage | string): string {
  return MACHINE_STAGE_COPY[stage as MachineStatusStage] ?? "Preparing machine…";
}

export interface MachineFailureCopy {
  title: string;
  body: string;
  link: { label: string; to: string };
}

const MACHINE_FAILURES: Record<string, MachineFailureCopy> = {
  out_of_credits: {
    title: "Cloud machines need credits",
    body: "This workspace has used its machine minutes and credits. Add credits, then send a message to run the turn again. Your own devices are free.",
    link: { label: "Open billing", to: "/settings/billing" },
  },
  model_out_of_credits: {
    title: "Official models need credits",
    body: "This workspace has used its credits. Add credits and send the message again, or pick another model.",
    link: { label: "Open billing", to: "/settings/billing" },
  },
  machine_capacity: {
    title: "Cloud machine couldn't start",
    body: "Your plan's memory for awake machines is in use. Let other threads finish, or put idle machines to sleep, then send a message to run the turn again.",
    link: { label: "Open devices", to: "/devices" },
  },
  machine_unavailable: {
    title: "Machine unavailable",
    body: "The machine couldn't be started or reached. Check it on the Devices page, then send a message to try again.",
    link: { label: "Open devices", to: "/devices" },
  },
  machine_disconnected: {
    title: "Machine disconnected",
    body: "The connection to the machine dropped before the turn finished. Check it on the Devices page, then send a message to try again.",
    link: { label: "Open devices", to: "/devices" },
  },
  machine_asleep: {
    title: "Machine is asleep",
    body: "This cloud machine is asleep. Wake it on the Machines page or send a message to wake it automatically.",
    link: { label: "Open devices", to: "/devices" },
  },
  machine_busy: {
    title: "Machine is busy",
    body: "This cloud machine is busy with another operation. Wait a moment or check it on the Machines page, then try again.",
    link: { label: "Open devices", to: "/devices" },
  },
  machine_deleted: {
    title: "Machine no longer exists",
    body: "This cloud machine was deleted. Switch to another machine or create a new one on the Machines page.",
    link: { label: "Open devices", to: "/devices" },
  },
};

const GENERIC_MACHINE_FAILURE: MachineFailureCopy = {
  title: "Machine error",
  body: "The machine ran into a problem running this turn. Check it on the Devices page, then send a message to try again.",
  link: { label: "Open devices", to: "/devices" },
};

/**
 * Friendly copy for machine & credit-related turn failure codes (including a clean fallback
 * for any `machine_*` code such as `machine_error`); undefined for anything else.
 */
export function machineFailureCopy(code?: string): MachineFailureCopy | undefined {
  const normalized = code?.trim().toLowerCase();
  if (!normalized) return undefined;
  const known = MACHINE_FAILURES[normalized];
  if (known) return known;
  if (normalized.startsWith("machine_")) {
    return GENERIC_MACHINE_FAILURE;
  }
  return undefined;
}

// ---------------------------------------------------------------------------
// Timeline
// ---------------------------------------------------------------------------

function humanizeToken(value: string): string {
  const words = value.replace(/[._]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/** One line for a machine telemetry event (status timeline in the detail sheet). */
export function describeMachineEvent(event: {
  type: string;
  data?: Record<string, unknown>;
}): string {
  const data = event.data ?? {};
  const from = typeof data.from === "string" ? data.from : undefined;
  const to = typeof data.to === "string" ? data.to : undefined;
  const reason = typeof data.reason === "string" ? data.reason : undefined;
  const base = event.type.replace(/^machine\./, "");
  const display = to ? STATE_TO_DISPLAY[to as MachineState] : undefined;
  let line: string;
  if (to && display) {
    line = from
      ? `${humanizeToken(from)} → ${humanizeToken(to)}`
      : MACHINE_STATUS_META[display].label;
  } else {
    line = humanizeToken(base);
  }
  return reason ? `${line} · ${reason}` : line;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value >= 10 || unit === 0 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}

/** 0..100, guarding against a zero limit. */
export function percentOf(used: number, total: number): number {
  if (!total || total <= 0) return 0;
  return Math.max(0, Math.min(100, (used / total) * 100));
}
