import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type {
  DevicePairing,
  Environment,
  MachineDetail,
  Prebuild,
} from "../protocol/machines";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import {
  applyPairingToList,
  ingestMachine,
  mergeMachine,
  removeMachineFromList,
  replaceOptimisticMachine,
  upsertMachineInList,
  upsertPrebuildInList,
  type MachineView,
} from "./machines-cache";

const NOW = Date.parse("2026-12-11T12:00:00Z");

function machine(id: string, extra: Partial<MachineDetail> = {}): MachineDetail {
  return {
    id,
    workspaceId: "ws",
    nodeId: `machine-${id}`,
    name: id,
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
    ...extra,
  };
}

function prebuild(id: string, extra: Partial<Prebuild> = {}): Prebuild {
  return {
    id,
    environmentId: "env1",
    envVersion: 1,
    buildKey: id,
    provider: "docker",
    sizeTier: "64",
    status: "building",
    isCurrent: false,
    trigger: "manual",
    durationMs: 0,
    createdAt: "2026-12-11T11:00:00Z",
    ...extra,
  };
}

function pairing(id: string, status: DevicePairing["status"]): DevicePairing {
  return {
    id,
    code: "ABCD-1234",
    hostname: "box",
    os: "linux",
    arch: "arm64",
    requestedName: "box",
    kind: "device",
    status,
    expiresAt: "2026-12-11T12:10:00Z",
    createdAt: "2026-12-11T12:00:00Z",
  };
}

describe("machine cache reducers", () => {
  test("ingestMachine pins sleepsInSeconds to a wall-clock deadline", () => {
    assert.equal(ingestMachine(machine("a", { sleepsInSeconds: 90 }), NOW).sleepsAtMs, NOW + 90_000);
    assert.equal(ingestMachine(machine("a", { sleepsInSeconds: null }), NOW).sleepsAtMs, null);
    assert.equal(ingestMachine(machine("a"), NOW).sleepsAtMs, null);
  });

  test("a lighter list payload never wipes detail-only fields", () => {
    const prev: MachineView = {
      ...machine("a"),
      checkpoints: [
        {
          id: "cp1",
          machineId: "a",
          kind: "portable",
          generation: 1,
          reason: "idle",
          sizeBytes: 1,
          fileCount: 1,
          status: "committed",
          createdAt: "2026-12-11T11:00:00Z",
        },
      ],
    };
    const merged = mergeMachine(prev, ingestMachine(machine("a", { state: "sleeping" }), NOW));
    assert.equal(merged.state, "sleeping");
    assert.equal(merged.checkpoints?.length, 1);
  });

  test("server-cleared omitempty fields such as error disappear on merge", () => {
    const prev: MachineView = {
      ...machine("a", { state: "error", displayStatus: "error", error: "the machine's daemon did not connect within 10m0s" }),
      threadIds: ["t1"],
    };
    const next = ingestMachine(machine("a", { state: "booting", displayStatus: "starting" }), NOW);
    const merged = mergeMachine(prev, next);
    assert.equal(merged.state, "booting");
    assert.equal(merged.error, undefined);
    assert.deepEqual(merged.threadIds, ["t1"]);
  });

  test("upsert keeps positions (stable ordering) and appends new rows", () => {
    const list = [ingestMachine(machine("a")), ingestMachine(machine("b"))];
    const updated = upsertMachineInList(list, ingestMachine(machine("a", { name: "renamed" })))!;
    assert.deepEqual(updated.map((m) => m.id), ["a", "b"]);
    assert.equal(updated[0]?.name, "renamed");
    const appended = upsertMachineInList(updated, ingestMachine(machine("c")))!;
    assert.deepEqual(appended.map((m) => m.id), ["a", "b", "c"]);
  });

  test("project-scoped lists drop rows of other projects", () => {
    const list = [ingestMachine(machine("a", { projectId: "p1" }))];
    assert.deepEqual(upsertMachineInList(list, ingestMachine(machine("b", { projectId: "p2" })), "p1")!.map((m) => m.id), ["a"]);
    assert.deepEqual(upsertMachineInList(list, ingestMachine(machine("a", { projectId: "p2" })), "p1"), []);
  });

  test("a deleted machine leaves the list", () => {
    const list = [ingestMachine(machine("a")), ingestMachine(machine("b"))];
    assert.deepEqual(upsertMachineInList(list, ingestMachine(machine("a", { state: "deleted" })))!.map((m) => m.id), ["b"]);
    assert.deepEqual(removeMachineFromList(list, "b")!.map((m) => m.id), ["a"]);
    assert.equal(removeMachineFromList(undefined, "b"), undefined);
  });

  test("the optimistic placeholder is replaced in place", () => {
    const placeholder: MachineView = { ...ingestMachine(machine("tmp", { displayStatus: "starting" })), optimistic: true };
    const list = [ingestMachine(machine("a")), placeholder, ingestMachine(machine("b"))];
    const real = ingestMachine(machine("new"));
    assert.deepEqual(replaceOptimisticMachine(list, "tmp", real)!.map((m) => m.id), ["a", "new", "b"]);
    // The WS event beat the HTTP response: the placeholder just disappears.
    const raced = [ingestMachine(machine("a")), placeholder, ingestMachine(machine("new"))];
    assert.deepEqual(replaceOptimisticMachine(raced, "tmp", real)!.map((m) => m.id), ["a", "new"]);
    assert.deepEqual(replaceOptimisticMachine(list, "tmp", null)!.map((m) => m.id), ["a", "b"]);
  });

  test("prebuild history: new first, updates keep the log, a new current demotes the old one", () => {
    const list = [prebuild("old", { status: "ready", isCurrent: true, log: "old log" })];
    const withNew = upsertPrebuildInList(list, prebuild("new", { status: "ready", isCurrent: true }))!;
    assert.deepEqual(withNew.map((p) => [p.id, p.isCurrent]), [
      ["new", true],
      ["old", false],
    ]);
    const updated = upsertPrebuildInList(withNew, prebuild("old", { status: "superseded" }))!;
    assert.equal(updated[1]?.status, "superseded");
    assert.equal(updated[1]?.log, "old log");
  });

  test("pairing list keeps only pending requests", () => {
    const list = [pairing("p1", "pending")];
    assert.deepEqual(applyPairingToList(list, pairing("p2", "pending"))!.map((p) => p.id), ["p1", "p2"]);
    assert.deepEqual(applyPairingToList(list, pairing("p1", "approved")), []);
    assert.deepEqual(applyPairingToList(list, pairing("p1", "expired")), []);
  });
});

