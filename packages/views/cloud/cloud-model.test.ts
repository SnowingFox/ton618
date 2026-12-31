import { describe, expect, test } from "bun:test";
import type { CloudSandbox, CloudSandboxEvent } from "@ton618/core";
import {
  runtimeSwitchError,
  cloudEndReasonLabel,
  cloudRunMs,
  cloudServiceLabel,
  cloudRecordState,
  cloudStateMeta,
  cloudThreadName,
  cloudTimeline,
  cloudTurns,
  formatCloudCost,
  formatCloudSize,
  sandboxesPath,
} from "./cloud-model";

const NOW = Date.parse("2026-12-18T14:20:00Z");

function sandbox(extra: Partial<CloudSandbox> = {}): CloudSandbox {
  return {
    id: "sbx_01JFX7Q2M4K",
    kind: "thread",
    provider: "e2b",
    providerLabel: "E2B",
    serviceName: "default",
    requestId: "req_7f3a9c",
    state: "running",
    display: "running",
    requestedAt: "2026-12-18T14:02:11Z",
    runSeconds: 0,
    costMicros: 0,
    runs: 1,
    ...extra,
  };
}

function ev(id: number, type: string, at: string, extra: Partial<CloudSandboxEvent> = {}): CloudSandboxEvent {
  return { id, sandboxId: "sbx_01JFX7Q2M4K", type, at, ...extra };
}

describe("cloudStateMeta", () => {
  test("distinguishes a busy turn from idle compute", () => {
    expect(cloudStateMeta(sandbox({ busy: true })).label).toBe("Running");
    expect(cloudStateMeta(sandbox()).label).toBe("Idle");
  });
  test("paused, gone, failed and unreachable all sleep until another message", () => {
    for (const display of ["paused", "ended", "failed", "unavailable"] as const) {
      expect(cloudStateMeta(sandbox({ display })).label).toBe("Sleeping");
    }
    expect(cloudStateMeta(sandbox({ unavailable: true })).label).toBe("Sleeping");
    expect(cloudStateMeta(null).label).toBe("Sleeping");
  });
  test("the active turn bridges startup, failover, and the ready event before a sandbox refresh", () => {
    expect(cloudStateMeta(sandbox({ display: "starting" })).label).toBe("Waking");
    for (const stage of ["requesting", "starting", "resuming", "connecting", "unavailable"] as const) {
      expect(cloudStateMeta(sandbox({ display: "paused" }), stage).label).toBe("Waking");
    }
    expect(cloudStateMeta(null, "ready").label).toBe("Running");
    expect(cloudStateMeta(null, "failed").label).toBe("Sleeping");
  });
});

describe("cloudRecordState", () => {
  test("history and details say what became of the sandbox, not that the thread sleeps", () => {
    const said = (patch: Partial<CloudSandbox>) => cloudRecordState(sandbox(patch));
    expect(said({ display: "ended", state: "killed" })).toBe("Ended");
    expect(said({ display: "paused", state: "paused" })).toBe("Paused");
    expect(said({ display: "failed", state: "failed" })).toBe("Couldn't start");
    expect(said({ display: "starting" })).toBe("Waking");
    expect(said({ busy: true })).toBe("Running");
    expect(said({})).toBe("Idle");
  });
});

test("a sandbox without its thread says deleted only when that ended it", () => {
  expect(cloudThreadName(sandbox({ thread: { id: "th", code: "TH-7", title: "Readme" } }))).toBe("Readme");
  expect(cloudThreadName(sandbox({ thread: { id: "th", code: "TH-7" } as CloudSandbox["thread"] }))).toBe("TH-7");
  expect(cloudThreadName(sandbox({ display: "ended", endReason: "thread_deleted" }))).toBe("Thread deleted");
  expect(cloudThreadName(sandbox({ display: "ended", endReason: "idle" }))).toBe("A thread you can't open");
  expect(cloudThreadName(sandbox({ noThread: true }))).toBe("No thread uses it any more");
});

describe("cloudRunMs", () => {
  test("ticks from the last meter while running", () => {
    const sb = sandbox({ runSeconds: 600, meteredAt: "2026-12-18T14:19:00Z" });
    expect(cloudRunMs(sb, NOW)).toBe(660_000);
  });
  test("stays put while paused", () => {
    const sb = sandbox({ state: "paused", display: "paused", runSeconds: 600, meteredAt: "2026-12-18T14:00:00Z" });
    expect(cloudRunMs(sb, NOW)).toBe(600_000);
  });
  test("falls back to the current run start", () => {
    const sb = sandbox({ runSeconds: 0, lastRunningAt: "2026-12-18T14:19:30Z" });
    expect(cloudRunMs(sb, NOW)).toBe(30_000);
  });
});

