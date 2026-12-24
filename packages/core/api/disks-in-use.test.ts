import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { Ton618ApiError } from "./client-transport";
import { deletionQuery, disksInUse } from "./disks-in-use";

const refused = (details: unknown) => new Ton618ApiError("no", { status: 409, code: "sandbox_has_work", details });

describe("the disks a refused deletion is about (TON-362)", () => {
  it("they go back exactly as they came", () => {
    const disks = [{ id: "sbx_1", use: 3, failure: 2 }, { id: "sbx_2", use: 1 }];
    const used = disksInUse(refused({ code: "sandbox_has_work", details: { disks } }));
    assert.deepEqual(used, disks);
    assert.deepEqual(deletionQuery({ disks: used! }), { disks: "sbx_1:3:2,sbx_2:1:0" });
  });
  it("a refusal without a list confirms nothing", () => {
    assert.deepEqual(disksInUse(refused(undefined)), []);
    assert.equal(deletionQuery({ disks: [] }), undefined);
    assert.deepEqual(deletionQuery({ save: true }), { save: "1" });
    assert.equal(deletionQuery(undefined), undefined);
  });
  it("any other error is not a question", () => {
    assert.equal(disksInUse(new Ton618ApiError("no", { status: 409, code: "conflict" })), null);
    assert.equal(disksInUse(new Error("offline")), null);
  });
});
