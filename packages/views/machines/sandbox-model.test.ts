import { describe, expect, test } from "bun:test";
import type { MachineCheckpoint, MachineDetail, MachineSize } from "@ton618/core";
import {
  checkpointExtras,
  checkpointHistory,
  checkpointReasonLabel,
  checkpointRepoLines,
  countAwake,
  crewRunsOnCloud,
  currentCheckpoint,
  describeCheckpointCell,
  eventDurationMs,
  formatAge,
  formatMemoryInUse,
  shortSha,
  sortByCreation,
  summarizeSandboxSizes,
  isTimelineEvent,
  timelineEntryMeta,
  timelineLabel,
} from "./sandbox-model";
import { isMachineTarget } from "../devboxes/devbox-utils";

const NOW = Date.parse("2026-12-12T12:00:00Z");

const SIZES: Pick<MachineSize, "id" | "label" | "memoryGb">[] = [
  { id: "small", label: "Small", memoryGb: 4 },
  { id: "medium", label: "Medium", memoryGb: 8 },
  { id: "large", label: "Large", memoryGb: 16 },
];

type Row = Pick<
  MachineDetail,
  "size" | "displayStatus" | "state" | "activeLeases" | "generation"
>;

function row(size: string, displayStatus: MachineDetail["displayStatus"]): Row {
  return { size, displayStatus, state: "ready", activeLeases: [], generation: 1 };
}

function checkpoint(partial: Partial<MachineCheckpoint> = {}): MachineCheckpoint {
  return {
    id: "cp1",
    machineId: "m1",
    threadId: "t1",
    kind: "portable",
    generation: 1,
    reason: "sleep",
    sizeBytes: 5_138_022,
    fileCount: 12,
    status: "committed",
    createdAt: "2026-12-12T11:57:00Z",
    ...partial,
  };
}

describe("size summary chips", () => {
  test("count awake and asleep sandboxes per size, in size-table order, with awake memory", () => {
    const chips = summarizeSandboxSizes(
      [
        row("large", "active"),
        row("small", "sleeping"),
        row("large", "idle"),
        row("large", "hibernated"),
        row("large", "waking"),
        row("galactic", "reclaimed"),
        row("small", "deleting"),
      ],
      SIZES,
    );
    expect(chips).toEqual([
      { sizeId: "small", label: "Small", awake: 0, sleeping: 1, awakeMemoryGb: 0 },
      { sizeId: "large", label: "Large", awake: 3, sleeping: 1, awakeMemoryGb: 48 },
      { sizeId: "galactic", label: "Galactic", awake: 0, sleeping: 1, awakeMemoryGb: 0 },
    ]);
  });

  test("memory in use reads against the plan cap when one is known", () => {
    expect(formatMemoryInUse(48, 32)).toBe("48 GB of 32 GB");
    expect(formatMemoryInUse(16)).toBe("16 GB");
    expect(formatMemoryInUse(16, 0)).toBe("16 GB");
  });

  test("countAwake counts every sandbox holding memory", () => {
    expect(
      countAwake([row("large", "active"), row("large", "starting"), row("large", "sleeping"), row("small", "saving")]),
    ).toBe(3);
  });
});

describe("lifecycle timeline", () => {
  test("each event kind maps to its icon slot", () => {
    const kinds = [
      "machine.created",
      "machine.waking",
      "machine.ready",
      "machine.sleeping",
      "checkpoint.committed",
      "checkpoint.skipped",
      "checkpoint.restored",
      "machine.crashed",
      "machine.error",
      "reconciler.recover",
      "machine.hibernated",
      "machine.reclaimed",
      "machine.deleted",
      "lease.acquired",
      "reconciler.retry",
      "something.else",
    ].map((type) => timelineEntryMeta({ type }).kind);
    expect(kinds).toEqual([
      "power",
      "wake",
      "ready",
      "sleep",
      "checkpoint",
      "checkpoint",
      "restore",
      "error",
      "error",
      "error",
      "removed",
      "removed",
      "removed",
      "lease",
      "other",
      "other",
    ]);
  });

  test("tone follows severity; leases and unknown events are muted", () => {
    expect(timelineEntryMeta({ type: "machine.ready" }).tone).toBe("default");
    expect(timelineEntryMeta({ type: "machine.error", severity: "error" }).tone).toBe("error");
    expect(timelineEntryMeta({ type: "reconciler.recover", severity: "warn" }).tone).toBe("warn");
    expect(timelineEntryMeta({ type: "machine.crashed" }).tone).toBe("warn");
    expect(timelineEntryMeta({ type: "lease.released" }).tone).toBe("muted");
  });

  test("durations always include seconds", () => {
    expect(timelineEntryMeta({ type: "machine.ready", data: { durationMs: 72_400 } }).duration).toBe(
      "took 1m 12s",
    );
    expect(timelineEntryMeta({ type: "machine.ready", data: { durationMs: 3_600_000 } }).duration).toBe(
      "took 1h 0m 0s",
    );
    expect(timelineEntryMeta({ type: "machine.ready" }).duration).toBeUndefined();
    expect(eventDurationMs({ durationMs: "250" })).toBe(250);
    expect(eventDurationMs({ durationMs: 0 })).toBeUndefined();
    expect(eventDurationMs({ durationMs: "soon" })).toBeUndefined();
  });
});

