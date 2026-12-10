import type { BackgroundJob, ExecutionTarget } from "@ton618/core";
import { compactPath } from "../common/format";

/** Managed sandboxes provisioned through `useProvisionCloudDevbox` carry this env marker. */
export function isCloudDevbox(target: Pick<ExecutionTarget, "env"> | undefined): boolean {
  return target?.env?.TON618_MANAGED_DEVBOX === "true";
}

export type DevboxKind = "cloud" | "local" | "ssh" | "docker";

export function getDevboxKind(target: ExecutionTarget): DevboxKind {
  if (isCloudDevbox(target)) return "cloud";
  return target.kind;
}

export const DEVBOX_KIND_LABEL: Record<DevboxKind, string> = {
  cloud: "Cloud",
  local: "Local",
  ssh: "SSH",
  docker: "Docker",
};

export function getDevboxSubtitle(target: ExecutionTarget): string {
  if (isCloudDevbox(target)) {
    return (
      target.docker?.image ||
      target.env?.TON618_DEVBOX_IMAGE ||
      compactPath(target.defaultCwd) ||
      "Managed sandbox"
    );
  }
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

export function isJobActive(job: BackgroundJob): boolean {
  return job.status === "running";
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

export function findHarnessJob(
  jobs: readonly BackgroundJob[] | undefined,
  targetId: string,
  harness: string,
): BackgroundJob | undefined {
  return jobs?.find(
    (job) =>
      job.kind === "harness_install" &&
      job.targetId === targetId &&
      job.harness === harness,
  );
}

/** Placeholder-safe WebSocket base for the daemon connect hint. */
export function resolveDaemonCommand(wsBaseUrl?: string): string {
  const base =
    wsBaseUrl ||
    (typeof window !== "undefined"
      ? window.location.origin.replace(/^http/, "ws")
      : "ws://127.0.0.1:8618");
  return `ton618-daemon --server ${base.replace(/\/+$/, "")}/ws/nodes`;
}
