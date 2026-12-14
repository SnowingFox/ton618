import { describe, expect, test } from "bun:test";
import type { Issue, IssueComment, IssueEvent, Thread } from "@ton618/core";
import {
  ISSUE_STATUS_ORDER,
  botOverviewSections,
  describeIssueEvent,
  describeIssueEventParts,
  findUnreadActivityIndex,
  formatDueDate,
  groupActivity,
  groupIssues,
  guessModelBrandLogo,
  isIssueAssignedToBot,
  isStatusCollapsedByDefault,
  issueGroupStatus,
  issueOwnerLine,
  normalizeIssuePriority,
  parsePullRequestUrl,
  partitionOverviewSubagents,
  partitionOverviewThreads,
  priorityBarCount,
  shortModelLabel,
  subIssueProgress,
  threadInitials,
} from "./issue-model";

const BOT = "bot-1";

function makeIssue(overrides: Partial<Issue> & { id: string }): Issue {
  return {
    code: `TON-${overrides.id}`,
    number: 1,
    title: `Issue ${overrides.id}`,
    status: "todo",
    priority: "normal",
    captainId: BOT,
    createdAt: "2026-12-10T10:00:00Z",
    updatedAt: "2026-12-10T10:00:00Z",
    ...overrides,
  };
}

function makeThread(overrides: Partial<Thread> & { id: string }): Thread {
  return {
    targetId: "t1",
    cwd: "/w",
    title: `Thread ${overrides.id}`,
    harness: "claude",
    modelKey: "anthropic/claude",
    routeId: "r",
    effort: "medium",
    status: "idle",
    lastActivityAt: "2026-12-10T10:00:00Z",
    createdAt: "2026-12-10T10:00:00Z",
    updatedAt: "2026-12-10T10:00:00Z",
    ...overrides,
  } as Thread;
}

function ev(
  id: string,
  at: string,
  overrides: Partial<IssueEvent> = {},
): IssueEvent {
  return {
    id,
    issueId: "i1",
    kind: "status_changed",
    actorKind: "bot",
    actorId: BOT,
    actorName: "Scout",
    from: "todo",
    to: "in_progress",
    createdAt: at,
    ...overrides,
  };
}

function comment(id: string, at: string, overrides: Partial<IssueComment> = {}): IssueComment {
  return {
    id,
    issueId: "i1",
    authorKind: "user",
    authorName: "You",
    body: `comment ${id}`,
    createdAt: at,
    updatedAt: at,
    ...overrides,
  };
}

describe("issue grouping", () => {
  test("groups in Needs you → In progress → Todo → In review → Done → Canceled order", () => {
    expect(ISSUE_STATUS_ORDER).toEqual([
      "needs_you",
      "in_progress",
      "todo",
      "in_review",
      "done",
      "cancelled",
    ]);
    const issues = [
      makeIssue({ id: "a", status: "done" }),
      makeIssue({ id: "b", status: "in_review" }),
      makeIssue({ id: "c", status: "todo" }),
      makeIssue({ id: "d", status: "cancelled" }),
      makeIssue({ id: "e", status: "in_progress" }),
      makeIssue({ id: "f", status: "needs_you" }),
      makeIssue({ id: "g", status: "todo" }),
    ];
    const groups = groupIssues(issues);
    expect(groups.map((g) => g.status)).toEqual([
      "needs_you",
      "in_progress",
      "todo",
      "in_review",
      "done",
      "cancelled",
    ]);
    // Input order is kept inside a group (stable ordering).
    expect(groups.find((g) => g.status === "todo")?.issues.map((i) => i.id)).toEqual(["c", "g"]);
  });

  test("omits empty groups unless asked and lifts derived needsYou into Needs you", () => {
    const issues = [
      makeIssue({ id: "a", status: "in_progress", needsYou: true }),
      makeIssue({ id: "b", status: "done", needsYou: true }),
    ];
    expect(issueGroupStatus(issues[0]!)).toBe("needs_you");
    // Closed issues never count as needing you.
    expect(issueGroupStatus(issues[1]!)).toBe("done");
    expect(groupIssues(issues).map((g) => g.status)).toEqual(["needs_you", "done"]);
    expect(groupIssues([], { includeEmpty: true })).toHaveLength(6);
  });

  test("only Canceled is collapsed by default", () => {
    expect(ISSUE_STATUS_ORDER.filter(isStatusCollapsedByDefault)).toEqual(["cancelled"]);
  });

  test("sub-issue progress prefers server counts, falls back to loaded children", () => {
    expect(subIssueProgress({ subIssueCount: 2, subIssueDoneCount: 1 })).toEqual({
      done: 1,
      total: 2,
    });
    const kids = [
      makeIssue({ id: "k1", status: "done" }),
      makeIssue({ id: "k2", status: "todo" }),
      makeIssue({ id: "k3", status: "done" }),
    ];
    expect(subIssueProgress({}, kids)).toEqual({ done: 2, total: 3 });
  });
});

