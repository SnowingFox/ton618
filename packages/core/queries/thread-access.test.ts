import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { FULL_THREAD_ACCESS, isReadOnlyError, threadAccess } from "./thread-access";

const thread = { createdByUserId: "u-creator", editorUserIds: ["u-editor"] };

describe("threadAccess (TON-116)", () => {
  it("the creator can do everything", () => {
    const a = threadAccess(thread, { kind: "user", userId: "u-creator", role: "member" });
    assert.deepEqual(
      [a.canEdit, a.canShare, a.canDelete, a.canArchive, a.isCreator, a.isEditor],
      [true, true, true, true, true, false],
    );
  });

  it("an editor edits and archives but cannot share or delete", () => {
    const a = threadAccess(thread, { kind: "user", userId: "u-editor", role: "member" });
    assert.deepEqual([a.canEdit, a.canShare, a.canDelete, a.canArchive, a.isEditor], [true, false, false, true, true]);
  });

  it("any other member is read-only", () => {
    const a = threadAccess(thread, { kind: "user", userId: "u-viewer", role: "member" });
    assert.deepEqual([a.canEdit, a.canShare, a.canDelete, a.canArchive], [false, false, false, false]);
  });

  it("workspace owners/admins moderate (share, archive, delete) but do not edit", () => {
    for (const role of ["owner", "admin"] as const) {
      const a = threadAccess(thread, { kind: "user", userId: "u-admin", role });
      assert.deepEqual([a.canEdit, a.canShare, a.canDelete, a.canArchive], [false, true, true, true], role);
    }
  });

  it("local mode: the local owner's own threads stay fully editable", () => {
    const a = threadAccess({ createdByUserId: "local-owner" }, { kind: "local_owner", userId: "local-owner", role: "owner" });
    assert.equal(a.canEdit, true);
  });

  it("unknown caller or ownerless thread: everything allowed (server decides)", () => {
    assert.deepEqual(threadAccess(thread, undefined), FULL_THREAD_ACCESS);
    assert.equal(threadAccess({}, { kind: "user", userId: "u-viewer", role: "member" }).canEdit, true);
  });

  it("recognizes the read_only API error", () => {
    assert.equal(isReadOnlyError({ code: "read_only", status: 403 }), true);
    assert.equal(isReadOnlyError({ code: "forbidden" }), false);
    assert.equal(isReadOnlyError(new Error("x")), false);
  });
});
