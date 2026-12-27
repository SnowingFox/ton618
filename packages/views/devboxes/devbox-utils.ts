import type { BackgroundJob, ExecutionTarget } from "@ton618/core";
import { compactPath } from "../common/format";

export type DevboxKind = "local" | "ssh" | "docker";

export function getDevboxKind(target: ExecutionTarget): DevboxKind {
  // The cloud target is never listed as a device (the server hides it); map it defensively.
  return target.kind === "cloud" ? "local" : target.kind;
}

export const DEVBOX_KIND_LABEL: Record<DevboxKind, string> = {
  local: "Local",
  ssh: "SSH",
  docker: "Docker",
};

/** The target of a paired or enrolled device (`tgt-<node id>`, created by the server). */
export function isDeviceTarget(target: Pick<ExecutionTarget, "id" | "nodeId" | "machineId">): boolean {
  return !target.machineId && Boolean(target.nodeId) && target.id === `tgt-${target.nodeId}`;
}

export function getDevboxSubtitle(target: ExecutionTarget): string {
  if (isDeviceTarget(target)) return compactPath(target.defaultCwd) || "Your device";
  switch (target.kind) {
    case "ssh": {
      const host = target.ssh?.hostAlias || target.ssh?.host || "";
      return `${target.ssh?.user ? `${target.ssh.user}@` : ""}${host}`;
    }
    case "docker":
      return (
        target.docker?.containerName || target.docker?.image || "Docker container"
      );
    default:
      return compactPath(target.defaultCwd) || "This machine";
  }
}

/** Execution targets that belong to a managed cloud machine (listed under Cloud machines). */
export function isMachineTarget(target: Pick<ExecutionTarget, "machineId">): boolean {
  return Boolean(target.machineId);
}

/** The computer doesn't answer: nothing can start there. An SSH host that can't be used (no key) counts too, as on the Devices page. */
export function isAway(target: Pick<ExecutionTarget, "kind" | "status"> | null | undefined): boolean {
  return Boolean(target && (target.status === "offline" || (target.kind === "ssh" && target.status === "error")));
}

/** Its state is only what the last check found, so it has to be asked: an SSH host, or another computer that isn't paired and was away. */
export function needsCheck(target: ExecutionTarget): boolean {
  return !target.machineId && !isDeviceTarget(target) && (target.kind === "ssh" || isAway(target));
}

/** Jobs newest-first, optionally filtered. Completed jobs older than `maxAgeMs` are dropped. */
export function selectRecentJobs(
  jobs: readonly BackgroundJob[] | undefined,
  predicate: (job: BackgroundJob) => boolean,
  maxAgeMs = 10 * 60_000,
  now = Date.now(),
): BackgroundJob[] {
  if (!jobs) return [];
  return jobs.filter((job) => {
    if (!predicate(job)) return false;
    if (job.status === "running") return true;
    const finished = Date.parse(job.completedAt ?? job.startedAt);
    return Number.isNaN(finished) || now - finished < maxAgeMs;
  });
}

/** HTTP origin of the server, for pairing (`ton618-daemon pair --server <url>`). */
export function resolveServerUrl(apiBaseUrl?: string): string {
  const base =
    apiBaseUrl ||
    (typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:8618");
  return base.replace(/\/+$/, "");
}

/**
 * `ton618-daemon pair --server <url> [--key <setup key>] [--pool]`. A setup key (from the Add
 * a device dialog) connects without an approval code; `--pool` pairs a host for cloud machines.
 */
export function resolvePairCommand(
  apiBaseUrl?: string,
  pool = false,
  setupKey?: string,
): string {
  const key = setupKey?.trim() ? ` --key ${setupKey.trim()}` : "";
  return `ton618-daemon pair --server ${resolveServerUrl(apiBaseUrl)}${key}${pool ? " --pool" : ""}`;
}
