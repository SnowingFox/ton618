import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { MAX_HISTORY_PAGE_TURNS, historyPageLimit } from "./index";

/* TON-152: a jump to an older turn loads the pages down to it in as few requests as possible. */
describe("historyPageLimit", () => {
  it("paging up asks for one page", () => {
    assert.equal(historyPageLimit(120, 6), 6);
    assert.equal(historyPageLimit(120, 6, 130), 6);
  });

  it("a jump asks for whole pages down to the turn", () => {
    // Turns 100..119 are needed (before 120, down to 100): 20 turns = 4 pages of 6
    assert.equal(historyPageLimit(120, 6, 100), 24);
    assert.equal(historyPageLimit(120, 6, 119), 6);
  });

  it("never more than the server serves in one request", () => {
    assert.equal(historyPageLimit(500, 6, 3), MAX_HISTORY_PAGE_TURNS);
  });
});
