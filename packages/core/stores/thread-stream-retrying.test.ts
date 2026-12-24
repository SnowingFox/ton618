import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { StreamEvent } from "../protocol/events";
import type { ThreadDetail } from "../protocol/targets";
import { hydrateThreadState } from "./thread-stream-hydration";
import { reduceThreadEvent } from "./thread-stream-reducer";
import { createEmptyThreadStreamState } from "./thread-stream-state";

const TURN = "turn_1";
const TS = "2026-12-24T10:00:00.000Z";
const WAIT = { retryAt: "2026-12-24T10:10:00.000Z", retryAfterMs: 600_000, errorStatus: 429 };

describe("a turn whose model provider asks to wait (TON-459)", () => {
  const run = () => {
    let state = createEmptyThreadStreamState("thread_1");
    let seq = 0;
    const apply = (event: StreamEvent) => {
      state = reduceThreadEvent(state, ++seq, TS, event);
      return state.turnsById[TURN]!;
    };
    apply({ type: "turn_started", turnId: TURN });
    return apply;
  };

  it("keeps the wait until the model answers, through everything else that is told", () => {
    const apply = run();
    let turn = apply({ type: "turn_retrying", turnId: TURN, ...WAIT });
    assert.equal(turn.retrying?.retryAt, WAIT.retryAt);
    assert.equal(turn.retrying?.retryAfterMs, 600_000);
    turn = apply({ type: "turn_waiting", turnId: TURN, waitingOn: 1 });
    assert.equal(turn.retrying?.retryAt, WAIT.retryAt);
    turn = apply({ type: "turn_waiting", turnId: TURN, waitingOn: 1, retrying: false });
    assert.equal(turn.retrying, undefined);
    assert.equal(turn.waitingOnTasks, 1);
  });

  it("shows a next try without a time after one with a time", () => {
    const apply = run();
    apply({ type: "turn_retrying", turnId: TURN, ...WAIT });
    const turn = apply({ type: "turn_retrying", turnId: TURN, errorStatus: 503 });
    assert.equal(turn.retrying?.retryAt, undefined);
    assert.equal(turn.retrying?.errorStatus, 503);
  });

  it("follows the server when the page is loaded again", () => {
    const detail = (retrying?: Partial<typeof WAIT>) =>
      ({ thread: { id: "thread_1", status: "running" }, turns: [{ id: TURN, threadId: "thread_1", status: "running", userMessage: "go", startedAt: TS, retrying }], blocks: [], latestSeq: 0, liveActive: true, activeTurnId: TURN }) as unknown as ThreadDetail;
    const during = hydrateThreadState("thread_1", detail(WAIT), "connected");
    assert.equal(during.turnsById[TURN]?.retrying?.retryAt, WAIT.retryAt);
    const later = hydrateThreadState("thread_1", detail({ ...WAIT, retryAt: "2026-12-24T10:20:00.000Z" }), "connected", during);
    assert.equal(later.turnsById[TURN]?.retrying?.retryAt, "2026-12-24T10:20:00.000Z");
    assert.equal(hydrateThreadState("thread_1", detail(), "connected", later).turnsById[TURN]?.retrying, undefined);
    const limited = hydrateThreadState("thread_1", detail({ errorStatus: 429 }), "connected");
    const untimed = hydrateThreadState("thread_1", detail({ errorStatus: 503 }), "connected", limited);
    assert.equal(untimed.turnsById[TURN]?.retrying?.errorStatus, 503);
    assert.equal(hydrateThreadState("thread_1", detail(), "connected", untimed).turnsById[TURN]?.retrying, undefined);
  });
});
