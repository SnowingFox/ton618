import { describe, expect, test } from "bun:test";
import { Ton618ApiError, type Thread } from "@ton618/core";
import { sideThreadLoadFailure } from "./side-thread-load-error";
import { sideThreadRelation } from "./side-thread-relation";

const page = { id: "cap-1" };
const thread = (patch: Partial<Thread>) => ({ id: "th-2", ...patch }) as Thread;

describe("what a thread in the pane is to the page (TON-219)", () => {
  test("a side thread, a crew thread, or any other thread", () => {
    expect(sideThreadRelation(thread({ parentThreadId: "cap-1", captainId: "cap-1" }), page)).toBe("side");
    expect(sideThreadRelation(thread({ captainId: "cap-1" }), page)).toBe("crew");
    expect(sideThreadRelation(thread({ captainId: "cap-2" }), page)).toBe("other");
    expect(sideThreadRelation(thread({ isCaptain: true }), page)).toBe("other");
  });

  test("another thread's side thread is not a side thread of this page", () => {
    expect(sideThreadRelation(thread({ parentThreadId: "th-9" }), page)).toBe("other");
  });

  test("an unknown thread is nothing yet, so the pane never names a wrong owner", () => {
    expect(sideThreadRelation(undefined, page)).toBeUndefined();
  });
});

describe("a pane without its thread", () => {
  const filled = { turnOrder: ["t1"] };
  const refused = (status: number) => new Ton618ApiError("thread not found", { status, code: "not_found" });

  test("403 and 404 are final, whatever is cached", () => {
    for (const status of [403, 404]) {
      expect(sideThreadLoadFailure(refused(status), filled, undefined)).toBe("unavailable");
    }
  });

  test("an archived thread is unavailable, even with its messages loaded", () => {
    expect(sideThreadLoadFailure(null, filled, thread({ archived: true }))).toBe("archived");
    expect(sideThreadLoadFailure(null, filled, thread({ archived: false }))).toBeNull();
  });

  test("another error gives way to content already on screen", () => {
    expect(sideThreadLoadFailure(new Error("offline"), filled, undefined)).toBeNull();
    expect(sideThreadLoadFailure(new Error("offline"), undefined, undefined)).toBe("failed");
  });
});