describe("formatting", () => {
  test("cost: dash before the first tick, cents after", () => {
    expect(formatCloudCost(0)).toBe("—");
    expect(formatCloudCost(4_000)).toBe("<$0.01");
    expect(formatCloudCost(30_000)).toBe("$0.03");
    expect(formatCloudCost(1_234_567)).toBe("$1.23");
  });
  test("size from the ladder", () => {
    const sizes = [{ id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 }];
    expect(formatCloudSize(sandbox({ size: "large" }), sizes)).toBe("Large · 4 vCPU · 8 GB");
    expect(formatCloudSize(sandbox({ size: "xlarge", vcpu: 8, memoryMb: 16384 }), sizes)).toBe("Xlarge · 8 vCPU · 16 GB");
  });
  test("provider and service", () => {
    expect(cloudServiceLabel(sandbox())).toBe("E2B · default");
    expect(cloudServiceLabel(sandbox({ serviceName: undefined, providerLabel: undefined }))).toBe("E2B");
  });
  test("end reasons", () => {
    expect(cloudEndReasonLabel("request", "Alex")).toBe("Ended by Alex");
    expect(cloudEndReasonLabel("out_of_credits")).toBe("Out of credits");
    expect(cloudEndReasonLabel("some_new_reason")).toBe("Some new reason");
  });
});

describe("cloudTimeline", () => {
  const events: CloudSandboxEvent[] = [
    ev(1, "requested", "2026-12-18T14:02:11Z", { actorKind: "user", actorId: "u1", turnId: "t1", requestId: "req_7f3a9c" }),
    ev(2, "creating", "2026-12-18T14:02:11.300Z"),
    ev(3, "create_attempt_failed", "2026-12-18T14:02:11.600Z", { data: { service: "us-east", error: "503 capacity" } }),
    ev(4, "created", "2026-12-18T14:02:12Z", { data: { service: "default", started_from: "snapshot", duration_ms: 900 } }),
    ev(5, "agent_connected", "2026-12-18T14:02:14Z"),
    ev(6, "turn_started", "2026-12-18T14:02:14Z", { turnId: "t1" }),
    ev(7, "turn_ended", "2026-12-18T14:09:40Z", { turnId: "t1" }),
    ev(8, "pausing", "2026-12-18T14:14:40Z"),
    ev(9, "paused", "2026-12-18T14:14:41Z", { reason: "idle", data: { pause_mode: "full", run_ms: 749_000 } }),
    ev(10, "resumed", "2026-12-18T15:31:02Z", { turnId: "t2", data: { resume_mode: "restore", duration_ms: 1100 } }),
    ev(11, "turn_started", "2026-12-18T15:31:03Z", { turnId: "t2" }),
  ];

  test("folds transitional rows and words each event", () => {
    const rows = cloudTimeline(events, { busy: true, state: "running" }, { me: "u1" });
    expect(rows.map((r) => r.label)).toEqual([
      "Requested",
      "Service failed, trying the next",
      "Created",
      "Agent connected",
      "Turn 1 started",
      "Turn 1 ended",
      "Paused",
      "Resumed",
      "Turn 2 started",
    ]);
    expect(rows[0]!.detail).toBe("by you · turn 1");
    expect(rows[0]!.requestId).toBe("req_7f3a9c");
    expect(rows[2]!.detail).toBe("default · from project snapshot · 0.9s");
    expect(rows[6]!.detail).toBe("idle · memory kept · ran 12m 29s");
    expect(rows[7]!.detail).toBe("turn 2 · restored · 1.1s");
    expect(rows[8]!.tone).toBe("live");
  });

  test("an unsettled transition still shows", () => {
    const rows = cloudTimeline([ev(1, "requested", "2026-12-18T14:02:11Z"), ev(2, "creating", "2026-12-18T14:02:12Z")]);
    expect(rows[1]!.label).toBe("Creating");
    expect(rows[1]!.tone).toBe("live");
  });

  test("failures keep the error tone", () => {
    const rows = cloudTimeline([ev(1, "create_failed", "2026-12-18T14:02:11Z", { data: { error: "quota exceeded" } })]);
    expect(rows[0]!.tone).toBe("error");
    expect(rows[0]!.detail).toBe("quota exceeded");
  });

  test("turns newest first", () => {
    const turns = cloudTurns(events);
    expect(turns.map((t) => [t.index, t.running])).toEqual([
      [2, true],
      [1, false],
    ]);
    expect(turns[1]!.durationMs).toBe(446_000);
  });

  test("renders shell_opened and shell_closed audit lines", () => {
    const rows = cloudTimeline(
      [
        ev(10, "shell_opened", "2026-12-18T14:05:00Z", {
          actorKind: "user",
          actorId: "u1",
          data: { cwd: "/workspace", pid: 42 },
        }),
        ev(11, "shell_closed", "2026-12-18T14:07:30Z", {
          actorKind: "user",
          actorId: "u1",
          data: { duration_ms: 150_000, exit_code: 0 },
        }),
      ],
      undefined,
      { me: "u1" },
    );
    expect(rows.map((r) => [r.label, r.detail, r.tone])).toEqual([
      ["Shell opened", "by you · /workspace", "default"],
      ["Shell closed", "by you · 2m 30s", "muted"],
    ]);
  });

  test("says who joined whose shell", () => {
    const joined = (actorId: string, actorName: string, data: Record<string, unknown>) =>
      cloudTimeline([ev(12, "shell_joined", "2026-12-26T14:05:00Z", { actorKind: "user", actorId, actorName, data })], undefined, { me: "u1" })
        .map((r) => [r.label, r.detail, r.tone]);
    expect(joined("u2", "Bob", { pid: 42, opened_by: "u1", opened_by_name: "Ada" })).toEqual([["Shell joined", "by Bob · opened by you", "default"]]);
    expect(joined("u1", "Ada", { pid: 42, opened_by: "u2", opened_by_name: "Bob" })).toEqual([["Shell joined", "by you · opened by Bob", "default"]]);
    expect(joined("u2", "Bob", { pid: 42, opened_by: "u3" })).toEqual([["Shell joined", "by Bob · opened by a person", "default"]]);
    expect(joined("u2", "Bob", { pid: 42 })).toEqual([["Shell joined", "by Bob", "default"]]);
  });
});

