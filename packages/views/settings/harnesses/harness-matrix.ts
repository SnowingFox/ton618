import type {
  BackgroundJob,
  ExecutionTarget,
  HarnessId,
  HarnessProbeInfo,
  QuotaAuthState,
} from "@galaxia/core";

/** How long a failed install keeps showing in the matrix before the cell falls back to "missing". */
export const FAILED_JOB_TTL_MS = 10 * 60_000;

export type HarnessCellState =
  | { kind: "installing"; job: BackgroundJob }
  | { kind: "installed"; info: HarnessProbeInfo }
  | { kind: "failed"; job: BackgroundJob }
  | { kind: "unavailable"; reason: string }
  | { kind: "missing"; info?: HarnessProbeInfo };

function jobTime(job: BackgroundJob): number {
  const t = Date.parse(job.startedAt);
  return Number.isNaN(t) ? 0 : t;
}

/** Newest harness-install job for one target × harness pair. */
export function latestHarnessJob(
  jobs: readonly BackgroundJob[] | undefined,
  targetId: string,
  harness: string,
): BackgroundJob | undefined {
  let latest: BackgroundJob | undefined;
  for (const job of jobs ?? []) {
    if (job.kind !== "harness_install") continue;
    if (job.targetId !== targetId || job.harness !== harness) continue;
    if (!latest || jobTime(job) > jobTime(latest)) latest = job;
  }
  return latest;
}

/**
 * Resolve what a matrix cell should show. A running install always wins (so the progress
 * stays visible while the re-probe lands), then the probe result, then a recent failure.
 */
export function resolveHarnessCell(
  target: Pick<ExecutionTarget, "id" | "status" | "harnesses">,
  harness: HarnessId,
  jobs: readonly BackgroundJob[] | undefined,
  now = Date.now(),
): HarnessCellState {
  const job = latestHarnessJob(jobs, target.id, harness);
  if (job?.status === "running") return { kind: "installing", job };

  const info = target.harnesses?.find((h) => h.harness === harness);
  if (info?.installed) return { kind: "installed", info };

  if (job?.status === "failed") {
    const finished = Date.parse(job.completedAt ?? job.startedAt);
    if (Number.isNaN(finished) || now - finished < FAILED_JOB_TTL_MS) {
      return { kind: "failed", job };
    }
  }

  if (target.status === "offline") {
    return { kind: "unavailable", reason: "Devbox is offline" };
  }
  return { kind: "missing", info };
}

export function countInstalled(
  targets: readonly Pick<ExecutionTarget, "harnesses">[],
  harness: HarnessId,
): number {
  return targets.reduce(
    (n, target) =>
      n + (target.harnesses?.some((h) => h.harness === harness && h.installed) ? 1 : 0),
    0,
  );
}

export function harnessAuthLabel(state: QuotaAuthState | undefined): string | undefined {
  switch (state) {
    case "subscription":
      return "Subscription";
    case "api_key":
      return "API key";
    case "signed_out":
      return "Signed out";
    default:
      return undefined;
  }
}

/** "v1.2.3 (Claude Code)" style CLI output → "1.2.3". */
export function shortVersion(version: string | undefined): string | undefined {
  if (!version) return undefined;
  const match = /\d+\.\d+(?:\.\d+)?(?:[-+][\w.]+)?/.exec(version);
  return match ? match[0] : version.replace(/^v/i, "").trim() || undefined;
}

/**
 * Jobs that left "running" since the previous snapshot. Used to toast and re-fetch targets
 * when an install finishes, even if the events socket is not connected.
 */
export function finishedSince(
  previous: ReadonlyMap<string, BackgroundJob["status"]>,
  jobs: readonly BackgroundJob[] | undefined,
): BackgroundJob[] {
  const out: BackgroundJob[] = [];
  for (const job of jobs ?? []) {
    if (job.kind !== "harness_install") continue;
    if (previous.get(job.id) === "running" && job.status !== "running") out.push(job);
  }
  return out;
}
