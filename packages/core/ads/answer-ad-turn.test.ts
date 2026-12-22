import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { answerAdTurn } from "./answer-ad-turn";

type Turn = NonNullable<Parameters<typeof answerAdTurn>[0]>;
const MESSAGE = "How do I set up Postgres?";
const turn = (over: Partial<Turn> = {}): Turn => ({ id: "turn-1", status: "completed", userMessage: MESSAGE, ...over });

describe("answerAdTurn", () => {
  test("asks while the answer is written and shows once it is finished", () => {
    assert.deepEqual(answerAdTurn(turn({ status: "running" }), "me", true), { turnId: "turn-1", message: MESSAGE, ask: true, show: false });
    assert.deepEqual(answerAdTurn(turn(), "me", false), { turnId: "turn-1", message: MESSAGE, ask: false, show: true });
  });
  test("a finished turn waits while the thread is still busy", () => {
    assert.equal(answerAdTurn(turn(), "me", true)?.show, false);
  });
  test("waits for the server's turn, whose id the ad is kept under", () => {
    assert.equal(answerAdTurn(turn({ id: "optimistic-1", status: "running" }), "me", true), null);
  });
  test("only the reader's own message", () => {
    assert.ok(answerAdTurn(turn({ senderUserId: "me" }), "me", false));
    assert.equal(answerAdTurn(turn({ senderUserId: "teammate" }), "me", false), null);
    assert.equal(answerAdTurn(turn({ source: { kind: "connector" } as Turn["source"] }), "me", false), null);
    assert.equal(answerAdTurn(undefined, "me", false), null);
  });
  for (const status of ["failed", "cancelled"] as const) {
    test(`no ad under a ${status} turn`, () => {
      assert.equal(answerAdTurn(turn({ status }), "me", false), null);
    });
  }
});
