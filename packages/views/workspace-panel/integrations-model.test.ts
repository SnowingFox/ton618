import { describe, expect, test } from "bun:test";
import type {
  IntegrationActiveThread,
  IntegrationConversation,
  IntegrationProviderSummary,
  Issue,
  PullRequestInfo,
} from "@galaxia/core";
import {
  conversationMetaLine,
  integrationProgress,
  conversationPullRequests,
  countIntegrationFilters,
  filterIntegrationConversations,
  integrationAttentionCount,
  integrationNeedsYouNotice,
  integrationSummaryLine,
  messageAuthor,
  conversationSubtitle,
  DEFAULT_INTEGRATION_VIEW,
  INTEGRATION_PAGE_SIZE,
  INTEGRATION_VIEWS,
  integrationFinished,
  integrationFinishedStats,
  openIssueCodes,
  pageOf,
} from "./integrations-model";

function conv(overrides: Partial<IntegrationConversation> & { id: string }): IntegrationConversation {
  return {
    connectorId: "c1",
    connectorKind: "lark",
    externalKey: `lark:${overrides.id}`,
    meta: {},
    createdAt: "2026-12-14T10:00:00Z",
    updatedAt: "2026-12-14T10:00:00Z",
    kind: "dm",
    name: overrides.id,
    status: "idle",
    unread: false,
    crewCount: 0,
    activeCrewCount: 0,
    issueCount: 0,
    issuesToday: 0,
    ...overrides,
  };
}

const list = [
  conv({ id: "alice", kind: "dm", status: "running", unread: true }),
  conv({ id: "bob", kind: "dm", status: "needs_you" }),
  conv({ id: "eng", kind: "group", status: "idle" }),
  conv({ id: "eng-topic", kind: "topic", status: "needs_you", muted: true }),
];

describe("integration filters", () => {
  test("DMs, groups (with topics) and needs-you", () => {
    expect(filterIntegrationConversations(list, "all").map((c) => c.id)).toEqual(["alice", "bob", "eng", "eng-topic"]);
    expect(filterIntegrationConversations(list, "dms").map((c) => c.id)).toEqual(["alice", "bob"]);
    expect(filterIntegrationConversations(list, "groups").map((c) => c.id)).toEqual(["eng", "eng-topic"]);
    expect(filterIntegrationConversations(list, "needs_you").map((c) => c.id)).toEqual(["bob", "eng-topic"]);
    expect(countIntegrationFilters(list)).toEqual({ all: 4, dms: 2, groups: 2, needs_you: 2 });
  });

  test("tab badge counts only conversations that need the owner", () => {
    // alice is unread and running, eng-topic needs you but is muted: only bob counts.
    expect(integrationAttentionCount(list)).toBe(1);
    expect(integrationAttentionCount([conv({ id: "quiet", unread: true }), conv({ id: "busy", status: "running" })])).toBe(0);
  });
});

describe("summary and row copy", () => {
  const p: IntegrationProviderSummary = {
    kind: "lark", label: "Lark", connectorId: "c1", status: "running",
    dms: 2, groups: 1, active: 3, needsYou: 1, unread: 0, issuesToday: 1,
  };
  test("Overview stays one line across providers", () => {
    expect(integrationSummaryLine([])).toBe("Connect Lark / Feishu");
    expect(integrationSummaryLine([p])).toBe("Lark · 3 conversations");
    expect(integrationSummaryLine([p, p])).toBe("2 integrations · 6 conversations");
  });

  test("progress is scoped to the selected connection, even with two Lark apps", () => {
    const first = conv({ id: "one", threadId: "th1", issueCodes: ["TON-1"], crewThreadIds: ["crew"] });
    const second = conv({ id: "two", connectorId: "c2", issueCodes: ["TON-2"] });
    const active = { title: "Task", conversationName: "Chat", conversationKind: "dm" as const };
    const work = integrationProgress({ botId: "bot", providers: [], conversations: [first, second], activeThreads: [
      { ...active, id: "th1", conversationId: "one", status: "running" },
      { ...active, id: "crew", conversationId: "one", status: "awaiting_question" },
      { ...active, id: "other", conversationId: "two", status: "running" },
    ] }, "c1");
    expect(work.issueCodes).toEqual(["TON-1"]);
    expect(work.threadIds).toEqual(["th1", "crew"]);
    expect(work.running.map((t) => t.id)).toEqual(["th1"]);
    expect(work.attention.map((t) => t.id)).toEqual(["crew"]);
  });

  test("meta line and authors", () => {
    expect(conversationMetaLine(conv({ id: "a", workingThreadCount: 2, issueCount: 1 }))).toBe("2 threads working · 1 issue");
    expect(conversationMetaLine(conv({ id: "b", workingThreadCount: 1 }))).toBe("1 thread working");
    expect(conversationMetaLine(conv({ id: "c", issueCount: 3 }))).toBe("3 issues");
    expect(conversationMetaLine(conv({ id: "d" }))).toBe("");
    expect(messageAuthor({ direction: "out", senderKind: "owner" }, "galaxia")).toBe("You");
    expect(messageAuthor({ direction: "out", senderKind: "bot" }, "galaxia")).toBe("galaxia");
    // The connector's own notices (the /issue confirmation) are not the captain's words.
    expect(messageAuthor({ direction: "out", senderKind: "connector" }, "galaxia")).toBe("Lark");
    expect(messageAuthor({ direction: "out", senderKind: "connector" }, "Atlas", "Feishu")).toBe("Feishu");
    expect(messageAuthor({ direction: "in", senderKind: "external", senderName: "Alice" }, "galaxia")).toBe("Alice");
  });

  test("Progress comes first and is the default view; Finished sits before Conversations", () => {
    expect(INTEGRATION_VIEWS).toEqual(["Progress", "Finished", "Conversations"]);
    expect(DEFAULT_INTEGRATION_VIEW).toBe("Progress");
  });

  test("row subtitle: work first, else the linked account as a hint on DMs", () => {
    expect(conversationSubtitle(conv({ id: "a", kind: "dm", workingThreadCount: 1, linkedUserName: "Local Owner" }))).toBe("1 thread working");
    expect(conversationSubtitle(conv({ id: "b", kind: "dm", linkedUserName: "Local Owner" }))).toBe("Linked to Local Owner");
    expect(conversationSubtitle(conv({ id: "c", kind: "group", linkedUserName: "Local Owner" }))).toBe("");
    expect(conversationSubtitle(conv({ id: "d", kind: "dm" }))).toBe("");
  });

  test("conversation PRs come from its issues or its crew", () => {
    const prs = [
      { number: 1, url: "u1", state: "open", matchedIssueCodes: ["TON-9"] },
      { number: 2, url: "u2", state: "open", matchedThreadIds: ["crew-1"] },
      { number: 3, url: "u3", state: "open", matchedThreadIds: ["other"] },
    ] as PullRequestInfo[];
    expect(conversationPullRequests(prs, ["TON-9"], ["crew-1"]).map((p) => p.number)).toEqual([1, 2]);
    expect(conversationPullRequests(prs, [], [])).toEqual([]);
  });
});

