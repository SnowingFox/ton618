import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import {
  createDefaultQueryClient, createMemoryStorage, getCoreStorageAdapter, resetClientStateForAuthChange,
  setCoreStorageAdapter, useWorkspaceStore,
} from "@ton618/core";
import { CAPTAIN_REQUEST_DRAFTS_KEY, readRequestDrafts, restoreRequestFlow, saveChangedDrafts } from "./captain-requests-drafts";
import { captainRequestsBlockId } from "./captain-requests-model";
import { EMPTY_DRAFT, INITIAL_FLOW, questionFlowStore, setOtherText, updateDraft, type QuestionDraft } from "./question-model";

const original = getCoreStorageAdapter();
const typed = (text: string): QuestionDraft => setOtherText({ ...EMPTY_DRAFT, otherOpen: true }, text);
const stored = () => getCoreStorageAdapter().getItem(CAPTAIN_REQUEST_DRAFTS_KEY);
const type = (captain: string, key: string, text: string) =>
  questionFlowStore.set(captainRequestsBlockId(captain), (flow) => updateDraft(flow, key, () => typed(text)));

beforeEach(() => {
  questionFlowStore.clearAll();
  setCoreStorageAdapter(createMemoryStorage());
});
afterEach(() => {
  questionFlowStore.clearAll();
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(original);
});

/** What a reload does to this tab: the storage stays, the memory goes. */
function reload(): void {
  const text = stored();
  questionFlowStore.clearAll();
  if (text !== null) getCoreStorageAdapter().setItem(CAPTAIN_REQUEST_DRAFTS_KEY, text);
}

describe("half-written answers of a captain chat (TON-387)", () => {
  test("every question keeps its own text over a reload, per captain", () => {
    type("atlas", "i1:a", "Use R2");
    type("atlas", "i2:b", "Beta first");
    type("vega", "i3:c", "Later");
    reload();
    restoreRequestFlow("atlas");
    const { drafts, step } = questionFlowStore.get(captainRequestsBlockId("atlas"));
    expect(Object.entries(drafts).map(([key, d]) => [key, d.otherText])).toEqual([["i1:a", "Use R2"], ["i2:b", "Beta first"]]);
    expect(step).toBe(0);
    expect(readRequestDrafts("vega")["i3:c"]?.otherText).toBe("Later");
  });

  test("a restore never overwrites what this tab holds", () => {
    saveChangedDrafts("atlas", {}, { "i1:a": typed("old") });
    type("atlas", "i1:a", "new");
    restoreRequestFlow("atlas");
    expect(questionFlowStore.get(captainRequestsBlockId("atlas")).drafts["i1:a"]?.otherText).toBe("new");
  });

  test("another tab's drafts stay when this tab writes or clears its own", () => {
    type("atlas", "i2:b", "Beta first");
    saveChangedDrafts("atlas", {}, { "i3:c": typed("from another tab") });
    type("atlas", "i2:b", "Beta, then all");
    questionFlowStore.set(captainRequestsBlockId("atlas"), (flow) => ({ ...flow, step: 1 }));
    expect(readRequestDrafts("atlas")).toMatchObject({ "i2:b": { otherText: "Beta, then all" }, "i3:c": { otherText: "from another tab" } });
    questionFlowStore.set(captainRequestsBlockId("atlas"), (flow) => ({ ...flow, drafts: {} }));
    expect(Object.keys(readRequestDrafts("atlas"))).toEqual(["i3:c"]);
  });

  test("sent answers leave nothing behind, and other questions are never stored", () => {
    type("atlas", "i1:a", "Use R2");
    questionFlowStore.set(captainRequestsBlockId("atlas"), (flow) => ({ ...flow, drafts: {} }));
    questionFlowStore.set("an-agents-question", (flow) => updateDraft(flow, "token", () => typed("s3cret")));
    expect(stored()).toBeNull();
  });

  test("signing out removes the drafts from the browser and from the open tab", () => {
    type("atlas", "i1:a", "private words");
    expect(stored()).toContain("private words");
    resetClientStateForAuthChange({ queryClient: createDefaultQueryClient() });
    expect(stored()).toBeNull();
    restoreRequestFlow("atlas");
    expect(questionFlowStore.get(captainRequestsBlockId("atlas"))).toBe(INITIAL_FLOW);
  });

  test("broken storage reads as no drafts", () => {
    for (const text of ["{", "[]", '{"atlas|i1:a":7}', '{"atlas|i1:a":null,"atlas|i1:b":{"selected":[4]}}']) {
      getCoreStorageAdapter().setItem(CAPTAIN_REQUEST_DRAFTS_KEY, text);
      expect(readRequestDrafts("atlas")).toEqual({});
    }
  });

  test("the draft left alone the longest goes first when there are too many", () => {
    for (let i = 0; i < 501; i++) saveChangedDrafts("atlas", {}, { [`q${i}`]: typed(`t${i}`) });
    const drafts = readRequestDrafts("atlas");
    expect([Object.keys(drafts).length, "q0" in drafts, drafts.q500?.otherText]).toEqual([500, false, "t500"]);
  });
});
