import { describe, expect, test } from "bun:test";
import type { Issue, Thread } from "@ton618/core";
import {
  GLOBAL_ISSUE_STATUS_ORDER,
  filterIssuesByScope,
  formatIssuePaneParam,
  parseIssuePaneParam,
} from "./issues-page";
import { buildCommentMentionCandidates } from "../workspace-panel/issue-detail/issue-comment-composer";

function makeIssue(overrides: Partial<Issue> & { id: string }): Issue {
  return {
    code: `TON-${overrides.id}`,
    number: 1,
    title: `Issue ${overrides.id}`,
    status: "todo",
    priority: "normal",
    createdAt: "2026-12-10T10:00:00Z",
    updatedAt: "2026-12-10T10:00:00Z",
    ...overrides,
  };
}

describe("issues-page helpers", () => {
  test("parses and formats ?pane=issue:<CODE> search params", () => {
    expect(formatIssuePaneParam("TON-42")).toBe("issue:TON-42");
    expect(parseIssuePaneParam("issue:TON-42")).toBe("TON-42");
    expect(parseIssuePaneParam(" issue:TON-7 ")).toBe("TON-7");
    expect(parseIssuePaneParam("issue:")).toBeNull();
    expect(parseIssuePaneParam("thread:123")).toBeNull();
    expect(parseIssuePaneParam(null)).toBeNull();
  });

  test("global status order places in_review before todo and done/cancelled last", () => {
    expect(GLOBAL_ISSUE_STATUS_ORDER).toEqual([
      "needs_you",
      "in_progress",
      "in_review",
      "todo",
      "done",
      "cancelled",
    ]);
  });

  test("filterIssuesByScope filters For you, Assigned, Mentioned, and All cleanly", () => {
    const issues = [
      makeIssue({ id: "1", status: "needs_you" }),
      makeIssue({ id: "2", status: "in_progress", assignedThreadId: "th-1" }),
      makeIssue({ id: "3", status: "in_review" }),
      makeIssue({ id: "4", status: "todo", description: "Ask @Atlas to check" }),
      makeIssue({ id: "5", status: "done", assignedThreadId: "th-2" }),
    ];

    expect(filterIssuesByScope(issues, "for_you").map((i) => i.id)).toEqual(["1", "2", "3"]);
    expect(filterIssuesByScope(issues, "assigned").map((i) => i.id)).toEqual(["2"]);
    expect(filterIssuesByScope(issues, "mentioned").map((i) => i.id)).toEqual(["1", "4"]);
    expect(filterIssuesByScope(issues, "all").map((i) => i.id)).toEqual([
      "1",
      "2",
      "3",
      "4",
      "5",
    ]);
  });

  test("personal scopes merge older owned trackers once, excluding invited and archived rooms", () => {
    const recent = Array.from({ length: 300 }, (_, i) => makeIssue({ id: String(i) }));
    const old = makeIssue({ id: "old", workstreamId: "team", assignedThreadId: "team" });
    const owned = new Set(["team"]);
    expect(filterIssuesByScope(recent, "assigned", owned, [old])).toEqual([old]);
    expect(filterIssuesByScope([...recent, old], "created", owned, [old])).toEqual([...recent, old]);
    expect(filterIssuesByScope(recent, "assigned", new Set(), [old])).toEqual([]);
    expect(filterIssuesByScope(recent, "all", owned, [old])).toEqual(recent);
  });

  test("buildCommentMentionCandidates lists Captains and crew threads filtered by query", () => {
    const bots = [
      { id: "cap-1", name: "Atlas" },
      { id: "cap-2", name: "Scout" },
    ];
    const crew = [
      { id: "cap-1", code: "TH-0", title: "Atlas" } as Thread,
      { id: "th-1", code: "TH-12", title: "Fix auth" } as Thread,
    ];

    const all = buildCommentMentionCandidates(bots, crew, "");
    expect(all.map((c) => c.insertToken)).toEqual(["Atlas", "Scout", "TH-12"]);

    const filtered = buildCommentMentionCandidates(bots, crew, "th-1");
    expect(filtered.map((c) => c.insertToken)).toEqual(["TH-12"]);
  });
});
