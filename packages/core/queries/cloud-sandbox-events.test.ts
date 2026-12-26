import { expect, test } from "bun:test";
import type { CloudSandboxEvent } from "../protocol/cloud";
import { continueEvents } from "./cloud-sandbox-events";

const run = (from: number, to: number, older?: string, type = "x") => ({
  events: Array.from({ length: to - from + 1 }, (_, i) => ({ id: from + i, sandboxId: "s", type, at: "" }) as CloudSandboxEvent),
  older,
});
const ids = (r: ReturnType<typeof continueEvents>) => r && [r.events.map((e) => e.id).join(" "), r.older];

test("new events go on the end of what was read", () => {
  expect(ids(continueEvents(run(1, 6), run(5, 8, "5")))).toEqual(["1 2 3 4 5 6 7 8", undefined]);
  expect(ids(continueEvents(run(3, 6, "3"), run(3, 6, "3")))).toEqual(["3 4 5 6", "3"]);
  expect(continueEvents(run(1, 6), run(5, 8, "5", "newer"))?.events[4]?.type).toBe("newer");
});

test("a gap between them is no run", () => {
  expect(continueEvents(run(1, 6), run(8, 9, "8"))).toBeUndefined();
  expect(continueEvents(undefined, run(1, 2))).toBeUndefined();
  expect(continueEvents(run(1, 2), run(1, 0))).toBeUndefined();
  expect(ids(continueEvents(run(4, 6, "4"), run(1, 9)))).toEqual(["1 2 3 4 5 6 7 8 9", "4"]); // the newest are all there are
});
