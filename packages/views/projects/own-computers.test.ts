import { describe, expect, test } from "bun:test";
import type { ExecutionTarget, PairedDevice } from "@ton618/core";
import { ownComputers, sharedComputers } from "./own-computers";

const target = (id: string, more: Partial<ExecutionTarget> = {}) => ({ id, nodeId: `n-${id}`, name: id, kind: "local", status: "online", ...more }) as ExecutionTarget;
const device = (id: string, more: Partial<PairedDevice> = {}) => ({ nodeId: `n-${id}`, name: id, kind: "device", access: "personal", ownerUserId: "u", online: true, ...more }) as PairedDevice;
const names = (targets: ExecutionTarget[], devices: PairedDevice[], user: string | undefined = "u", embedded = true) => ownComputers(targets, devices, user, embedded).map((t) => t.id);

describe("the computers on which a person may add a folder", () => {
  test("their own, also one they share, but none of somebody else", () => {
    const devices = [device("mine"), device("shared", { access: "shared" }), device("noas", { ownerUserId: "noa", access: "shared" }), device("team", { ownerUserId: undefined, kind: "pool" })];
    expect(names(["mine", "shared", "noas", "team"].map((id) => target(id)), devices)).toEqual(["mine", "shared"]);
  });

  test("the computer that a local server runs on is theirs, and on a server for many people it is nobody's", () => {
    expect(names([target("local-target"), target("host", { kind: "ssh" })], [])).toEqual(["local-target"]);
    expect(names([target("local-target")], [], "u", false)).toEqual([]);
  });

  test("a computer whose device isn't known yet can be somebody else's", () => {
    expect(names([target("tgt-new")], [])).toEqual([]);
  });

  test("none that was removed, and no cloud machine", () => {
    expect(names([target("old"), target("vm", { machineId: "m1" })], [device("old", { revokedAt: "2026-12-01T00:00:00Z" })])).toEqual([]);
  });

  test("online ones first, then the default one", () => {
    const targets = [target("a", { status: "offline" }), target("b"), target("c", { isDefault: true })];
    expect(names(targets, ["a", "b", "c"].map((id) => device(id)))).toEqual(["c", "b", "a"]);
  });

  test("nobody signed in owns a paired device", () => {
    expect(ownComputers([target("mine")], [device("mine")], undefined, true)).toEqual([]);
  });

  test("the shared ones are all others that can be used, and none twice", () => {
    const targets = [target("mine"), target("noas"), target("off", { status: "offline" }), target("vm", { machineId: "m1" }), target("old"), target("new")];
    const devices = [device("mine"), device("noas", { ownerUserId: "noa", access: "shared" }), device("off", { ownerUserId: "noa", access: "shared" }), device("old", { ownerUserId: "noa", revokedAt: "2026-12-01T00:00:00Z" })];
    expect(sharedComputers(targets, devices, ownComputers(targets, devices, "u", false)).map((t) => t.id)).toEqual(["new", "noas", "off"]);
  });
});