describe("checkpoints", () => {
  test("the row cell shows size and age, or that there is none", () => {
    expect(describeCheckpointCell(checkpoint(), NOW)).toBe("Checkpoint 4.9 MB · 3m ago");
    expect(describeCheckpointCell(undefined, NOW)).toBe("No checkpoint");
    expect(formatAge("2026-12-12T11:59:30Z", NOW)).toBe("just now");
    expect(formatAge("2026-12-12T09:00:00Z", NOW)).toBe("3h ago");
    expect(formatAge("2026-12-08T12:00:00Z", NOW)).toBe("4d ago");
    expect(formatAge("not a date", NOW)).toBe("");
  });

  test("per-repo lines list unpushed commits, changed and untracked files, or Clean", () => {
    const cp = checkpoint({
      summary: {
        repos: [
          { path: "/workspace/api", branch: "feat/login", unpushedCommits: 2, changedFiles: 3, untrackedFiles: 1 },
          { path: "/workspace/web", unpushedCommits: 0, changedFiles: 0, untrackedFiles: 0 },
        ],
        workspaceFiles: 4,
        sessionBytes: 1_258_291,
        skippedFiles: 1,
      },
    });
    expect(checkpointRepoLines(cp)).toEqual([
      { path: "/workspace/api", branch: "feat/login", detail: "2 unpushed commits · 3 changed files · 1 untracked file" },
      { path: "/workspace/web", branch: undefined, detail: "Clean" },
    ]);
    expect(checkpointExtras(cp)).toEqual([
      "4 workspace files",
      "Session 1.2 MB",
      "1 file skipped (over the size limit)",
    ]);
    expect(checkpointExtras(checkpoint())).toEqual([]);
  });

  test("reason labels, short shas and the current checkpoint", () => {
    expect(checkpointReasonLabel("sleep")).toBe("Before sleep");
    expect(checkpointReasonLabel("turn")).toBe("After a turn");
    expect(checkpointReasonLabel("pre_upgrade")).toBe("Pre upgrade");
    expect(shortSha("0123456789abcdef")).toBe("0123456");
    expect(shortSha()).toBe("");

    const older = checkpoint({ id: "old", status: "superseded", createdAt: "2026-12-11T10:00:00Z" });
    const failed = checkpoint({ id: "bad", status: "failed", createdAt: "2026-12-12T08:00:00Z" });
    const latest = checkpoint({ id: "new", createdAt: "2026-12-12T11:00:00Z" });
    expect(currentCheckpoint({ checkpoints: [older, latest, failed] })?.id).toBe("new");
    expect(currentCheckpoint({ checkpoint: older, checkpoints: [latest] })?.id).toBe("old");
    expect(currentCheckpoint({})).toBeUndefined();
    expect(checkpointHistory([older, latest, failed], "new").map((c) => c.id)).toEqual(["bad", "old"]);
  });
});

describe("ordering and crew placement", () => {
  test("sandboxes keep creation order", () => {
    const list = [
      { id: "b", createdAt: "2026-12-12T10:00:00Z" },
      { id: "a", createdAt: "2026-12-11T10:00:00Z" },
      { id: "c", createdAt: "2026-12-12T10:00:00Z" },
    ];
    expect(sortByCreation(list).map((m) => m.id)).toEqual(["a", "b", "c"]);
  });

  test("crew on cloud: the new flag or a legacy crew machine", () => {
    expect(crewRunsOnCloud({ crewRunOn: "cloud" })).toBe(true);
    expect(crewRunsOnCloud({ crewMachineId: "m1" })).toBe(true);
    expect(crewRunsOnCloud({})).toBe(false);
    expect(crewRunsOnCloud(undefined)).toBe(false);
  });

  test("a deleted sandbox's leftover target is still a sandbox target, never a device", () => {
    expect(isMachineTarget({ machineId: "m1", nodeId: "machine-m1" })).toBe(true);
    expect(isMachineTarget({ machineId: undefined, nodeId: "machine-m1" })).toBe(true);
    expect(isMachineTarget({ machineId: undefined, nodeId: "node-local" })).toBe(false);
  });
});

describe("timeline filtering and labels", () => {
  test("lease and run bookkeeping is left out", () => {
    expect(isTimelineEvent({ type: "lease.acquired" })).toBe(false);
    expect(isTimelineEvent({ type: "run.started" })).toBe(false);
    expect(isTimelineEvent({ type: "daemon.boot.ready" })).toBe(false);
    expect(isTimelineEvent({ type: "machine.recover" })).toBe(true);
    expect(isTimelineEvent({ type: "checkpoint.committed" })).toBe(true);
  });

  test("crash recovery reads as a restart with its cause", () => {
    expect(timelineLabel({ type: "machine.recover", data: { cause: "oom", attempt: 1 } })).toBe(
      "Restarted after a crash · out of memory",
    );
    expect(timelineLabel({ type: "machine.recover", data: { cause: "exited", attempt: 2 } })).toBe(
      "Restarted after a crash · the sandbox stopped (attempt 2)",
    );
    expect(timelineLabel({ type: "machine.recover", data: { cause: "exited", crashLoop: true } })).toBe(
      "Crashed repeatedly · the sandbox stopped, stopped restarting",
    );
    expect(timelineEntryMeta({ type: "machine.recover" }).kind).toBe("error");
    expect(timelineLabel({ type: "machine.ready" })).toBeUndefined();
  });
});
