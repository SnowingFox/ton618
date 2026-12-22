import { describe, expect, test } from "bun:test";
import type { Issue, IssueAnswerResult, IssueAskOption } from "@ton618/core";
import {
  answerItems, captainRequests, captainRequestsBlock, keepStep, reconcileRequests, settleAnswers,
} from "./captain-requests-model";
import {
  EMPTY_DRAFT, INITIAL_FLOW, applyPick, draftAnswer, goToStep, questionSubmission, setOtherText, type QuestionDraft,
} from "./question-model";

const issue = (n: number, ask?: { id?: string; question?: string; options?: string[]; at?: number; allowOther?: boolean }, extra: Partial<Issue> = {}): Issue => ({
  id: `i${n}`, code: `TON-${n}`, number: n, title: `Issue ${n}`, status: "needs_you", priority: "normal",
  createdAt: "2026-12-22T09:00:00Z", updatedAt: `2026-12-22T1${n}:00:00Z`,
  activeAsk: ask && {
    id: ask.id ?? `ask${n}`, issueId: `i${n}`, question: ask.question ?? `Question ${n}?`, status: "pending",
    allowOther: ask.allowOther ?? true, options: (ask.options ?? []).map((label): IssueAskOption => ({ label })),
    createdAt: `2026-12-22T0${ask.at ?? n}:00:00Z`,
  },
  ...extra,
});
const typed = (text: string): QuestionDraft => setOtherText({ ...EMPTY_DRAFT, otherOpen: true }, text);
const result = (n: number, status: IssueAnswerResult["status"], extra: Partial<IssueAnswerResult> = {}): IssueAnswerResult =>
  ({ issueId: `i${n}`, askId: `ask${n}`, status, ...extra });

describe("the captain's requests as one ask", () => {
  test("one question per open request, oldest first, with the issue code as its chip", () => {
    const requests = captainRequests([
      issue(1, { at: 3 }), issue(2, { at: 1 }), issue(3, undefined, { title: "Create the App", updatedAt: "2026-12-22T02:00:00Z" }),
      issue(4, { at: 4 }, { status: "in_progress" }), // needs you only because its crew waits: nothing to answer
    ]);
    const block = captainRequestsBlock("cap", requests.map((r) => r.question));
    expect(block.questions.map((q) => [q.header, q.prompt])).toEqual([["TON-2", "Question 2?"], ["TON-3", "Create the App"], ["TON-1", "Question 1?"]]);
    expect(new Set(block.questions.map((q) => q.id)).size).toBe(3);
    expect(requests[1]!.askId).toBe("legacy:2026-12-22T02:00:00Z");
  });

  test("own words are offered even when the captain allowed only its options", () => {
    expect(captainRequests([issue(1, { options: ["R2"], allowOther: false })])[0]!.question.allowOther).toBe(true);
  });

  test("a submission carries the exact question and only what was decided", () => {
    const requests = captainRequests([issue(1, { options: ["R2"] }), issue(2, {}), issue(3, {})]);
    const [a, b, c] = requests;
    const drafts = { [a!.key]: applyPick(a!.question, EMPTY_DRAFT, "R2"), [b!.key]: { ...EMPTY_DRAFT, skipped: true } };
    expect(c).toBeDefined();
    expect(answerItems(requests, questionSubmission(requests.map((r) => r.question), drafts))).toEqual([
      { issueId: "i1", askId: "ask1", answer: "R2" }, { issueId: "i2", askId: "ask2", skipped: true },
    ]);
  });
});

describe("after a submission", () => {
  const requests = captainRequests([1, 2, 3, 4, 5].map((n) => issue(n, {})));
  const drafts = Object.fromEntries(requests.map((r) => [r.key, typed(`answer ${r.issue.number}`)]));
  const textOf = (n: number, all: Record<string, QuestionDraft>) => all[requests[n - 1]!.key]?.otherText;

  test("what was sent disappears, the rest keeps its text with a reason", () => {
    const out = settleAnswers(requests, [
      result(1, "sent"), result(2, "taken", { by: "Alice" }), result(3, "changed", { issue: issue(3, undefined, { status: "todo" }) }),
      result(4, "failed", { code: "validation_error", error: "answer must be at most 4000 characters" }),
      result(5, "failed", { code: "forbidden", error: "you can view this issue but not answer its ask" }),
    ], drafts);
    expect([1, 2, 3, 4, 5].map((n) => textOf(n, out.drafts) ?? "gone")).toEqual(["gone", "answer 2", "answer 3", "answer 4", "answer 5"]);
    expect(out.closed.map((r) => [r.issue.code, r.question.closed])).toEqual([["TON-2", true], ["TON-3", true], ["TON-5", true]]);
    expect(out.closed[0]!.note).toBe("Alice answered this first. Your answer was not sent.");
    expect(out.closed[1]!.note).toContain("withdrawn");
    expect(out.notes).toEqual({ [requests[3]!.key]: "answer must be at most 4000 characters" });
    expect([...out.problems]).toEqual(["i2", "i3", "i4", "i5"]);
  });

  test("a closed question is never sent again", () => {
    const { closed, drafts: left } = settleAnswers(requests, [result(2, "taken", { by: "Alice" })], drafts);
    expect(answerItems(closed, questionSubmission(closed.map((r) => r.question), left))).toEqual([]);
  });

  test("a skip that came too late leaves nothing behind", () => {
    const skipped = { [requests[1]!.key]: { ...EMPTY_DRAFT, otherText: "maybe", skipped: true } };
    expect(settleAnswers(requests, [result(2, "taken", { by: "Alice", skipped: true })], skipped)).toEqual({ drafts: {}, closed: [], notes: {}, problems: new Set() });
  });
});

