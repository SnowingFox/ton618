/**
 * Pure presentation logic for the read-only Machines overview of per-thread sandboxes:
 * per-size summary chips, the lifecycle timeline (event kind, icon and duration), and the
 * checkpoint card (size + age, per-repo contents, history rows).
 */
import { formatDuration } from "@ton618/ui";
import type {
  MachineCheckpoint,
  MachineCheckpointStatus,
  MachineDetail,
  MachineSize,
} from "@ton618/core";
import { formatBytes, isMachineAsleep, isMachineAwake, resolveDisplayStatus } from "./machine-model";

// ---------------------------------------------------------------------------
// Size summary chips
// ---------------------------------------------------------------------------

export interface SandboxSizeSummary {
  sizeId: string;
  label: string;
  awake: number;
  sleeping: number;
  /** GB of memory held by the awake sandboxes of this size (0 when the size is unknown). */
  awakeMemoryGb: number;
}

type SummaryInput = Pick<
  MachineDetail,
  "size" | "displayStatus" | "state" | "activeLeases" | "generation"
>;

/**
 * One chip per size in use, in the size table's order (unknown sizes last, by first
 * appearance): how many sandboxes are awake (anything not asleep) and asleep, and the
 * memory the awake ones hold.
 */
export function summarizeSandboxSizes(
  sandboxes: readonly SummaryInput[],
  sizes: readonly Pick<MachineSize, "id" | "label" | "memoryGb">[],
): SandboxSizeSummary[] {
  const byId = new Map<string, SandboxSizeSummary>();
  for (const m of sandboxes) {
    const status = resolveDisplayStatus(m);
    if (status === "deleting") continue;
    let row = byId.get(m.size);
    if (!row) {
      const size = sizes.find((s) => s.id === m.size);
      row = {
        sizeId: m.size,
        label: size?.label ?? m.size.charAt(0).toUpperCase() + m.size.slice(1),
        awake: 0,
        sleeping: 0,
        awakeMemoryGb: 0,
      };
      byId.set(m.size, row);
    }
    if (isMachineAsleep(status)) {
      row.sleeping += 1;
    } else {
      row.awake += 1;
      row.awakeMemoryGb += sizes.find((s) => s.id === m.size)?.memoryGb ?? 0;
    }
  }
  const order = (id: string) => {
    const i = sizes.findIndex((s) => s.id === id);
    return i === -1 ? Number.MAX_SAFE_INTEGER : i;
  };
  return [...byId.values()].sort((a, b) => order(a.sizeId) - order(b.sizeId));
}

/** "4 GB of 32 GB" / "4 GB" (no cap known) for the awake memory line. */
export function formatMemoryInUse(usedGb: number, capGb?: number): string {
  const used = `${Math.max(0, Math.round(usedGb))} GB`;
  return capGb && capGb > 0 ? `${used} of ${capGb} GB` : used;
}

/** Number of sandboxes holding memory right now (anything awake or waking). */
export function countAwake(sandboxes: readonly SummaryInput[]): number {
  return sandboxes.filter((m) => {
    const s = resolveDisplayStatus(m);
    return isMachineAwake(s) || s === "starting" || s === "waking" || s === "saving";
  }).length;
}

// ---------------------------------------------------------------------------
// Lifecycle timeline
// ---------------------------------------------------------------------------

/** Icon slot of a timeline event (mapped to a lucide icon in the sheet). */
export type TimelineKind =
  | "power"
  | "wake"
  | "ready"
  | "sleep"
  | "checkpoint"
  | "restore"
  | "error"
  | "removed"
  | "lease"
  | "other";

export type TimelineTone = "default" | "muted" | "warn" | "error";

export interface TimelineEntryMeta {
  kind: TimelineKind;
  tone: TimelineTone;
  /** "took 12s" when the event carries a duration (`data.durationMs`). */
  duration?: string;
}

