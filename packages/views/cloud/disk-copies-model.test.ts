import { describe, expect, test } from "bun:test";
import type { CloudDiskCopy } from "@ton618/core";
import { cloudTimeline } from "./cloud-model";
import { copyLines } from "./disk-copies-model";

const at = new Date(2026, 11, 25, 1, 30).toISOString();
const COPY: CloudDiskCopy = { id: "sav_1", at, bytes: 2048, complete: true, threads: [{ id: "t1", code: "TH-1", title: "One" }] };

describe("a copy of a sandbox's files", () => {
  test("a complete one of one thread says only when it was made", () => {
    expect(copyLines(COPY)).toEqual({ title: "/workspace as of Dec 25, 01:30", state: undefined, notes: [] });
  });
  test("one without the secret files in its commits is not complete, and says that the commits are there", () => {
    const { state, notes } = copyLines({ ...COPY, complete: false, emptied: [".env in app"], emptiedCount: 1 });
    expect(state).toBe("not complete");
    expect(notes).toEqual(["Every commit is in it, but not the content of .env in app"]);
  });
  test("a doubt alone says maybe", () => {
    expect(copyLines({ ...COPY, complete: false, doubts: ["app has a submodule"] }).state).toBe("maybe not complete");
  });
  test("it names what is missing, whose work it has and until when it is kept", () => {
    const threads = [...COPY.threads, { id: "t2", code: "TH-2", title: "Two" }];
    const { notes } = copyLines({
      ...COPY, complete: false, notSaved: [".env", "a.pem", "b.pem"], notSavedCount: 60, doubts: ["app has a submodule"], threads, keptUntil: new Date(2027, 0, 24, 1, 30).toISOString(),
    });
    expect(notes).toEqual(["Not in it: .env, a.pem, b.pem and 57 more", "Maybe not complete: app has a submodule", "Work of TH-1, TH-2", "Kept until Jan 24, 01:30"]);
  });
});

test("the timeline names a copy and why there is none", () => {
  const ev = (id: number, type: string, data: Record<string, unknown>) => ({ id, sandboxId: "sbx_1", type, at, data });
  const rows = cloudTimeline([
    ev(1, "disk_copied", { bytes: 2048, complete: false, not_saved: [".env"], not_saved_count: 1 }),
    ev(3, "disk_copied", { bytes: 2048, complete: false, emptied: [".env in app"], emptied_count: 1 }),
    ev(2, "copy_failed", { error: "the work is larger than a save may be" }),
  ] as never);
  expect(rows[0]).toMatchObject({ label: "Files copied", detail: "2.0 KB · not complete · not in it: .env" });
  expect(rows.find((r) => r.detail?.includes("commits"))).toMatchObject({ label: "Files copied", detail: "2.0 KB · not complete · commits without the content of .env in app" });
  expect(rows.find((r) => r.label.startsWith("Couldn't"))).toMatchObject({ label: "Couldn't copy its files", detail: "the work is larger than a save may be" });
});
