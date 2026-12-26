import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { CloudSandboxEvent } from "../protocol/cloud";
import { continueEvents } from "./cloud-sandbox-events";

const run = (from: number, to: number, older?: string, type = "x") => ({
  events: Array.from({ length: to - from + 1 }, (_, i) => ({ id: from + i, sandboxId: "s", type, at: "" }) as CloudSandboxEvent),
  older,
});
const ids = (r: ReturnType<typeof continueEvents>) => r && [r.events.map((e) => e.id).join(" "), r.older];

describe("continueEvents", () => {
  it("puts new events on the end of what was read", () => {
    assert.deepEqual(ids(continueEvents(run(1, 6), run(5, 8, "5"))), ["1 2 3 4 5 6 7 8", undefined]);
    assert.deepEqual(ids(continueEvents(run(3, 6, "3"), run(3, 6, "3"))), ["3 4 5 6", "3"]);
    assert.equal(continueEvents(run(1, 6), run(5, 8, "5", "newer"))?.events[4]?.type, "newer");
  });

  it("makes no run of two with a gap between them", () => {
    assert.equal(continueEvents(run(1, 6), run(8, 9, "8")), undefined);
    assert.equal(continueEvents(undefined, run(1, 2)), undefined);
    assert.equal(continueEvents(run(1, 2), run(1, 0)), undefined);
    assert.deepEqual(ids(continueEvents(run(4, 6, "4"), run(1, 9))), ["1 2 3 4 5 6 7 8 9", "4"]); // the newest are all there are
  });
});