describe("priority", () => {
  test("bars: urgent 4, high 3, normal 2, low 1; legacy values read as normal", () => {
    expect(priorityBarCount("urgent")).toBe(4);
    expect(priorityBarCount("high")).toBe(3);
    expect(priorityBarCount("normal")).toBe(2);
    expect(priorityBarCount("low")).toBe(1);
    expect(priorityBarCount("medium")).toBe(2);
    expect(priorityBarCount("none")).toBe(2);
    expect(normalizeIssuePriority(undefined)).toBe("normal");
  });
});

describe("owner line", () => {
  const crew = new Map([["th-12", { id: "th-12", code: "TH-12", title: "Fix login" }]]);

  test("crew-assigned issue shows the thread code and title", () => {
    const issue = makeIssue({ id: "a", assignedThreadId: "th-12" });
    expect(issueOwnerLine(issue, { botId: BOT, botName: "Scout", crew })).toEqual({
      kind: "crew",
      threadId: "th-12",
      threadCode: "TH-12",
      threadTitle: "Fix login",
    });
  });

  test("falls back to the link's thread code when the thread is not in the crew list", () => {
    const issue = makeIssue({
      id: "a",
      assignedThreadId: "th-99",
      links: [
        {
          id: "l1",
          issueId: "a",
          kind: "thread",
          threadId: "th-99",
          threadCode: "TH-99",
          threadTitle: "Old crew",
          createdAt: "2026-12-10T10:00:00Z",
        },
      ],
    });
    const line = issueOwnerLine(issue, { botId: BOT, botName: "Scout", crew });
    expect(line).toMatchObject({ kind: "crew", threadCode: "TH-99", threadTitle: "Old crew" });
  });

  test("unassigned or bot-assigned issue shows the bot", () => {
    expect(issueOwnerLine(makeIssue({ id: "a" }), { botId: BOT, botName: "Scout", crew })).toEqual({
      kind: "bot",
      botId: BOT,
      botName: "Scout",
    });
    expect(
      issueOwnerLine(makeIssue({ id: "b", assignedThreadId: BOT }), {
        botId: BOT,
        botName: "Scout",
        crew,
      }).kind,
    ).toBe("bot");
  });

  test("assigned to me = owned by the bot and unassigned or assigned to the bot", () => {
    expect(isIssueAssignedToBot(makeIssue({ id: "a" }), BOT)).toBe(true);
    expect(isIssueAssignedToBot(makeIssue({ id: "b", assignedThreadId: BOT }), BOT)).toBe(true);
    expect(isIssueAssignedToBot(makeIssue({ id: "c", assignedThreadId: "th-1" }), BOT)).toBe(false);
    expect(isIssueAssignedToBot(makeIssue({ id: "d", captainId: "other" }), BOT)).toBe(false);
  });

  test("thread initials come from the code prefix or the title", () => {
    expect(threadInitials("TH-12")).toBe("TH");
    expect(threadInitials(undefined, "Fix login")).toBe("FL");
    expect(threadInitials(undefined, "")).toBe("TH");
  });
});

