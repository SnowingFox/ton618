import { describe, expect, test } from "bun:test";
import type { CloudConfig, CloudSandbox, CloudSandboxEvent } from "@ton618/core";
import {
  runtimeSwitchError,
  cloudDevicesRow,
  cloudEndReasonLabel,
  cloudFooterState,
  cloudRunMs,
  cloudServiceLabel,
  cloudStateMeta,
  cloudTimeline,
  cloudTurns,
  formatCloudCost,
  formatCloudSize,
  parseCloudFilters,
  serializeCloudFilters,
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
  test("running + busy reads Working with a loader", () => {
    const meta = cloudStateMeta(sandbox({ busy: true }));
    expect(meta.label).toBe("Working");
    expect(meta.live).toBe(true);
  });
  test("an unreachable service never reads Failed", () => {
    expect(cloudStateMeta(sandbox({ display: "paused", unavailable: true })).label).toBe("Unavailable");
    expect(cloudStateMeta(sandbox({ display: "ended", unavailable: true })).label).toBe("Ended");
  });
  test("starting is live, paused is not", () => {
    expect(cloudStateMeta(sandbox({ display: "starting" })).live).toBe(true);
    expect(cloudStateMeta(sandbox({ display: "paused" })).live).toBe(false);
  });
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
});

describe("filters", () => {
  test("round-trip through the URL", () => {
    const f = parseCloudFilters(new URLSearchParams("state=running,paused,bogus&range=24h"));
    expect(f).toEqual({ states: ["running", "paused"], range: "24h", projectId: undefined });
    expect(serializeCloudFilters(f)).toEqual({ state: "running,paused", range: "24h" });
    expect(serializeCloudFilters({ states: [], range: "7d" })).toEqual({});
  });
});

describe("devices row and footer", () => {
  const config = (extra: Partial<CloudConfig> = {}): CloudConfig => ({
    enabled: true,
    provider: {
      id: "e2b",
      label: "E2B",
      available: true,
      isolation: "microvm",
      pause: true,
      memoryPause: true,
      snapshots: true,
      memorySnapshot: false,
      metrics: true,
      logs: true,
    },
    sizes: [],
    defaultSize: "large",
    limits: {
      maxRunning: 5,
      idleAction: "pause",
      idleAfterSeconds: 300,
      pausedRetentionSeconds: 604_800,
      maxRunSeconds: 86_400,
      snapshotExpireAfterSeconds: 1_209_600,
    },
    running: 0,
    ratePerHourMicros: 330_000,
    ...extra,
  });
  test("no zero counts", () => {
    expect(cloudDevicesRow(config()).summary).toBe("E2B");
    expect(cloudDevicesRow(config({ running: 2 })).summary).toBe("E2B · 2 running");
    expect(cloudDevicesRow(config({ enabled: false })).summary).toBe("Not set up");
  });
  test("footer state follows the turn stage first", () => {
    expect(cloudFooterState(null, "requesting")?.label).toBe("Starting…");
    expect(cloudFooterState(sandbox({ state: "paused", display: "paused" }), "resuming")?.label).toBe("Resuming…");
    expect(cloudFooterState(sandbox({ state: "paused", display: "paused" }))?.label).toBe("Paused");
    expect(cloudFooterState(sandbox({ state: "killed", display: "ended" }))).toBeNull();
    expect(cloudFooterState(null)).toBeNull();
  });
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
  test("state dots use muted tones", () => {
    for (const display of ["failed", "unavailable", "running"] as const) {
      const meta = cloudStateMeta(sandbox({ display, unavailable: display === "unavailable" }));
      expect(meta.dotClass).toMatch(/\/\d{2}$/);
    }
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
  });
});