const KIND_BY_TYPE: Record<string, TimelineKind> = {
  "machine.created": "power",
  "machine.boot": "power",
  "machine.booting": "power",
  "machine.provisioning": "power",
  "machine.waking": "wake",
  "machine.ready": "ready",
  "machine.sleeping": "sleep",
  "machine.sleep": "sleep",
  "checkpoint.committed": "checkpoint",
  "checkpoint.skipped": "checkpoint",
  "checkpoint.restored": "restore",
  "machine.restored": "restore",
  "machine.crashed": "error",
  "machine.recover": "error",
  "machine.volume_lost": "error",
  "machine.error": "error",
  "machine.oom": "error",
  "checkpoint.failed": "error",
  "checkpoint.restore_failed": "error",
  "node.disconnected": "error",
  "machine.hibernated": "removed",
  "machine.reclaimed": "removed",
  "machine.deleted": "removed",
  "checkpoint.expired": "removed",
};

/** Duration in ms carried by an event (`data.durationMs`), if any. */
export function eventDurationMs(data?: Record<string, unknown>): number | undefined {
  const raw = data?.durationMs;
  const ms = typeof raw === "number" ? raw : typeof raw === "string" ? Number(raw) : Number.NaN;
  return Number.isFinite(ms) && ms > 0 ? ms : undefined;
}

/**
 * Lifecycle events worth a timeline row. Lease and run bookkeeping (every turn acquires and
 * releases a lease) would bury boots, sleeps, crashes and checkpoints, so they are left out.
 */
export function isTimelineEvent(event: { type: string }): boolean {
  return !(
    event.type.startsWith("lease.") ||
    event.type.startsWith("run.") ||
    event.type === "daemon.boot.ready"
  );
}

const RECOVER_CAUSE: Record<string, string> = {
  oom: "out of memory",
  exited: "the sandbox stopped",
  missing: "the sandbox disappeared",
  daemon_lost: "lost connection",
};

/** Timeline label for events the generic description reads poorly. */
export function timelineLabel(event: { type: string; data?: Record<string, unknown> }): string | undefined {
  const data = event.data ?? {};
  if (event.type === "machine.recover") {
    const cause = typeof data.cause === "string" ? RECOVER_CAUSE[data.cause] ?? data.cause : "";
    const attempt = typeof data.attempt === "number" && data.attempt > 1 ? ` (attempt ${data.attempt})` : "";
    if (data.crashLoop === true) return `Crashed repeatedly${cause ? ` · ${cause}` : ""}, stopped restarting`;
    return `Restarted after a crash${cause ? ` · ${cause}` : ""}${attempt}`;
  }
  if (event.type === "machine.volume_lost") return "Disk lost · restored from the checkpoint";
  if (event.type === "node.disconnected") return "Connection to the sandbox dropped";
  return undefined;
}

/** Kind, tone and duration of one lifecycle event for the vertical timeline. */
export function timelineEntryMeta(event: {
  type: string;
  severity?: string;
  data?: Record<string, unknown>;
}): TimelineEntryMeta {
  let kind = KIND_BY_TYPE[event.type];
  if (!kind) {
    if (event.type.startsWith("reconciler.")) kind = event.type === "reconciler.recover" ? "error" : "other";
    else if (event.type.startsWith("lease.")) kind = "lease";
    else if (event.type.startsWith("checkpoint.")) kind = "checkpoint";
    else kind = "other";
  }
  const tone: TimelineTone =
    event.severity === "error"
      ? "error"
      : event.severity === "warn" || kind === "error"
        ? "warn"
        : kind === "lease" || kind === "other"
          ? "muted"
          : "default";
  const ms = eventDurationMs(event.data);
  return { kind, tone, duration: ms === undefined ? undefined : `took ${formatDuration(ms)}` };
}

// ---------------------------------------------------------------------------
// Checkpoints
// ---------------------------------------------------------------------------

function ageMs(iso: string | undefined, nowMs: number): number | undefined {
  if (!iso) return undefined;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? undefined : Math.max(0, nowMs - ms);
}

/** Coarse age for list rows ("just now", "3m ago", "2h ago", "4d ago"). */
export function formatAge(iso: string | undefined, nowMs: number): string {
  const ms = ageMs(iso, nowMs);
  if (ms === undefined) return "";
  const sec = Math.floor(ms / 1000);
  if (sec < 60) return "just now";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ago`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h ago`;
  return `${Math.floor(hr / 24)}d ago`;
}