describe("main-chat needs-you notice", () => {
  test("none, one (opens its thread) and several", () => {
    expect(integrationNeedsYouNotice([conv({ id: "a", status: "running" })])).toBeNull();
    expect(integrationNeedsYouNotice([conv({ id: "a", status: "needs_you", muted: true })])).toBeNull();
    expect(
      integrationNeedsYouNotice([conv({ id: "a", name: "Alice", status: "needs_you", threadId: "th-a" })]),
    ).toEqual({ text: "Alice needs you", threadId: "th-a", count: 1, label: "Lark" });
    const many = integrationNeedsYouNotice([
      conv({ id: "a", status: "needs_you" }),
      conv({ id: "b", status: "needs_you" }),
    ]);
    expect(many).toEqual({ text: "Lark · 2 conversations need you", count: 2, label: "Lark" });
  });
});

function issue(code: string, status: Issue["status"], updatedAt: string): Issue {
  return {
    id: `id-${code}`,
    workspaceId: "w",
    code,
    number: Number(code.split("-")[1] ?? 0),
    title: `Issue ${code}`,
    status,
    priority: "none",
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt,
  } as unknown as Issue;
}

function finishedThread(id: string, conversationId: string, lastActivityAt: string): IntegrationActiveThread {
  return {
    id,
    title: `Thread ${id}`,
    status: "idle",
    lastActivityAt,
    conversationId,
    conversationName: conversationId,
    conversationKind: "dm",
  };
}

describe("Finished view", () => {
  const data = {
    conversations: [
      conv({ id: "dm", name: "Alice", issueCodes: ["TON-1", "TON-2", "TON-3"] }),
      conv({ id: "other", connectorId: "c2", issueCodes: ["TON-9"] }),
    ],
    finishedThreads: [
      finishedThread("t-new", "dm", "2026-12-15T09:00:00Z"),
      finishedThread("t-foreign", "other", "2026-12-15T10:00:00Z"),
      finishedThread("t-old", "dm", "2026-12-01T09:00:00Z"),
    ],
  };
  const issues = [
    issue("TON-1", "done", "2026-12-14T12:00:00Z"),
    issue("TON-2", "in_progress", "2026-12-15T11:00:00Z"),
    issue("TON-3", "cancelled", "2026-12-15T11:00:00Z"),
    issue("TON-9", "done", "2026-12-15T11:00:00Z"),
    issue("TON-7", "done", "2026-12-15T11:00:00Z"),
  ];

  test("done issues and finished threads of this connection, newest first", () => {
    const items = integrationFinished(data, "c1", issues);
    expect(items.map((i) => i.id)).toEqual(["t-new", "id-TON-1", "t-old"]);
    const first = items[1];
    expect(first?.kind === "issue" && first.conversationName).toBe("Alice");
  });

  test("counts: server totals, at least what is listed; this week from the rows", () => {
    const items = integrationFinished(data, "c1", issues);
    const now = Date.parse("2026-12-15T12:00:00Z");
    expect(integrationFinishedStats(items, { doneIssues: 4, completedThreads: 1 }, now)).toEqual({
      issuesDone: 4,
      threadsFinished: 2,
      thisWeek: 2,
    });
    expect(integrationFinishedStats([], {}, now)).toEqual({ issuesDone: 0, threadsFinished: 0, thisWeek: 0 });
  });

  test("Progress keeps open and unloaded issues only", () => {
    const byCode = new Map(issues.map((i) => [i.code, i]));
    expect(openIssueCodes(["TON-1", "TON-2", "TON-3", "TON-404"], byCode)).toEqual(["TON-2", "TON-404"]);
  });
});

describe("paging", () => {
  test("pages of 20 with the remainder", () => {
    const list = Array.from({ length: 45 }, (_, i) => i);
    expect(pageOf(list, 1).items).toHaveLength(INTEGRATION_PAGE_SIZE);
    expect(pageOf(list, 1).remaining).toBe(25);
    expect(pageOf(list, 2).remaining).toBe(5);
    expect(pageOf(list, 3)).toEqual({ items: list, remaining: 0 });
    expect(pageOf(list, 0, 10).items).toHaveLength(10);
  });
});
