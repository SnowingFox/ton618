import { describe, expect, test } from "bun:test";
import type { TurnHold } from "@ton618/core";
import { turnHoldSummary } from "./updates-page";

const OFF: TurnHold = { active: false, ready: false, runningTurns: 0, awaitingPerson: 0, startingSandboxes: 0, waitingMessages: 0, waitingThreads: 0 };
const time = (h: number, m: number) => new Date(2026, 11, 22, h, m).getTime();
const at = (h: number, m: number) => new Date(time(h, m)).toISOString();
const NOW = time(18, 30);
const ON: TurnHold = { ...OFF, active: true, startedBy: "Sam", heldUntil: at(18, 45) };
const now = (hold: TurnHold, check = {}) => turnHoldSummary(hold, { now: NOW, checkedAt: NOW - 1000, failed: false, ...check });

describe("turnHoldSummary (TON-386)", () => {
  test("says when an update can be installed", () => {
    expect(now({ ...ON, ready: true })).toBe("Sam holds new turns until 18:45. No turn is running: you can install the update.");
    expect(now({ ...ON, runningTurns: 2 })).toContain("Wait until no turn runs");
    expect(now({ ...ON, startingSandboxes: 1 })).toContain("A sandbox is starting");
  });
  test("says who holds and why when it was a script", () => {
    expect(now({ ...ON, startedBy: "deploy script", reason: "install 1.4.2" })).toStartWith("deploy script holds new turns until 18:45 (install 1.4.2).");
  });
  test("never recommends the update on an answer that may be old", () => {
    const ready = { ...ON, ready: true };
    for (const check of [{ failed: true }, { checkedAt: NOW - 60_000 }, { now: time(18, 45), checkedAt: time(18, 45) }, { now: time(18, 46), checkedAt: time(18, 46), failed: true }]) {
      expect(now(ready, check)).not.toContain("you can install");
    }
    expect(now(ready, { now: time(18, 45), checkedAt: time(18, 45) })).toContain("This hold is over");
    expect(now(ready, { failed: true })).toContain("Don't install the update");
  });
  test("says what happened after it", () => {
    expect(now(OFF)).toBe(""); // nothing to do, nothing to say
    expect(now({ ...OFF, waitingMessages: 3 })).toContain("a few at a time");
    expect(now({ ...OFF, endedReason: "expired", endedAt: at(18, 45) })).toContain("ended by itself at 18:45");
  });
});