describe("the list changes while someone writes", () => {
  const before = captainRequests([issue(1, {}), issue(2, {})]);
  const drafts = { [before[0]!.key]: typed("Use R2"), [before[1]!.key]: typed("Beta") };

  test("a replaced question takes the text over, but sends it only once confirmed", () => {
    const open = captainRequests([issue(1, { id: "new", question: "Other words?" }), issue(2, {})]);
    const out = reconcileRequests(drafts, before, open, { onScreen: true });
    expect(out.drafts[open[0]!.key]).toMatchObject({ otherText: "Use R2", held: true });
    expect(draftAnswer(open[0]!.question, out.drafts[open[0]!.key])).toBeUndefined();
    expect(out.drafts[before[1]!.key]).toBe(drafts[before[1]!.key]!);
    expect(out.shown.map((r) => [r.key, r.question.closed])).toEqual(open.map((r) => [r.key, undefined]));
  });

  test("a new ask id starts without a decision, however alike the question looks", () => {
    const old = captainRequests([issue(1, { options: ["R2", "Local disk"] }), issue(2, { options: ["Everyone"] }), issue(3, {})]);
    const decided = {
      [old[0]!.key]: applyPick(old[0]!.question, EMPTY_DRAFT, "Local disk"),
      [old[1]!.key]: { ...EMPTY_DRAFT, skipped: true },
      [old[2]!.key]: typed("acme"),
    };
    const open = captainRequests([issue(1, { id: "a", options: ["R2", "Local disk"] }), issue(2, { id: "b", options: ["Everyone"] }), issue(3, { id: "c" })]);
    const { drafts: next } = reconcileRequests(decided, old, open, { onScreen: true });
    expect(answerItems(open, questionSubmission(open.map((r) => r.question), next))).toEqual([]);
    expect(next).toEqual({ [open[2]!.key]: { ...EMPTY_DRAFT, otherText: "acme", held: true } });
  });

  test("a question closed elsewhere stays with its text only while the tray shows it", () => {
    const open = captainRequests([issue(2, {})]);
    const first = reconcileRequests(drafts, before, open, { onScreen: true });
    expect(first.shown.map((r) => [r.issue.code, Boolean(r.question.closed)])).toEqual([["TON-1", true], ["TON-2", false]]);
    expect(first.shown[0]!.note).toContain("was not sent");
    expect(first.drafts[before[0]!.key]?.otherText).toBe("Use R2");
    // The next change of the list keeps it once, and it goes away with the tray.
    const again = reconcileRequests(first.drafts, first.shown, open, { onScreen: true });
    expect([again.shown.length, again.drafts[before[0]!.key]?.otherText]).toEqual([2, "Use R2"]);
    const away = reconcileRequests(again.drafts, again.shown, open, { onScreen: false });
    expect([Object.keys(away.drafts), away.shown.length]).toEqual([[before[1]!.key], 1]);
  });

  test("after a send without a reply a closed question doesn't claim that nothing was sent", () => {
    const { shown } = reconcileRequests(drafts, before, captainRequests([issue(2, {})]), { onScreen: true, unsure: new Set([before[0]!.key]) });
    expect(shown[0]!.note).toContain("check the issue");
    expect(shown[0]!.note).not.toContain("not sent");
  });

  test("the tray stays on the question on screen, or on the review", () => {
    const three = captainRequests([issue(1, {}), issue(2, {}), issue(3, {})]);
    const at = (step: number) => goToStep(INITIAL_FLOW, three.map((r) => r.question), step);
    expect(keepStep(at(2), three, three.slice(1)).step).toBe(1);
    expect(keepStep(at(0), three, captainRequests([issue(4, { at: 0 }), issue(1, { id: "new" })])).step).toBe(1);
    expect(keepStep(at(3), three, three.slice(1)).step).toBe(2);
    expect(keepStep(at(3), three, three.slice(2)).step).toBe(0);
    expect(keepStep(at(2), three, three.slice(0, 2)).step).toBe(1);
    // A lone question has no review step to stay on.
    expect(keepStep(INITIAL_FLOW, three.slice(0, 1), three).step).toBe(0);
  });
});
