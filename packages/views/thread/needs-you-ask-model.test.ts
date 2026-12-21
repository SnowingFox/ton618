import { describe, expect, test } from "bun:test";
import type { Automation, Flow, Issue, IssueAsk, Thread } from "@ton618/core";
import {
  askOption, canAnswerRequest, issueAnswerId, issueRequestKey,
  needsYouItems, optionIndexForKey, retainPendingDismissals,
} from "./needs-you-ask-model";

const createdAt = "2026-12-20T19:35:00Z";
const ask: IssueAsk = {
  id: "ask", issueId: "i", status: "pending", question: "Merge both?",
  context: "Both are green.", allowOther: true, createdAt,
};
const issue: Issue = {
  id: "i", code: "TON-1", number: 1, title: "Review", status: "needs_you",
  priority: "high", activeAsk: ask, createdAt, updatedAt: createdAt,
};

describe("Needs you queue", () => {
  test("keeps structured asks first and excludes stale, answered and closed items", () => {
    const items = needsYouItems({ issues: [
      { ...issue, id: "legacy", activeAsk: { ...ask, legacy: true, id: "legacy:comment-a" } },
      { ...issue, id: "old", status: "done", needsYou: true },
      { ...issue, id: "stale", activeAsk: { ...ask, status: "superseded" } },
      { ...issue, id: "answered", activeAsk: { ...ask, status: "answered" } },
      { ...issue, id: "info", activeAsk: undefined },
      issue,
    ] });
    expect(items.map((i) => i.key)).toEqual(["issue:i:ask", "issue:legacy:legacy:comment-a", "issue:info:legacy:" + createdAt]);
    expect(items[0]).toMatchObject({ title: ask.question, body: ask.context, kind: "issue" });
    expect(items[2]?.title).toBe("Review");
  });

  test("a replacement question has a fresh identity for drafts and dismissal", () => {
    expect(issueRequestKey(issue)).not.toBe(issueRequestKey({ ...issue, activeAsk: { ...ask, id: "next" } }));
    expect(issueRequestKey(issue)).toBe(issueRequestKey({ ...issue, title: "Updated" }));
  });

  test("answering requires current detail, permission and the same pending question", () => {
    const [item] = needsYouItems({ issues: [issue] });
    expect(canAnswerRequest(item, { issue })).toBe(true);
    expect(canAnswerRequest(item, undefined)).toBe(false);
    expect(canAnswerRequest(item, { issue, canAnswer: false })).toBe(false);
    expect(canAnswerRequest(item, { issue: { ...issue, status: "done" } })).toBe(false);
    expect(canAnswerRequest(item, { issue: { ...issue, activeAsk: { ...ask, id: "new" } } })).toBe(false);
    expect(canAnswerRequest(item, { issue: { ...issue, activeAsk: { ...ask, status: "answered" } } })).toBe(false);
  });

  test("legacy answers require the exact version the user saw, even for identical text", () => {
    const first = { ...issue, activeAsk: { ...ask, id: "legacy:old", legacy: true } };
    const [item] = needsYouItems({ issues: [first] });
    expect(issueAnswerId(first)).toBe("legacy:old");
    expect(canAnswerRequest(item, { issue: first })).toBe(true);
    expect(canAnswerRequest(item, { issue })).toBe(false);
    const next = { ...first, activeAsk: { ...first.activeAsk, id: "legacy:next" } };
    expect(canAnswerRequest(item, { issue: next })).toBe(false);
    const unversioned = { ...issue, activeAsk: { ...first.activeAsk, id: undefined } };
    expect(issueAnswerId(unversioned)).toBeUndefined();
    expect(canAnswerRequest(needsYouItems({ issues: [unversioned] })[0], { issue: unversioned })).toBe(false);
    expect(issueAnswerId({ ...issue, activeAsk: undefined })).toBe("legacy:" + createdAt);
  });

  test("a second approval on the same unchanged issue survives dismissal of the first", () => {
    const linked: Issue = { ...issue, activeAsk: undefined, status: "in_progress", needsYou: true, assignedThreadId: "t" };
    const owner = { id: "t", status: "awaiting_approval", updatedAt: createdAt } as Thread;
    const queue = (...pendingGateIds: string[]) => needsYouItems({
      issues: [linked, { ...linked, id: "also-linked" }], crew: [{ ...owner, pendingGateIds }],
    });
    const first = queue("a");
    const hidden = new Set([first[0]!.key]);
    expect(retainPendingDismissals(hidden, first)).toBe(hidden);
    for (const next of [queue("b"), queue("a", "b"), queue(), []]) {
      expect(retainPendingDismissals(hidden, next).size).toBe(0);
      expect(next.some((item) => hidden.has(item.key))).toBe(false);
    }
    expect(queue()[0]?.collapseOnly).toBe(true);
    expect(queue("b")).toHaveLength(1);
    expect(queue("b")[0]?.key).toBe(needsYouItems({ crew: [{ ...owner, pendingGateIds: ["b"] }] })[0]?.key);
  });

  test("derived requests open the owning thread, de-duplicating linked crew", () => {
    const crew = ["t", "other"].map((id) => ({ id, status: "awaiting_approval", updatedAt: createdAt } as Thread));
    const items = needsYouItems({
      issues: [{ ...issue, activeAsk: undefined, needsYou: true, status: "in_progress", assignedThreadId: "t" }],
      crew,
    });
    expect(items.map((i) => i.kind === "thread" && i.threadId)).toEqual(["t", "other"]);
  });

  test("only pending approvals and active proposals are reviewable", () => {
    const items = needsYouItems({
      automations: [{ approval: "pending", id: "a" }, { approval: "approved", id: "b" }] as Automation[],
      outcomes: [{ key: "o", title: "Review budget", code: "OC-1", kind: "budget" }],
      flows: [
        { state: "active", proposals: [{ state: "pending", id: "one" }, { state: "accepted" }] },
        { state: "done", proposals: [{ state: "pending", id: "two" }] },
      ] as Flow[],
    });
    expect(items.map((i) => i.kind)).toEqual(["outcome", "automation", "flow"]);
  });

  test("recommendation badge preserves the exact submitted label", () => {
    expect(askOption({ label: "Merge (Recommended)" })).toMatchObject({
      recommended: true, label: "Merge", answer: "Merge (Recommended)",
    });
    expect(askOption({ label: "Wait", recommended: true }).recommended).toBe(true);
    expect(askOption({ label: "Wait" }).recommended).toBe(false);
  });

  test("digits only select available options and arrows wrap", () => {
    expect(optionIndexForKey("1", 1, 3)).toBe(0);
    expect(optionIndexForKey("9", 0, 9)).toBe(8);
    for (const key of ["4", "0", "Enter", "a"]) expect(optionIndexForKey(key, 1, 3)).toBeNull();
    expect(optionIndexForKey("ArrowDown", 2, 3)).toBe(0);
    expect(optionIndexForKey("ArrowUp", 0, 3)).toBe(2);
    expect(optionIndexForKey("ArrowUp", 0, 0)).toBeNull();
  });
});