describe("bot overview sections", () => {
  test("needs-you threads exclude those already tracked by an open issue", () => {
    const issues = [
      makeIssue({ id: "a", status: "in_progress", assignedThreadId: "th-1" }),
      makeIssue({ id: "b", status: "needs_you" }),
      makeIssue({ id: "c", status: "in_review" }),
      makeIssue({ id: "d", status: "todo" }),
    ];
    const crew = [
      makeThread({ id: "th-1", status: "awaiting_question" }),
      makeThread({ id: "th-2", status: "awaiting_approval" }),
      makeThread({ id: "th-3", status: "running" }),
    ];
    const s = botOverviewSections(issues, crew);
    expect(s.needsYouIssues.map((i) => i.id)).toEqual(["b"]);
    expect(s.needsYouThreads.map((t) => t.id)).toEqual(["th-2"]);
    expect(s.inProgress.map((i) => i.id)).toEqual(["a", "c"]);
  });
});

describe("activity grouping", () => {
  test("collapses consecutive events by the same actor within 10 minutes", () => {
    const entries = groupActivity({
      events: [
        ev("1", "2026-12-10T10:00:00Z"),
        ev("2", "2026-12-10T10:03:00Z", { kind: "priority_changed", from: "normal", to: "high" }),
        ev("3", "2026-12-10T10:09:59Z", { kind: "description_edited" }),
        // 11 minutes after the group started → new group
        ev("4", "2026-12-10T10:11:00Z", { kind: "labels_changed" }),
      ],
    });
    expect(entries.map((e) => e.kind)).toEqual(["events", "events"]);
    const first = entries[0]!;
    expect(first.kind === "events" && first.events.map((e) => e.id)).toEqual(["1", "2", "3"]);
    expect(first.createdAt).toBe("2026-12-10T10:09:59Z");
  });

  test("a different actor or a comment breaks the group", () => {
    const entries = groupActivity({
      events: [
        ev("1", "2026-12-10T10:00:00Z"),
        ev("2", "2026-12-10T10:01:00Z", { actorKind: "thread", actorId: "th-1", actorName: "TH-1" }),
        ev("3", "2026-12-10T10:02:00Z"),
        ev("c", "2026-12-10T10:03:00Z", { kind: "commented", commentId: "cm1" }),
        ev("4", "2026-12-10T10:04:00Z"),
        ev("5", "2026-12-10T10:05:00Z"),
      ],
      comments: [comment("cm1", "2026-12-10T10:03:00Z")],
    });
    expect(entries.map((e) => (e.kind === "events" ? `E${e.events.length}` : "C"))).toEqual([
      "E1",
      "E1",
      "E1",
      "C",
      "E2",
    ]);
  });

  test("comments without a commented event are merged in by time", () => {
    const entries = groupActivity({
      events: [ev("1", "2026-12-10T10:00:00Z"), ev("2", "2026-12-10T10:05:00Z")],
      comments: [comment("cm1", "2026-12-10T10:02:00Z")],
    });
    expect(entries.map((e) => e.kind)).toEqual(["events", "comment", "events"]);
  });

  test("filters: comments only, agents & bots only", () => {
    const input = {
      events: [
        ev("1", "2026-12-10T10:00:00Z", { actorKind: "user", actorId: "u1", actorName: "You" }),
        ev("2", "2026-12-10T10:01:00Z"),
      ],
      comments: [
        comment("cm1", "2026-12-10T10:02:00Z"),
        comment("cm2", "2026-12-10T10:03:00Z", { authorKind: "bot", authorId: BOT }),
      ],
    };
    expect(groupActivity({ ...input, filter: "comments" }).map((e) => e.id)).toEqual([
      "comment:cm1",
      "comment:cm2",
    ]);
    expect(groupActivity({ ...input, filter: "agents" }).map((e) => e.id)).toEqual([
      "events:2",
      "comment:cm2",
    ]);
  });

  test("synthesizes a created entry when the server has no events yet", () => {
    const entries = groupActivity({
      events: [],
      comments: [],
      issue: { id: "i1", createdAt: "2026-12-10T10:00:00Z" },
    });
    expect(entries).toHaveLength(1);
    const only = entries[0]!;
    expect(only.kind === "events" && describeIssueEvent(only.events[0]!)).toBe("created the issue");
  });
});

