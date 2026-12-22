import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { mayShowAnswerAd, type AnswerAdPlace } from "./answer-ad-place";
import { isOwnTurn, noteOwnTurn } from "./own-turns";

type Thread = NonNullable<AnswerAdPlace["detail"]>["thread"];
type Turn = NonNullable<AnswerAdPlace["turn"]>;
const mine = { visibility: "private", createdByUserId: "me" } as Thread;
const alone = (thread: Partial<Thread> = {}) => ({ thread: { ...mine, ...thread }, onlyViewer: true });
const done: Turn = { id: "turn-1", status: "completed" };
const place = (over: Partial<AnswerAdPlace> = {}): AnswerAdPlace => ({ viewer: { kind: "user", userId: "me" }, detail: alone(), turn: done, busy: false, ...over });
const show = (over?: Partial<AnswerAdPlace>, own = true) => mayShowAnswerAd(place(over), () => own);

describe("mayShowAnswerAd", () => {
  test("my finished answer in my own thread that nobody else can see", () => {
    assert.equal(show(), true);
    assert.equal(show({ detail: alone({ editorUserIds: [] }) }), true);
    assert.equal(show({ detail: alone({ visibility: "workspace" }) }), true);
  });
  test("the server decides who can see it, private or not", () => {
    assert.equal(show({ detail: { thread: mine } }), false);
    assert.equal(show({ detail: { thread: mine, onlyViewer: false } }), false);
  });
  test("nothing while the identity or the thread is loading", () => {
    assert.equal(show({ viewer: undefined }), false);
    assert.equal(show({ viewer: { kind: "user" } }), false);
    assert.equal(show({ viewer: { kind: "anonymous", userId: "me" } }), false);
    assert.equal(show({ detail: undefined }), false);
    assert.equal(show({ turn: undefined }), false);
  });
  const others: Array<[string, Partial<Thread>]> = [
    ["someone else created", { createdByUserId: "you" }],
    ["with no known creator", { createdByUserId: undefined }],
    ["shared with an editor", { editorUserIds: ["you"] }],
    ["I may edit but did not create", { createdByUserId: "you", editorUserIds: ["me"] }],
    ["of a captain", { isCaptain: true }],
    ["of a captain's crew", { captainId: "c" }],
    ["of a chat integration", { integrationBotId: "c" }],
    ["started by another thread", { originThreadId: "t" }],
    ["beside another thread", { parentThreadId: "t" }],
  ];
  for (const [name, over] of others) {
    test(`not in a thread ${name}`, () => assert.equal(show({ detail: alone(over) }), false));
  }
  test("only under a finished answer to a message sent here", () => {
    assert.equal(show({}, false), false);
    assert.equal(show({ busy: true }), false);
    assert.equal(show({ turn: { ...done, source: { kind: "connector" } as Turn["source"] } }), false);
    for (const status of ["queued", "running", "failed", "cancelled"] as const) assert.equal(show({ turn: { ...done, status } }), false);
  });
});

describe("own turns", () => {
  test("only what a send here returned, oldest dropped first", () => {
    noteOwnTurn(undefined);
    noteOwnTurn("first");
    assert.equal(isOwnTurn("first"), true);
    assert.equal(isOwnTurn("someone-elses"), false);
    for (let i = 0; i < 200; i += 1) noteOwnTurn(`t${i}`);
    assert.equal(isOwnTurn("first"), false);
    assert.equal(isOwnTurn("t199"), true);
  });
});
