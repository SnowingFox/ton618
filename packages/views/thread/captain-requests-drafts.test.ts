import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import {
  closePersonStorage, createDefaultQueryClient, createMemoryStorage, getCoreStorageAdapter, openPersonStorage, personStorage, resetClientStateForAuthChange,
  setCoreStorageAdapter, useWorkspaceStore, type IssueAnswerItem,
} from "@ton618/core";
import {
  REQUEST_DRAFT_PREFIX, dropForgottenDrafts, dropRequestDraft, readRequestDraft, saveRequestDraft,
} from "./captain-requests-drafts";
import { forgetSubmission, startSubmission, submissionFlow, unknownSubmissions } from "./captain-requests-submission";
import { EMPTY_DRAFT, INITIAL_FLOW, questionFlowStore, reviewAnswer, setOtherText, updateDraft, type QuestionDraft } from "./question-model";

const original = getCoreStorageAdapter();
const typed = (text: string): QuestionDraft => setOtherText({ ...EMPTY_DRAFT, otherOpen: true }, text);
const keys = () => personStorage.keys().sort();

beforeEach(() => {
  setCoreStorageAdapter(createMemoryStorage());
  closePersonStorage(); // also empties what other test files left in the stores
  useWorkspaceStore.getState().setLastUserId("ana");
  openPersonStorage("ana", "ana");
});
afterEach(() => {
  questionFlowStore.clearAll();
  closePersonStorage();
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(original);
});

describe("half-written answers of a captain chat (TON-387)", () => {
  test("every ask has its own key, written alone", () => {
    saveRequestDraft("atlas", "a", typed("Use R2"), EMPTY_DRAFT);
    saveRequestDraft("atlas", "b", { ...EMPTY_DRAFT, skipped: true }, EMPTY_DRAFT);
    expect(keys()).toEqual(["needs-you:a", "needs-you:b"]);
    expect([readRequestDraft("a")?.otherText, readRequestDraft("b")?.skipped]).toEqual(["Use R2", true]);
    dropRequestDraft("a");
    expect(keys()).toEqual(["needs-you:b"]);
  });

  test("only clearing one's own text removes what is stored", () => {
    saveRequestDraft("atlas", "a", typed("from another tab"), EMPTY_DRAFT);
    saveRequestDraft("atlas", "a", { ...EMPTY_DRAFT, otherOpen: true }, EMPTY_DRAFT); // just opened the field
    expect(readRequestDraft("a")?.otherText).toBe("from another tab");
    saveRequestDraft("atlas", "a", typed(""), typed("m"));
    expect(keys()).toEqual([]);
  });

  test("broken storage reads as no draft", () => {
    for (const text of ["{", "[]", "7", "null", '{"selected":[4]}']) {
      personStorage.setItem(`${REQUEST_DRAFT_PREFIX}a`, text);
      expect(readRequestDraft("a")).toBeNull();
    }
  });

  test("a draft of an ask that closed unseen goes after a day, and only for this captain", () => {
    for (const ask of ["open", "closed", "fresh"]) saveRequestDraft("atlas", ask, typed(ask), EMPTY_DRAFT);
    saveRequestDraft("vega", "other", typed("other"), EMPTY_DRAFT);
    const storage = personStorage;
    for (const ask of ["open", "closed", "other"]) {
      const key = REQUEST_DRAFT_PREFIX + ask;
      storage.setItem(key, JSON.stringify({ ...JSON.parse(storage.getItem(key)!), at: Date.now() - 25 * 60 * 60 * 1000 }));
    }
    dropForgottenDrafts("atlas", new Set(["open"]));
    expect(keys()).toEqual(["needs-you:fresh", "needs-you:open", "needs-you:other"]);
  });
});

describe("submissions without an answer from the server (TON-387)", () => {
  const items: IssueAnswerItem[] = [
    { issueId: "i1", askId: "a", answer: "R2" }, { issueId: "i2", askId: "legacy:2026:c", skipped: true }, { issueId: "i3", askId: "b", answer: "Beta first" },
  ];
  const asked = ["i1:a", "i2:legacy:2026:c", "i3:b", "i4:d"].map((id) => ({ id, prompt: id, options: [{ label: "R2" }] }));

  test("the id and the exact answers stay until they are forgotten, per captain", () => {
    const one = startSubmission("atlas", items, asked);
    const two = startSubmission("atlas", items.slice(0, 1), asked);
    startSubmission("vega", items, asked);
    expect(one.id).not.toBe(two.id);
    expect(unknownSubmissions("atlas")).toHaveLength(2);
    forgetSubmission("atlas", two.id);
    expect(unknownSubmissions("atlas")).toEqual([one]);
    expect(one.questions).toEqual(asked.slice(0, 3));
  });

  test("it is shown with its own answers, whatever the drafts say", () => {
    saveRequestDraft("atlas", "b", typed("everyone"), EMPTY_DRAFT);
    startSubmission("atlas", items, asked);
    const [stored] = unknownSubmissions("atlas");
    const { drafts, step } = submissionFlow(stored!);
    expect(step).toBe(3); // the overview of all three
    expect(stored!.questions.map((q) => reviewAnswer(q, drafts[q.id], { optional: true }).text)).toEqual(["R2", "Skipped", "Beta first"]);
  });

  test("broken entries are no submission", () => {
    for (const [id, text] of [["x", "{"], ["y", "[]"], ["z", '{"items":[{"answer":"Yes"}],"questions":[{"id":"i1:a"}]}']]) personStorage.setItem(`needs-you-submission:atlas:${id}`, text!);
    expect(unknownSubmissions("atlas")).toEqual([]);
  });
});

test("signing out removes drafts and submissions, and what the open tab holds", () => {
  saveRequestDraft("atlas", "a", typed("private words"), EMPTY_DRAFT);
  startSubmission("atlas", [{ issueId: "i1", askId: "a", answer: "private words" }], [{ id: "i1:a", prompt: "Who?", options: [] }]);
  questionFlowStore.set("captain-requests:atlas", (flow) => updateDraft(flow, "i1:a", () => typed("private words")));
  resetClientStateForAuthChange({ queryClient: createDefaultQueryClient(), signedOut: true });
  expect(getCoreStorageAdapter().keys().filter((key) => key.includes("needs-you"))).toEqual([]);
  expect(questionFlowStore.get("captain-requests:atlas")).toBe(INITIAL_FLOW);
});
