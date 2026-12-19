import { describe, expect, test } from "bun:test";
import type { BackgroundJob, ExecutionTarget } from "@galaxia/core";
import {
  FAILED_JOB_TTL_MS,
  countInstalled,
  finishedSince,
  harnessAuthLabel,
  latestHarnessJob,
  resolveHarnessCell,
  shortVersion,
} from "./harness-matrix";

const NOW = Date.parse("2026-12-10T12:00:00Z");

function job(partial: Partial<BackgroundJob>): BackgroundJob {
  return {
    id: "j1",
    kind: "harness_install",
    title: "Install Codex",
    targetId: "t1",
    harness: "codex",
    status: "running",
    progress: 40,
    stage: "Installing",
    startedAt: "2026-12-10T11:59:00Z",
    ...partial,
  };
}

type T = Pick<ExecutionTarget, "id" | "status" | "harnesses">;
const target = (partial: Partial<T> = {}): T => ({
  id: "t1",
  status: "online",
  harnesses: [],
  ...partial,
});

describe("latestHarnessJob", () => {
  test("picks the newest job for the pair and ignores other kinds", () => {
    const jobs = [
      job({ id: "old", startedAt: "2026-12-10T10:00:00Z", status: "failed" }),
      job({ id: "new", startedAt: "2026-12-10T11:00:00Z" }),
      job({ id: "other", harness: "opencode", startedAt: "2026-12-10T11:30:00Z" }),
      job({ id: "other-kind", kind: "image_pull", startedAt: "2026-12-10T11:40:00Z" }),
    ];
    expect(latestHarnessJob(jobs, "t1", "codex")?.id).toBe("new");
    expect(latestHarnessJob(jobs, "t2", "codex")).toBeUndefined();
    expect(latestHarnessJob(undefined, "t1", "codex")).toBeUndefined();
  });
});

describe("resolveHarnessCell", () => {
  test("a running install wins over an installed probe", () => {
    const cell = resolveHarnessCell(
      target({ harnesses: [{ harness: "codex", installed: true }] }),
      "codex",
      [job({})],
      NOW,
    );
    expect(cell.kind).toBe("installing");
  });

  test("installed beats an older failure", () => {
    const cell = resolveHarnessCell(
      target({ harnesses: [{ harness: "codex", installed: true, version: "0.5.0" }] }),
      "codex",
      [job({ status: "failed", completedAt: "2026-12-10T11:59:30Z" })],
      NOW,
    );
    expect(cell.kind).toBe("installed");
  });

  test("recent failures surface, stale ones fall back to missing", () => {
    const recent = job({ status: "failed", completedAt: new Date(NOW - 60_000).toISOString() });
    expect(resolveHarnessCell(target(), "codex", [recent], NOW).kind).toBe("failed");
    const stale = job({
      status: "failed",
      completedAt: new Date(NOW - FAILED_JOB_TTL_MS - 1).toISOString(),
    });
    expect(resolveHarnessCell(target(), "codex", [stale], NOW).kind).toBe("missing");
  });

  test("offline devboxes cannot install", () => {
    expect(resolveHarnessCell(target({ status: "offline" }), "codex", [], NOW)).toEqual({
      kind: "unavailable",
      reason: "Devbox is offline",
    });
  });

  test("unknown status still offers install", () => {
    expect(resolveHarnessCell(target({ status: "unknown", harnesses: undefined }), "codex", [], NOW).kind).toBe(
      "missing",
    );
  });
});

describe("helpers", () => {
  test("countInstalled", () => {
    const targets: Pick<ExecutionTarget, "harnesses">[] = [
      { harnesses: [{ harness: "codex", installed: true }] },
      { harnesses: [{ harness: "codex", installed: false }] },
      { harnesses: [] },
    ];
    expect(countInstalled(targets, "codex")).toBe(1);
    expect(countInstalled(targets, "opencode")).toBe(0);
  });

  test("harnessAuthLabel", () => {
    expect(harnessAuthLabel("subscription")).toBe("Subscription");
    expect(harnessAuthLabel("api_key")).toBe("API key");
    expect(harnessAuthLabel("signed_out")).toBe("Signed out");
    expect(harnessAuthLabel("unknown")).toBeUndefined();
    expect(harnessAuthLabel(undefined)).toBeUndefined();
  });

  test("shortVersion", () => {
    expect(shortVersion("2.0.14 (Claude Code)")).toBe("2.0.14");
    expect(shortVersion("codex-cli 0.46.0")).toBe("0.46.0");
    expect(shortVersion("v1.2")).toBe("1.2");
    expect(shortVersion("1.0.0-beta.3")).toBe("1.0.0-beta.3");
    expect(shortVersion("nightly")).toBe("nightly");
    expect(shortVersion(undefined)).toBeUndefined();
  });

  test("finishedSince reports running → done transitions only", () => {
    const prev = new Map<string, BackgroundJob["status"]>([
      ["a", "running"],
      ["b", "running"],
      ["c", "completed"],
    ]);
    const done = finishedSince(prev, [
      job({ id: "a", status: "completed" }),
      job({ id: "b", status: "running" }),
      job({ id: "c", status: "completed" }),
      job({ id: "d", status: "failed" }),
    ]);
    expect(done.map((j) => j.id)).toEqual(["a"]);
  });
});
