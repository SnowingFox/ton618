import { describe, expect, test } from "bun:test";
import type {
  MachineDetail,
  MachineLease,
  MachineProviderInfo,
  MachineSize,
} from "@galaxia/core";
import {
  availableProviders,
  describeLifecyclePolicy,
  describeMachineEvent,
  formatBytes,
  formatMicrosUsd,
  keepAwakeRemainingMs,
  machineActionState,
  machineFailureCopy,
  machineStageCopy,
  percentOf,
  pickDefaultSize,
  resolveDisplayStatus,
  resolveSizeOptions,
  sleepCountdownMs,
} from "./machine-model";

const NOW = Date.parse("2026-12-11T12:00:00Z");

function lease(kind: MachineLease["kind"], expiresAt: string, extra: Partial<MachineLease> = {}): MachineLease {
  return {
    id: `lease-${kind}`,
    machineId: "m1",
    kind,
    generation: 1,
    expiresAt,
    createdAt: "2026-12-11T11:00:00Z",
    ...extra,
  };
}

type M = Pick<
  MachineDetail,
  "displayStatus" | "state" | "activeLeases" | "generation" | "keepAwakeUntil"
> & { sleepsAtMs?: number | null; optimistic?: boolean };

function machine(partial: Partial<M> = {}): M {
  return {
    displayStatus: "idle",
    state: "ready",
    activeLeases: [],
    generation: 1,
    ...partial,
  };
}

const SIZES: MachineSize[] = [
  { id: "small", label: "Small", vcpu: 1, memoryGb: 4, diskGb: 64, machineMinutesPerMinute: 1, hourlyMicros: 100_000, minPlan: "lite", diskTier: "64" },
  { id: "large", label: "Large", vcpu: 4, memoryGb: 16, diskGb: 64, machineMinutesPerMinute: 4, hourlyMicros: 400_000, minPlan: "lite", diskTier: "64" },
  { id: "ultra", label: "Ultra", vcpu: 8, memoryGb: 32, diskGb: 64, machineMinutesPerMinute: 8, hourlyMicros: 800_000, minPlan: "pro", diskTier: "64", locked: true },
  { id: "hyper", label: "Hyper", vcpu: 16, memoryGb: 64, diskGb: 128, machineMinutesPerMinute: 16, hourlyMicros: 1_600_000, minPlan: "max", diskTier: "128", locked: true, lockedReason: "Upgrade to Max" },
];

function provider(id: MachineProviderInfo["id"], caps: Partial<MachineProviderInfo["capabilities"]> = {}, available = true): MachineProviderInfo {
  return {
    id,
    available,
    isDefault: id === "docker",
    capabilities: {
      persistentDisk: true,
      stopStart: true,
      nativeSnapshot: false,
      snapshotTtl: "",
      memorySnapshot: false,
      portForward: true,
      maxVcpu: 0,
      maxMemoryGb: 0,
      maxDiskGb: 0,
      managedLifecycle: false,
      local: id === "docker",
      ...caps,
    },
  };
}

describe("resolveDisplayStatus", () => {
  test("uses the server's display status when present", () => {
    expect(resolveDisplayStatus(machine({ displayStatus: "saving", state: "ready" }))).toBe("saving");
  });

  test("derives active/idle from holding leases when display status is missing", () => {
    const base = { displayStatus: undefined as unknown as MachineDetail["displayStatus"], state: "ready" as const };
    expect(resolveDisplayStatus(machine({ ...base }))).toBe("idle");
    expect(
      resolveDisplayStatus(machine({ ...base, activeLeases: [lease("agent_run", "2026-12-11T12:01:00Z")] })),
    ).toBe("active");
    // Internal boot/checkpoint leases don't make a machine "active"
    expect(
      resolveDisplayStatus(machine({ ...base, activeLeases: [lease("boot", "2026-12-11T12:01:00Z")] })),
    ).toBe("idle");
  });

  test("maps transitional states", () => {
    const none = undefined as unknown as MachineDetail["displayStatus"];
    expect(resolveDisplayStatus(machine({ displayStatus: none, state: "provisioning", generation: 0 }))).toBe("starting");
    expect(resolveDisplayStatus(machine({ displayStatus: none, state: "booting", generation: 1 }))).toBe("starting");
    expect(resolveDisplayStatus(machine({ displayStatus: none, state: "booting", generation: 3 }))).toBe("waking");
    expect(resolveDisplayStatus(machine({ displayStatus: none, state: "checkpointing" }))).toBe("saving");
    expect(resolveDisplayStatus(machine({ displayStatus: none, state: "hibernated" }))).toBe("hibernated");
  });
});

