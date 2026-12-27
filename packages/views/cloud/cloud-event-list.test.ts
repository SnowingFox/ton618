import { expect, test } from "bun:test";
import { newestFirst } from "./cloud-event-list";
import { cloudTimeline, cloudTurns } from "./cloud-model";

const at = (day: number, hour: number) => new Date(2026, 11, day, hour).toISOString();
const ev = (id: number, type: string, when: string, more = {}) => ({ id, sandboxId: "s", type, at: when, ...more });

test("the newest event is on top, and each day stands above its newest one", () => {
  const rows = newestFirst(cloudTimeline([ev(1, "requested", at(18, 9)), ev(2, "created", at(18, 10)), ev(3, "paused", at(19, 9)), ev(4, "resumed", at(19, 11)), ev(5, "paused", at(20, 9))]));
  expect(rows.map((r) => r.id)).toEqual(["5", "4", "3", "2", "1"]);
  expect(rows.map((r) => Boolean(r.dayHeading))).toEqual([true, true, false, true, false]);
  expect(new Set(rows.map((r) => r.dayHeading).filter(Boolean)).size).toBe(3);
  expect(newestFirst(cloudTimeline([ev(1, "requested", at(18, 9)), ev(2, "created", at(18, 10))])).map((r) => r.dayHeading)).toEqual([undefined, undefined]);
});

test("a turn has the number that the server gives it, whichever events are there", () => {
  const events = [ev(61, "turn_started", at(18, 9), { turnId: "t7", turnNo: 7 }), ev(62, "turn_ended", at(18, 10), { turnId: "t7", turnNo: 7 }), ev(63, "turn_started", at(18, 11), { turnId: "t8", turnNo: 8 })];
  expect(cloudTimeline(events).map((r) => r.label)).toEqual(["Turn 7 started", "Turn 7 ended", "Turn 8 started"]);
  expect(cloudTurns(events).map((t) => t.index)).toEqual([8, 7]);
});
