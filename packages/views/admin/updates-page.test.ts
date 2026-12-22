import { describe, expect, test } from "bun:test";
import type { TurnHold } from "@ton618/core";
import { turnHoldSummary } from "./updates-page";

const OFF: TurnHold = { active: false, runningTurns: 0, awaitingPerson: 0, waitingMessages: 0, waitingThreads: 0 };
const at = (h: number, m: number) => new Date(2026, 11, 22, h, m).toISOString();

describe("turnHoldSummary (TON-386)", () => {
  test("says when an update can be installed", () => {
    const on = { ...OFF, active: true, heldUntil: at(18, 45) };
    expect(turnHoldSummary({ ...on, runningTurns: 2 })).toBe("New turns are held until 18:45. Wait until no turn runs before you install the update.");
    expect(turnHoldSummary(on)).toBe("New turns are held until 18:45. No turn is running: you can install the update.");
  });
  test("says what happened after it", () => {
    expect(turnHoldSummary(OFF)).toBe("New turns start normally.");
    expect(turnHoldSummary({ ...OFF, waitingMessages: 3 })).toContain("a few at a time");
    expect(turnHoldSummary({ ...OFF, endedReason: "expired", endedAt: at(18, 45) })).toContain("ended by itself at 18:45");
  });
});