/** The row's checkpoint cell: "Checkpoint 4.9 MB · 3m ago", or "No checkpoint". */
export function describeCheckpointCell(
  checkpoint: Pick<MachineCheckpoint, "sizeBytes" | "createdAt"> | undefined,
  nowMs: number,
): string {
  if (!checkpoint) return "No checkpoint";
  const age = formatAge(checkpoint.createdAt, nowMs);
  return `Checkpoint ${formatBytes(checkpoint.sizeBytes)}${age ? ` · ${age}` : ""}`;
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

export interface CheckpointRepoLine {
  path: string;
  branch?: string;
  /** "2 unpushed commits · 3 changed files · 1 untracked file" or "Clean". */
  detail: string;
}

/** One line per checked-out repository in a checkpoint. */
export function checkpointRepoLines(checkpoint: Pick<MachineCheckpoint, "summary">): CheckpointRepoLine[] {
  return (checkpoint.summary?.repos ?? []).map((repo) => {
    const parts: string[] = [];
    if (repo.unpushedCommits > 0) parts.push(plural(repo.unpushedCommits, "unpushed commit"));
    if (repo.changedFiles > 0) parts.push(plural(repo.changedFiles, "changed file"));
    if (repo.untrackedFiles > 0) parts.push(plural(repo.untrackedFiles, "untracked file"));
    return { path: repo.path, branch: repo.branch, detail: parts.length > 0 ? parts.join(" · ") : "Clean" };
  });
}

/** Workspace files, session and skipped files of a checkpoint, as short facts. */
export function checkpointExtras(checkpoint: Pick<MachineCheckpoint, "summary">): string[] {
  const s = checkpoint.summary;
  if (!s) return [];
  const out: string[] = [];
  if (s.workspaceFiles && s.workspaceFiles > 0) out.push(plural(s.workspaceFiles, "workspace file"));
  if (s.sessionBytes && s.sessionBytes > 0) out.push(`Session ${formatBytes(s.sessionBytes)}`);
  if (s.skippedFiles && s.skippedFiles > 0) out.push(`${plural(s.skippedFiles, "file")} skipped (over the size limit)`);
  return out;
}

const REASON_LABEL: Record<string, string> = {
  sleep: "Before sleep",
  idle: "Before sleep",
  manual: "Manual",
  turn: "After a turn",
  "turn.completed": "After a turn",
  reclaim: "Before disk deletion",
  delete: "Before deletion",
};

export function checkpointReasonLabel(reason: string): string {
  const key = reason.trim().toLowerCase();
  if (REASON_LABEL[key]) return REASON_LABEL[key];
  if (!key) return "Checkpoint";
  const words = key.replace(/[._-]+/g, " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function shortSha(sha?: string): string {
  return sha ? sha.slice(0, 7) : "";
}

export const CHECKPOINT_STATUS_LABEL: Record<MachineCheckpointStatus, string> = {
  pending: "Saving",
  committed: "Current",
  failed: "Failed",
  superseded: "Superseded",
  expired: "Expired",
};

/**
 * History rows below the current checkpoint: every other checkpoint of the thread (superseded,
 * expired, failed, pending), newest first.
 */
export function checkpointHistory(
  checkpoints: readonly MachineCheckpoint[],
  currentId?: string,
): MachineCheckpoint[] {
  return checkpoints
    .filter((cp) => cp.id !== currentId)
    .slice()
    .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
}

/** The thread's current checkpoint: the server's pick, else the newest committed row. */
export function currentCheckpoint(
  machine: Pick<MachineDetail, "checkpoint" | "checkpoints">,
): MachineCheckpoint | undefined {
  if (machine.checkpoint) return machine.checkpoint;
  return (machine.checkpoints ?? [])
    .filter((cp) => cp.status === "committed")
    .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))[0];
}

/** Sandboxes in creation order (stable: never reorders when one becomes active). */
export function sortByCreation<T extends Pick<MachineDetail, "createdAt" | "id">>(list: readonly T[]): T[] {
  return list.slice().sort((a, b) => {
    const d = Date.parse(a.createdAt) - Date.parse(b.createdAt);
    return d !== 0 && !Number.isNaN(d) ? d : a.id.localeCompare(b.id);
  });
}

/** Whether a bot's crew threads run on cloud (each gets its own sandbox). */
export function crewRunsOnCloud(
  cfg?: { crewRunOn?: string; crewMachineId?: string } | null,
): boolean {
  return cfg?.crewRunOn === "cloud" || Boolean(cfg?.crewMachineId);
}
