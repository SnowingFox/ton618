import { describe, expect, test } from "bun:test";
import type { ExecutionTarget, PairedDevice } from "@ton618/core";
import { ownComputers } from "./own-computers";

const target = (id: string, more: Partial<ExecutionTarget> = {}) => ({ id, nodeId: `n-${id}`, name: id, kind: "local", status: "online", ...more }) as ExecutionTarget;
const device = (id: string, more: Partial<PairedDevice> = {}) => ({ nodeId: `n-${id}`, name: id, kind: "device", access: "personal", ownerUserId: "u", online: true, ...more }) as PairedDevice;
const names = (targets: ExecutionTarget[], devices: PairedDevice[], user: string | undefined = "u") => ownComputers(targets, devices, user).map((t) => t.id);

describe("the computers on which a person may add a folder", () => {
  test("their own, also one they share, but none of somebody else", () => {
    const devices = [device("mine"), device("shared", { access: "shared" }), device("noas", { ownerUserId: "noa", access: "shared" }), device("team", { ownerUserId: undefined, kind: "pool" })];
    expect(names(["mine", "shared", "noas", "team"].map((id) => target(id)), devices)).toEqual(["mine", "shared"]);
  });

  test("the computer of a local server is no paired device; an SSH host without one isn't known to be theirs", () => {
    expect(names([target("local"), target("host", { kind: "ssh" })], [])).toEqual(["local"]);
  });

  test("none that was removed, and no cloud machine", () => {
    expect(names([target("old"), target("vm", { machineId: "m1" })], [device("old", { revokedAt: "2026-12-01T00:00:00Z" })])).toEqual([]);
  });

  test("online ones first, then the default one", () => {
    const targets = [target("a", { status: "offline" }), target("b"), target("c", { isDefault: true })];
    expect(names(targets, ["a", "b", "c"].map((id) => device(id)))).toEqual(["c", "b", "a"]);
  });

  test("nobody signed in owns a paired device", () => {
    expect(ownComputers([target("mine")], [device("mine")], undefined)).toEqual([]);
  });
});