describe("timers", () => {
  test("sleep countdown only for idle machines with a deadline", () => {
    expect(sleepCountdownMs(machine({ sleepsAtMs: NOW + 90_000 }), NOW)).toBe(90_000);
    expect(sleepCountdownMs(machine({ sleepsAtMs: NOW - 5_000 }), NOW)).toBe(0);
    expect(sleepCountdownMs(machine({ sleepsAtMs: null }), NOW)).toBeUndefined();
    expect(
      sleepCountdownMs(machine({ displayStatus: "active", sleepsAtMs: NOW + 90_000 }), NOW),
    ).toBeUndefined();
  });

  test("keep-awake remaining comes from the manual lease, else keepAwakeUntil", () => {
    const m = machine({
      activeLeases: [lease("manual", "2026-12-11T15:00:00Z")],
      keepAwakeUntil: "2026-12-11T13:00:00Z",
    });
    expect(keepAwakeRemainingMs(m, NOW)).toBe(3 * 3600_000);
    expect(keepAwakeRemainingMs(machine({ keepAwakeUntil: "2026-12-11T12:30:00Z" }), NOW)).toBe(30 * 60_000);
    expect(keepAwakeRemainingMs(machine({ keepAwakeUntil: "2026-12-11T11:00:00Z" }), NOW)).toBeUndefined();
  });
});

describe("machineActionState", () => {
  test("asleep machines can wake but not sleep or keep awake", () => {
    const state = machineActionState(machine({ displayStatus: "sleeping", state: "sleeping" }), NOW);
    expect(state.canWake).toBe(true);
    expect(state.canSleep).toBe(false);
    expect(state.canKeepAwake).toBe(false);
    expect(state.canCheckpoint).toBe(false);
  });

  test("keep awake is unavailable while an agent runs and becomes cancel once held", () => {
    const running = machineActionState(
      machine({ displayStatus: "active", activeLeases: [lease("agent_run", "2026-12-11T12:01:30Z")] }),
      NOW,
    );
    expect(running.canKeepAwake).toBe(false);
    expect(running.keepAwakeHint).toBe("Available after the current turn ends");

    const idle = machineActionState(machine(), NOW);
    expect(idle.canKeepAwake).toBe(true);
    expect(idle.canCancelKeepAwake).toBe(false);

    const held = machineActionState(
      machine({ displayStatus: "active", activeLeases: [lease("manual", "2026-12-11T16:00:00Z")] }),
      NOW,
    );
    expect(held.canKeepAwake).toBe(false);
    expect(held.canCancelKeepAwake).toBe(true);
  });

  test("an expired manual lease can be renewed", () => {
    const state = machineActionState(
      machine({ activeLeases: [lease("manual", "2026-12-11T11:59:00Z")] }),
      NOW,
    );
    expect(state.canKeepAwake).toBe(true);
    expect(state.canCancelKeepAwake).toBe(false);
  });

  test("optimistic placeholders offer nothing", () => {
    const state = machineActionState(machine({ displayStatus: "starting", optimistic: true }), NOW);
    expect(Object.values(state).filter((v) => v === true)).toEqual([]);
  });
});

describe("size table", () => {
  test("plan-locked sizes are disabled with the plan that unlocks them", () => {
    const options = resolveSizeOptions(SIZES);
    expect(options.map((o) => [o.size.id, o.disabled, o.reason])).toEqual([
      ["small", false, undefined],
      ["large", false, undefined],
      ["ultra", true, "Requires Pro"],
      ["hyper", true, "Upgrade to Max"],
    ]);
  });

  test("provider limits and explicit size lists disable sizes", () => {
    const capped = resolveSizeOptions(SIZES.slice(0, 2), provider("cloudflare", { maxMemoryGb: 8 }));
    expect(capped.map((o) => o.disabled)).toEqual([false, true]);
    expect(capped[1]?.reason).toBe("Not available on Cloudflare");

    const listed = resolveSizeOptions(SIZES.slice(0, 2), provider("cloudflare", { sizes: ["large"] }));
    expect(listed.map((o) => o.disabled)).toEqual([true, false]);
  });

  test("default size prefers the given one, then Large, then the first open size", () => {
    const options = resolveSizeOptions(SIZES);
    expect(pickDefaultSize(options, "small")).toBe("small");
    expect(pickDefaultSize(options, "ultra")).toBe("large");
    expect(pickDefaultSize(options)).toBe("large");
    expect(pickDefaultSize(resolveSizeOptions([SIZES[0]!]))).toBe("small");
    expect(pickDefaultSize(resolveSizeOptions([SIZES[2]!]))).toBeUndefined();
  });

  test("only available providers are offered (Cloudflare only when configured)", () => {
    const list = [provider("cloudflare"), provider("aws", {}, false)];
    expect(availableProviders(list).map((p) => p.id)).toEqual(["cloudflare"]);
  });

  test("the retired docker provider is never offered, even if a server still reports it", () => {
    const list = [provider("docker"), provider("cloudflare")];
    expect(availableProviders(list).map((p) => p.id)).toEqual(["cloudflare"]);
    expect(availableProviders([provider("docker")])).toEqual([]);
  });
});

