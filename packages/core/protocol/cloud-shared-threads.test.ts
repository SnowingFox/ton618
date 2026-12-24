import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { isSharedSandbox, otherThreadsWork } from "./cloud-shared-threads";

const main = { id: "th-1", code: "TH-1", title: "Checkout" }, prices = { id: "th-2", code: "TH-2", title: "Prices" }, search = { id: "th-3", code: "TH-3" };

describe("whose work a shared sandbox holds (TON-430)", () => {
  it("nothing for one that was never shared, as an older server answers", () => {
    assert.equal(isSharedSandbox({}), false);
    assert.equal(otherThreadsWork({ thread: main }), "");
    assert.equal(otherThreadsWork({ thread: main }, "th-1"), "");
    assert.equal(otherThreadsWork({ noThread: true }), "");
  });

  it("names the threads there now and those that left work, and counts the rest", () => {
    assert.equal(otherThreadsWork({ thread: main, sharedWith: [prices] }), 'It also holds work of "Prices".');
    assert.equal(otherThreadsWork({ thread: main, sharedWith: [prices], leftUnsaved: [search] }), 'It also holds work of "Prices" and TH-3.');
    assert.equal(otherThreadsWork({ thread: main, sharedWith: [prices, search], sharedHidden: 1, leftUnsavedHidden: 1 }), 'It also holds work of "Prices", TH-3 and 2 more threads.');
    assert.equal(otherThreadsWork({ thread: main, sharedHidden: 1 }), 'It also holds work of 1 other thread.');
    assert.equal(otherThreadsWork({ noThread: true, leftUnsaved: [prices] }), 'It holds work of "Prices".');
  });

  it("from another of its threads, it names the one it belongs to and leaves out that thread", () => {
    assert.equal(otherThreadsWork({ thread: main, sharedWith: [prices, search] }, "th-2"), 'It also holds work of "Checkout" and TH-3.');
    assert.equal(otherThreadsWork({ thread: main, sharedWith: [prices] }, "th-1"), 'It also holds work of "Prices".');
    // The one it belongs to is not this reader's to open.
    assert.equal(otherThreadsWork({ sharedWith: [prices] }, "th-2"), 'It also holds work of 1 other thread.');
  });

  it("the memory list names its thread in other fields", () => {
    assert.equal(otherThreadsWork({ threadId: "th-1", threadCode: "TH-1", threadTitle: "Checkout", sharedWith: [prices] }, "th-2"), 'It also holds work of "Checkout".');
  });
});
