import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { Project } from "../protocol/targets";
import { upsertProjectInList } from "./index";

const project = (id: string, name = id): Project =>
  ({ id, name, cwd: "", targetId: "", createdAt: "", updatedAt: "" }) as Project;

describe("upsertProjectInList (TON-139)", () => {
  it("appends a created project so pickers can select it before the refetch", () => {
    const next = upsertProjectInList([project("a")], project("b"));
    assert.deepEqual(next?.map((p) => p.id), ["a", "b"]);
  });

  it("replaces a project already in the list", () => {
    const next = upsertProjectInList([project("a", "old")], project("a", "new"));
    assert.deepEqual(next?.map((p) => p.name), ["new"]);
  });

  it("leaves an unloaded list unloaded", () => {
    assert.equal(upsertProjectInList(undefined, project("a")), undefined);
  });
});