describe("event descriptions", () => {
  test("describes common changes", () => {
    expect(describeIssueEvent(ev("1", "x"))).toBe("changed status from Todo to In progress");
    expect(
      describeIssueEvent(
        ev("2", "x", {
          kind: "assignee_changed",
          to: "th-12",
          data: { threadCode: "TH-12", threadTitle: "Fix login" },
        }),
      ),
    ).toBe("assigned TH-12 Fix login");
    expect(
      describeIssueEvent(ev("3", "x", { kind: "linked", data: { repo: "acme/repo", prNumber: 42 } })),
    ).toBe("linked PR acme/repo#42");
    expect(
      describeIssueEvent(ev("4", "x", { kind: "sub_issue_added", data: { subIssueCode: "TON-3" } })),
    ).toBe("added sub-issue TON-3");
  });

  test("describeIssueEventParts separates muted actions from emphasized entities", () => {
    expect(describeIssueEventParts(ev("1", "x"))).toEqual([
      { text: "changed status from " },
      { text: "Todo", emphasis: true },
      { text: " to " },
      { text: "In progress", emphasis: true },
    ]);
    expect(
      describeIssueEventParts(
        ev("2", "x", {
          kind: "assignee_changed",
          to: "th-12",
          data: { threadCode: "TH-12", threadTitle: "Fix login" },
        }),
      ),
    ).toEqual([
      { text: "assigned " },
      {
        text: "TH-12 Fix login",
        emphasis: true,
        threadRef: { id: "th-12", code: "TH-12", title: "Fix login" },
      },
    ]);
    expect(
      describeIssueEventParts(
        ev("3", "x", { kind: "linked", data: { repo: "acme/repo", prNumber: 42 } }),
      ),
    ).toEqual([
      { text: "linked PR " },
      { text: "acme/repo#42", emphasis: true },
    ]);
  });

  test("findUnreadActivityIndex locates the New divider boundary accurately", () => {
    const entries = groupActivity({
      events: [
        ev("1", "2026-12-10T10:00:00Z"),
        ev("2", "2026-12-10T10:20:00Z", {
          actorKind: "thread",
          actorId: "th-1",
          actorName: "TH-1",
        }),
      ],
      comments: [
        comment("cm1", "2026-12-10T10:05:00Z", { authorKind: "user", authorName: "You" }),
        comment("cm2", "2026-12-10T10:25:00Z", { authorKind: "bot", authorId: BOT }),
        comment("cm3", "2026-12-10T10:30:00Z", { authorKind: "user", authorName: "You" }),
      ],
    });
    // Order: [ev1 10:00 (bot), cm1 10:05 (user), ev2 10:20 (thread), cm2 10:25 (bot), cm3 10:30 (user)]
    expect(findUnreadActivityIndex(entries, { lastReadAt: "2026-12-10T09:55:00Z" })).toBe(0);
    expect(findUnreadActivityIndex(entries, { lastReadAt: "2026-12-10T10:10:00Z" })).toBe(2);
    // Only user activity after 10:26 → no New divider.
    expect(findUnreadActivityIndex(entries, { lastReadAt: "2026-12-10T10:26:00Z" })).toBeNull();
    // First visit without needsYou → no New divider.
    expect(findUnreadActivityIndex(entries, { lastReadAt: null, needsYou: false })).toBeNull();
    // First visit with needsYou: entries after last user comment (cm3 is last, so null).
    expect(findUnreadActivityIndex(entries, { lastReadAt: null, needsYou: true })).toBeNull();
    // First visit with needsYou where bot replied after last user comment → index 2.
    expect(
      findUnreadActivityIndex(entries.slice(0, 4), { lastReadAt: null, needsYou: true }),
    ).toBe(2);
  });

  test("due dates format as month day", () => {
    const now = new Date("2026-06-01T00:00:00Z");
    expect(formatDueDate("2026-12-14", now)).toBe("Dec 14");
    expect(formatDueDate("2027-01-02T00:00:00Z", now)).toBe("Jan 2, 2027");
    expect(formatDueDate(undefined, now)).toBe("");
  });

  test("parses GitHub PR URLs", () => {
    expect(parsePullRequestUrl("https://github.com/acme/repo/pull/42")).toEqual({
      repo: "acme/repo",
      prNumber: 42,
      prUrl: "https://github.com/acme/repo/pull/42",
    });
    expect(parsePullRequestUrl("not a url")).toBeNull();
  });
});

