import { describe, expect, test } from "bun:test";
import { filterMyThreads, isMyThread, type ThreadViewer } from "./thread-ownership";

const ME: ThreadViewer = { kind: "user", userId: "u-me" };
const LOCAL: ThreadViewer = { kind: "local_owner", userId: "local-owner" };

describe("isMyThread", () => {
  test("the creator owns the thread", () => {
    expect(isMyThread({ createdByUserId: "u-me" }, ME)).toBe(true);
  });

  test("an editor counts as mine", () => {
    expect(isMyThread({ createdByUserId: "u-mate", editorUserIds: ["u-x", "u-me"] }, ME)).toBe(true);
  });

  test("a teammate's thread is not mine, shared or not", () => {
    expect(isMyThread({ createdByUserId: "u-mate" }, ME)).toBe(false);
    expect(isMyThread({ createdByUserId: "u-mate", editorUserIds: ["u-x"] }, ME)).toBe(false);
  });

  test("a thread without a creator belongs to the local owner only", () => {
    expect(isMyThread({ createdByUserId: "" }, LOCAL)).toBe(true);
    expect(isMyThread({}, LOCAL)).toBe(true);
    expect(isMyThread({ createdByUserId: "" }, ME)).toBe(false);
  });

  test("the local owner still doesn't own a teammate's thread", () => {
    expect(isMyThread({ createdByUserId: "u-mate" }, LOCAL)).toBe(false);
    expect(isMyThread({ createdByUserId: "local-owner" }, LOCAL)).toBe(true);
  });

  test("a viewer without a user id owns nothing with a creator", () => {
    expect(isMyThread({ createdByUserId: "u-mate" }, { kind: "user" })).toBe(false);
  });

  test("an unknown viewer filters nothing", () => {
    expect(isMyThread({ createdByUserId: "u-mate" }, undefined)).toBe(true);
    expect(isMyThread({ createdByUserId: "u-mate" }, null)).toBe(true);
  });
});

describe("filterMyThreads", () => {
  const threads = [
    { id: "a", createdByUserId: "u-me" },
    { id: "b", createdByUserId: "u-mate" },
    { id: "c", createdByUserId: "u-mate", editorUserIds: ["u-me"] },
  ];

  test("keeps mine in order", () => {
    expect(filterMyThreads(threads, ME).map((t) => t.id)).toEqual(["a", "c"]);
  });

  test("creatorOnly (the sidebar) drops threads I only edit", () => {
    expect(filterMyThreads(threads, ME, { creatorOnly: true }).map((t) => t.id)).toEqual(["a"]);
    expect(isMyThread({ createdByUserId: "u-mate", editorUserIds: ["u-me"] }, ME, { creatorOnly: true })).toBe(false);
    expect(isMyThread({ createdByUserId: "" }, { kind: "local_owner" }, { creatorOnly: true })).toBe(true);
  });

  test("returns the same array when nothing is dropped (memo-friendly)", () => {
    const mine = threads.filter((t) => t.id !== "b");
    expect(filterMyThreads(mine, ME)).toBe(mine);
    expect(filterMyThreads(threads, undefined)).toBe(threads);
  });
});