test("one address for the section, the history and a sandbox in it", () => {
  expect(sandboxesPath()).toBe("/settings/usage#sandboxes");
  expect(sandboxesPath("sbx_1&x")).toBe("/settings/usage?sandbox=sbx_1%26x#sandboxes");
});

describe("review nits (captain)", () => {
  test("a sandbox that ran never shows an empty timeline", () => {
    const rows = cloudTimeline([], {
      id: "sbx_x",
      state: "killed",
      busy: false,
      requestedAt: "2026-12-09T14:20:00Z",
      startedAt: "2026-12-09T14:20:06Z",
      endedAt: "2026-12-09T14:32:00Z",
      endReason: "idle",
      runSeconds: 712,
      startedFrom: "snapshot",
      serviceName: "default",
      requestId: "req_abc",
    });
    expect(rows.map((r) => r.label)).toEqual(["Requested", "Created", "Ended"]);
    expect(rows[2]!.detail).toBe("Idle timeout · ran 11m 52s");
  });
  test("the idle-kill default reads as an idle timeout, and work saved shows its branch", () => {
    const rows = cloudTimeline([
      ev(1, "wip_pushed", "2026-12-18T14:00:00Z", { data: { branch: "ton/fix-login", commit: "5d1e9a07c3b2" } }),
      ev(2, "killed", "2026-12-18T14:00:01Z", { reason: "idle", data: { run_ms: 2_870_000 } }),
    ]);
    expect(rows[0]).toMatchObject({ label: "Saved work", detail: "ton/fix-login @ 5d1e9a0" });
    expect(rows[1]).toMatchObject({ label: "Ended", detail: "Idle timeout · ran 47m 50s" });
  });
  test("a pull request that has the work is named", () => {
    const rows = cloudTimeline([ev(1, "wip_pushed", "2026-12-18T14:00:00Z", { data: { branch: "ton/x", pulls: [7] } })]);
    expect(rows[0]).toMatchObject({ label: "Saved work", detail: "ton/x · kept on GitHub in pull request #7" });
  });
  test("secret files that stayed behind are named", () => {
    const rows = cloudTimeline([
      ev(1, "wip_pushed", "2026-12-18T14:00:00Z", {
        data: { branch: "ton/x", commit: "5d1e9a07c3b2", not_saved: [".env", "a/id_rsa", "b.pem", "c.pem"], not_saved_count: 60 },
      }),
      ev(2, "wip_failed", "2026-12-18T14:01:00Z", { data: { branch: "ton/x", error: "not saved: .env", not_saved: [".env"], not_saved_count: 1 } }),
      ev(3, "wip_failed", "2026-12-18T14:02:00Z", { data: { branch: "ton/x", commit: "5d1e9a07c3b2", error: "there is a stash" } }),
    ]);
    expect(rows[0]).toMatchObject({ label: "Saved work", detail: "ton/x @ 5d1e9a0 · not saved: .env, a/id_rsa, b.pem and 57 more" });
    expect(rows[1]).toMatchObject({ label: "Couldn't save work", detail: "ton/x · not saved: .env", tone: "error" });
    expect(rows[2]).toMatchObject({ label: "Not everything is saved", detail: "ton/x @ 5d1e9a0 · there is a stash", tone: "error" });
  });
});

describe("runtimeSwitchError", () => {
  test("409 while a turn runs is a quiet note, never an error toast", () => {
    expect(runtimeSwitchError({ status: 409, code: "thread_running", message: "wait for the current turn to finish before switching runtime" })).toEqual({
      quiet: true,
      message: "Wait for the current turn to finish, then switch.",
    });
    expect(runtimeSwitchError({ status: 503, code: "cloud_unavailable" }).quiet).toBe(true);
    expect(runtimeSwitchError({ status: 500, message: "boom" })).toEqual({ quiet: false, message: "boom" });
    // Waiting would not help: the thread has no code of its project and stays where it is.
    expect(runtimeSwitchError({ status: 409, code: "thread_without_code", message: "It stays in the cloud" })).toEqual({ quiet: true, message: "It stays in the cloud" });
  });
});
