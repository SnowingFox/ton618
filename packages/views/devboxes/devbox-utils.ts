import type { BackgroundJob, ExecutionTarget } from "@ton618/core";
import { compactPath } from "../common/format";

export type DevboxKind = "local" | "ssh" | "docker";

export function getDevboxKind(target: ExecutionTarget): DevboxKind {
  return target.kind;
}

export const DEVBOX_KIND_LABEL: Record<DevboxKind, string> = {
  local: "Local",
  ssh: "SSH",
  docker: "Docker",
};

export function getDevboxSubtitle(target: ExecutionTarget): string {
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

/**
 * Execution targets that belong to a cloud sandbox (listed under Cloud sandboxes, never as a
 * device or a runtime to pick). A deleted sandbox's target is kept while archived threads still
 * reference it; it has no machineId anymore but still runs on the sandbox's `machine-<id>` node.
 */
export function isMachineTarget(target: Pick<ExecutionTarget, "machineId" | "nodeId">): boolean {
  return Boolean(target.machineId) || (target.nodeId ?? "").startsWith("machine-");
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

/** `ton618-daemon pair --server <url>` (add `--pool` for a self-hosted VPS pool node). */
export function resolvePairCommand(apiBaseUrl?: string, pool = false): string {
  return `ton618-daemon pair --server ${resolveServerUrl(apiBaseUrl)}${pool ? " --pool" : ""}`;
}