describe("overview active-first sorting & model label helpers", () => {
  test("partitionOverviewThreads puts awaiting & running threads before idle/error threads by recency", () => {
    const threads = [
      makeThread({ id: "idle-new", status: "idle", lastActivityAt: "2026-12-10T12:00:00Z" }),
      makeThread({ id: "run-old", status: "running", lastActivityAt: "2026-12-10T10:00:00Z" }),
      makeThread({ id: "err-mid", status: "error", lastActivityAt: "2026-12-10T11:00:00Z" }),
      makeThread({ id: "await-1", status: "awaiting_approval", lastActivityAt: "2026-12-10T09:00:00Z" }),
      makeThread({ id: "run-new", status: "running", lastActivityAt: "2026-12-10T11:30:00Z" }),
    ];
    const part = partitionOverviewThreads(threads);
    expect(part.active.map((t) => t.id)).toEqual(["await-1", "run-new", "run-old"]);
    expect(part.completed.map((t) => t.id)).toEqual(["idle-new", "err-mid"]);
    expect(part.ordered.map((t) => t.id)).toEqual([
      "await-1",
      "run-new",
      "run-old",
      "idle-new",
      "err-mid",
    ]);
  });

  test("partitionOverviewSubagents puts running subagents first and completed newest-first behind", () => {
    const entries = [
      { id: "done-old", active: false, ts: 100 },
      { id: "run-1", active: true, ts: 200 },
      { id: "done-new", active: false, ts: 300 },
      { id: "run-2", active: true, ts: 400 },
    ];
    const part = partitionOverviewSubagents(entries, (e) => ({
      active: e.active,
      timestampMs: e.ts,
    }));
    expect(part.active.map((e) => e.id)).toEqual(["run-2", "run-1"]);
    expect(part.completed.map((e) => e.id)).toEqual(["done-new", "done-old"]);
    expect(part.ordered.map((e) => e.id)).toEqual([
      "run-2",
      "run-1",
      "done-new",
      "done-old",
    ]);
  });

  test("guessModelBrandLogo and shortModelLabel clean route prefixes and infer provider logos", () => {
    expect(guessModelBrandLogo("anthropic/claude-sonnet-5-5")).toBe("anthropic");
    expect(guessModelBrandLogo("ttadk-llmbox/deepseek-v4.1-flash")).toBe("deepseek");
    expect(guessModelBrandLogo("openai/gpt-5.3-codex")).toBe("openai");
    expect(guessModelBrandLogo("google/gemini-3-pro")).toBe("google");
    expect(guessModelBrandLogo(undefined)).toBe("custom");

    expect(shortModelLabel("claude-sonnet-5-5")).toBe("sonnet-5-5");
    expect(shortModelLabel("ttadk-llmbox/deepseek-v4.1-flash")).toBe("deepseek-v4.1-flash");
    expect(shortModelLabel("anthropic/claude-opus-4-6-20260401")).toBe("opus-4-6");
  });
});