describe("copy", () => {
  test("money is formatted from integer micros", () => {
    expect(formatMicrosUsd(400_000)).toBe("$0.40");
    expect(formatMicrosUsd(3_200_000)).toBe("$3.20");
    expect(formatMicrosUsd(5_000)).toBe("$0.01");
    expect(formatMicrosUsd(0)).toBe("$0.00");
  });

  test("lifecycle policy formats sleep, hibernate, and reclaim timers", () => {
    expect(
      describeLifecyclePolicy({
        idleSleepAfterSeconds: 120,
        hibernateAfterSeconds: 86_400,
        reclaimAfterSeconds: 14 * 86_400,
      }),
    ).toBe(
      "Sleeps after 2m 0s idle · hibernates after 1d 0h 0m 0s · deleted after 14d 0h 0m 0s asleep; your latest checkpoint is kept",
    );
  });

  test("a zero policy (machines off) never reads as 'after 1s' (TON-130 F6)", () => {
    expect(
      describeLifecyclePolicy({ idleSleepAfterSeconds: 0, hibernateAfterSeconds: 0, reclaimAfterSeconds: 0 }),
    ).toBe("");
  });

  test("wake stages map to transcript copy", () => {
    expect(machineStageCopy("waking")).toBe("Waking machine…");
    expect(machineStageCopy("restoring")).toBe("Restoring checkpoint…");
    expect(machineStageCopy("setup")).toBe("Running setup…");
    expect(machineStageCopy("failed")).toBe("Machine couldn't start");
    expect(machineStageCopy("something_new")).toBe("Preparing machine…");
  });

  test("machine failure codes get friendly copy and a fix link", () => {
    expect(machineFailureCopy("out_of_credits")?.link.to).toBe("/settings/billing");
    const model = machineFailureCopy("model_out_of_credits");
    expect(model?.title).toBe("Official models need credits");
    expect(model?.link.to).toBe("/settings/billing");
    expect(model?.body).not.toMatch(/own API key|Magpie|subscription/i);
    expect(machineFailureCopy("model_out_of_credits")?.link.to).toBe("/settings/billing");
    expect(machineFailureCopy("machine_capacity")?.title).toBe("Cloud machine couldn't start");
    expect(machineFailureCopy("machine_unavailable")?.link.to).toBe("/devices");
    expect(machineFailureCopy("machine_disconnected")?.title).toBe("Machine disconnected");
    expect(machineFailureCopy("machine_error")?.title).toBe("Machine error");
    expect(machineFailureCopy("machine_error")?.link.to).toBe("/devices");
    expect(machineFailureCopy("machine_custom_timeout")?.title).toBe("Machine error");
    expect(machineFailureCopy("machine_custom_timeout")?.link.to).toBe("/devices");
    expect(machineFailureCopy("turn_failed")).toBeUndefined();
    expect(machineFailureCopy("user_gateway_error")).toBeUndefined();
    expect(machineFailureCopy("gateway_connection_error")).toBeUndefined();
    expect(machineFailureCopy("")).toBeUndefined();
    expect(machineFailureCopy(undefined)).toBeUndefined();
  });

  test("timeline events", () => {
    expect(describeMachineEvent({ type: "machine.state", data: { from: "ready", to: "sleeping" } })).toBe(
      "Ready → Sleeping",
    );
    expect(describeMachineEvent({ type: "machine.state", data: { to: "sleeping" } })).toBe("Sleeping");
    expect(describeMachineEvent({ type: "machine.checkpoint_committed", data: { reason: "idle" } })).toBe(
      "Checkpoint committed · idle",
    );
  });

  test("bytes and percentages", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(16 * 1024 ** 3)).toBe("16 GB");
    expect(percentOf(5, 0)).toBe(0);
    expect(percentOf(3, 4)).toBe(75);
    expect(percentOf(9, 4)).toBe(100);
  });
});
