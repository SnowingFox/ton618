import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { createEmptyThreadStreamState } from "./thread-stream-state";
import { reduceThreadEvent } from "./thread-stream-reducer";
import type { StreamEvent } from "../protocol/events";

const TURN = "turn_1";
const TS = "2026-12-22T10:00:00.000Z";

describe("a turn whose device lost its connection (TON-374)", () => {
  it("shows it until the device is back and keeps the background-task count", () => {
    let state = createEmptyThreadStreamState("thread_1");
    let seq = 0;
    const apply = (event: StreamEvent) => {
      state = reduceThreadEvent(state, ++seq, TS, event);
      return state.turnsById[TURN]!;
    };
    apply({ type: "turn_started", turnId: TURN });
    apply({ type: "turn_waiting", turnId: TURN, waitingOn: 2 });
    let turn = apply({ type: "turn_waiting", turnId: TURN, waitingOn: 2, reconnecting: true });
    assert.equal(turn.reconnecting, true);
    assert.equal(turn.waitingOnTasks, 2);
    turn = apply({ type: "turn_waiting", turnId: TURN, waitingOn: 2, reconnecting: false });
    assert.equal(turn.reconnecting, undefined);
    assert.equal(turn.waitingOnTasks, 2);
    apply({ type: "turn_waiting", turnId: TURN, reconnecting: true });
    turn = apply({ type: "turn_failed", turnId: TURN, message: "gone" });
    assert.equal(turn.reconnecting, undefined, "a finished turn waits for nothing");
  });
});
