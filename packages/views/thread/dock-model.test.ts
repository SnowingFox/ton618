import { describe, expect, test } from "bun:test";
import { isPlanStale, resolvePlanDockState } from "./dock-model";

describe("resolvePlanDockState", () => {
  test("a new plan opens as a tray", () => {
    expect(resolvePlanDockState("p1", null, null)).toBe("open");
    expect(resolvePlanDockState(null, null, null)).toBe("hidden");
  });

  test("closing the tray leaves a pill; dismissing the pill hides it", () => {
    expect(resolvePlanDockState("p1", "p1", null)).toBe("pill");
    expect(resolvePlanDockState("p1", "p1", "p1")).toBe("hidden");
  });

  test("a different plan comes back even after the previous one was dismissed", () => {
    expect(resolvePlanDockState("p2", "p1", "p1")).toBe("open");
  });

  test("an approval or question tray shrinks the plan to its pill", () => {
    expect(resolvePlanDockState("p1", null, null, true)).toBe("pill");
    expect(resolvePlanDockState("p1", null, "p1", true)).toBe("hidden");
  });
});

describe("isPlanStale", () => {
  test("a plan on the newest turn is live", () => {
    expect(isPlanStale("t3", ["t1", "t2", "t3"])).toBe(false);
  });

  test("a later turn makes an undecided plan stale", () => {
    expect(isPlanStale("t1", ["t1", "t2", "t3"])).toBe(true);
  });

  test("unknown turns are not stale", () => {
    expect(isPlanStale("tx", ["t1"])).toBe(false);
  });
});
