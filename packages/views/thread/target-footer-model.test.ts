import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import type { MachineMetricSample, MachineView } from "@ton618/core";
import {
  combineMachineSamples,
  formatGiBOf,
  formatMachineFullSpec,
  formatMachineRowSpec,
  resolveCloudFooterTrigger,
  resolveCloudPopoverStatus,
} from "./target-footer-model";

const GIB = 1024 ** 3;
const NOW = Date.parse("2026-12-11T12:00:00Z");

function sampleMachine(extra: Partial<MachineView> = {}): MachineView {
  return {
    id: "m1",
    workspaceId: "ws",
    nodeId: "machine-m1",
    name: "Machine 497b1373",
    provider: "docker",
    size: "large",
    state: "ready",
    stateVersion: 1,
    generation: 1,
    desiredState: "ready",
    lastActiveAt: "2026-12-11T11:59:00Z",
    createdAt: "2026-12-11T10:00:00Z",
    updatedAt: "2026-12-11T11:59:00Z",
    displayStatus: "idle",
    activeLeases: [],
    sleepsAtMs: NOW + 92_000,
    ...extra,
  };
}

function sampleMetric(secOffset: number, cpu: number): MachineMetricSample {
  return {
    time: new Date(NOW + secOffset * 1000).toISOString(),
    machineId: "m1",
    nodeId: "machine-m1",
    cpuPercent: cpu,
    memUsedBytes: Math.round(0.5 * GIB),
    memLimitBytes: Math.round(15.6 * GIB),
    diskUsedBytes: 8 * GIB,
    diskTotalBytes: 64 * GIB,
    processes: 12,
    oomKills: 0,
    netRxBytes: 0,
    netTxBytes: 0,
  };
}

describe("target-footer-model", () => {
  test("formats full and compact machine specs", () => {
    const large = { label: "Large", vcpu: 4, memoryGb: 16, diskGb: 64 };
    assert.equal(formatMachineFullSpec(large), "4 vCPU · 16 GB · 64 GB disk");
    assert.equal(formatMachineRowSpec(large), "Large · 4 vCPU · 16 GB · 64 GB");
    assert.equal(formatMachineRowSpec(undefined, "large"), "Large");
  });

  test("formats GiB usage pairs cleanly", () => {
    assert.equal(formatGiBOf(0.5 * GIB, 15.6 * GIB), "0.5 of 15.6 GB");
    assert.equal(formatGiBOf(8 * GIB, 64 * GIB), "8 of 64 GB");
    assert.equal(formatGiBOf(0.05 * GIB, 3 * GIB), "0.05 of 3 GB");
    assert.equal(formatGiBOf(0, 64 * GIB), "0 of 64 GB");
  });

  test("footer trigger prioritizes live turn machineStatus over steady machine status", () => {
    const m = sampleMachine({ displayStatus: "waking", state: "waking" });
    const setup = resolveCloudFooterTrigger(m, { stage: "setup" });
    assert.equal(setup.label, "Running setup…");
    assert.equal(setup.shimmer, true);

    const custom = resolveCloudFooterTrigger(m, {
      stage: "setup",
      message: "Cloning repositories",
    });
    assert.equal(custom.label, "Cloning repositories");
    assert.equal(custom.shimmer, true);

    const awake = resolveCloudFooterTrigger(
      sampleMachine({ displayStatus: "active" }),
      { stage: "ready" },
    );
    assert.equal(awake.label, "Awake");
    assert.equal(awake.shimmer, false);

    const sleeping = resolveCloudFooterTrigger(
      sampleMachine({ displayStatus: "sleeping", state: "sleeping" }),
    );
    assert.equal(sleeping.label, "Sleeping");
  });

  test("popover status shows live countdowns, keep-awake, running, and setup stage", () => {
    const idle = resolveCloudPopoverStatus(sampleMachine(), NOW);
    assert.equal(idle.badgeLabel, "Awake");
    assert.equal(idle.detailLine, "Awake · idle · sleeps in 1m 32s");

    const running = resolveCloudPopoverStatus(
      sampleMachine({ displayStatus: "active" }),
      NOW,
      { isStreaming: true },
    );
    assert.equal(running.badgeLabel, "Awake");
    assert.equal(running.detailLine, "Awake · running");

    const setup = resolveCloudPopoverStatus(
      sampleMachine({ displayStatus: "active" }),
      NOW,
      { turnMachineStatus: { stage: "setup" } },
    );
    assert.equal(setup.badgeLabel, "Awake");
    assert.equal(setup.detailLine, "Awake · running setup…");
    assert.equal(setup.detailShimmer, true);

    const err = resolveCloudPopoverStatus(
      sampleMachine({ displayStatus: "error", state: "error", error: "docker unavailable" }),
      NOW,
    );
    assert.equal(err.badgeLabel, "Error");
    assert.equal(err.isError, true);
    assert.equal(err.detailLine, "docker unavailable");
  });

  test("combineMachineSamples merges, deduplicates by second, sorts, and caps length", () => {
    const series = [sampleMetric(20, 4), sampleMetric(10, 2), sampleMetric(30, 8)];
    const latest = sampleMetric(30, 12); // same second overrides older sample
    const merged = combineMachineSamples(series, latest, 2);
    assert.equal(merged.length, 2);
    assert.equal(merged[0]?.cpuPercent, 4);
    assert.equal(merged[1]?.cpuPercent, 12);
  });
});
