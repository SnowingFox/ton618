import { describe, expect, test } from "bun:test";
import { GalaxiaApiError } from "@galaxia/core";
import { planDecisionErrorOutcome } from "./plan-decision";

describe("planDecisionErrorOutcome", () => {
  test("never shows the raw 'a turn is already active' server error (TON-92)", () => {
    const err = new GalaxiaApiError("a turn is already active on this thread", {
      status: 409,
      code: "turn_already_active",
    });
    const out = planDecisionErrorOutcome(err);
    expect(out.kind).toBe("notice");
    if (out.kind === "notice") {
      expect(out.message).not.toContain("a turn is already active");
      expect(out.message).toContain("Another turn is running");
    }
  });

  test("a plan decided twice is silent", () => {
    const err = new GalaxiaApiError("plan already decided", { status: 409, code: "plan_already_decided" });
    expect(planDecisionErrorOutcome(err)).toEqual({ kind: "silent" });
  });

  test("unknown errors get calm copy, not the raw message", () => {
    const out = planDecisionErrorOutcome(new Error("pq: deadlock detected"));
    expect(out).toEqual({ kind: "notice", message: "Couldn't apply your decision on the plan. Try again." });
  });
});