describe("applyWorkspaceEventToQueryClient (machines)", () => {
  function client() {
    return new QueryClient({ defaultOptions: { queries: { retry: false } } });
  }

  test("machine.updated writes the list and the detail", () => {
    const qc = client();
    qc.setQueryData(queryKeys.machines.list(), [ingestMachine(machine("a"))]);
    qc.setQueryData(queryKeys.machines.list("p1"), []);
    applyWorkspaceEventToQueryClient(qc, {
      type: "machine.updated",
      machineId: "a",
      machine: machine("a", { state: "sleeping", displayStatus: "sleeping" }),
    });
    assert.equal(qc.getQueryData<MachineView[]>(queryKeys.machines.list())?.[0]?.displayStatus, "sleeping");
    assert.equal(qc.getQueryData<MachineView>(queryKeys.machines.detail("a"))?.state, "sleeping");
    // A machine outside project p1 stays out of p1's list.
    assert.deepEqual(qc.getQueryData<MachineView[]>(queryKeys.machines.list("p1")), []);
  });

  test("machine.updated adds a new machine to an unscoped list", () => {
    const qc = client();
    qc.setQueryData(queryKeys.machines.list(), [ingestMachine(machine("a"))]);
    applyWorkspaceEventToQueryClient(qc, {
      type: "machine.updated",
      machineId: "b",
      machine: machine("b", { displayStatus: "starting", state: "provisioning" }),
    });
    assert.deepEqual(qc.getQueryData<MachineView[]>(queryKeys.machines.list())?.map((m) => m.id), ["a", "b"]);
  });

  test("machine.deleted removes the row and the detail", () => {
    const qc = client();
    qc.setQueryData(queryKeys.machines.list(), [ingestMachine(machine("a")), ingestMachine(machine("b"))]);
    qc.setQueryData(queryKeys.machines.detail("a"), ingestMachine(machine("a")));
    applyWorkspaceEventToQueryClient(qc, { type: "machine.deleted", machineId: "a" });
    assert.deepEqual(qc.getQueryData<MachineView[]>(queryKeys.machines.list())?.map((m) => m.id), ["b"]);
    assert.equal(qc.getQueryData(queryKeys.machines.detail("a")), undefined);
  });

  test("prebuild.updated updates history and the environment's current prebuild", () => {
    const qc = client();
    const env: Environment = {
      id: "env1",
      workspaceId: "ws",
      projectId: "p1",
      name: "env",
      currentVersion: 2,
      prebuildEnabled: true,
      source: "app",
      spec: { format_version: 1, repositories: [], prebuild: { enabled: true } },
      createdAt: "2026-12-11T10:00:00Z",
      updatedAt: "2026-12-11T10:00:00Z",
    };
    qc.setQueryData(queryKeys.environments.project("p1"), env);
    qc.setQueryData(queryKeys.environments.prebuilds("env1"), [prebuild("pb1")]);
    applyWorkspaceEventToQueryClient(qc, {
      type: "prebuild.updated",
      environmentId: "env1",
      prebuild: prebuild("pb1", { status: "ready", isCurrent: true, durationMs: 61_000 }),
    });
    assert.equal(qc.getQueryData<Prebuild[]>(queryKeys.environments.prebuilds("env1"))?.[0]?.status, "ready");
    assert.equal(qc.getQueryData<Environment>(queryKeys.environments.project("p1"))?.currentPrebuild?.id, "pb1");
  });

  test("device.pairing adds pending requests and drops decided ones", () => {
    const qc = client();
    qc.setQueryData(queryKeys.devices.pairings(), []);
    applyWorkspaceEventToQueryClient(qc, { type: "device.pairing", pairing: pairing("p1", "pending") });
    assert.deepEqual(qc.getQueryData<DevicePairing[]>(queryKeys.devices.pairings())?.map((p) => p.id), ["p1"]);
    applyWorkspaceEventToQueryClient(qc, { type: "device.pairing", pairing: pairing("p1", "approved") });
    assert.deepEqual(qc.getQueryData<DevicePairing[]>(queryKeys.devices.pairings()), []);
  });
});
