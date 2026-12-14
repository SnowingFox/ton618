import { describe, expect, test } from "bun:test";
import type { IntegrationConversation, IntegrationProviderSummary, PullRequestInfo } from "@ton618/core";
import {
  cleanLarkDisplayName,
  conversationInitials,
  conversationMetaLine,
  conversationPreview,
  conversationPullRequests,
  conversationWorkStats,
  countIntegrationFilters,
  filterIntegrationConversations,
  integrationAttentionCount,
  integrationNeedsYouNotice,
  integrationSummaryLine,
  looksLikeLarkRawId,
  messageAuthor,
  providerOverviewTotals,
  safeConversationName,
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

  test("attention badge skips muted conversations", () => {
    expect(integrationAttentionCount(list)).toBe(2);
  });
});

describe("summary and row copy", () => {
  const p: IntegrationProviderSummary = {
    kind: "lark", label: "Lark", connectorId: "c1", status: "running",
    dms: 2, groups: 1, active: 3, needsYou: 1, unread: 0, issuesToday: 1,
  };
  test("Overview line pluralizes and omits zero extras", () => {
    expect(integrationSummaryLine(p)).toBe("Lark · 2 DMs · 1 group · 3 active · 1 issue today");
    expect(integrationSummaryLine({ ...p, dms: 1, groups: 0, active: 0, issuesToday: 2 })).toBe(
      "Lark · 1 DM · 0 groups · 2 issues today",
    );
  });

  test("meta line, authors and previews", () => {
    expect(conversationMetaLine({ crewCount: 2, issueCount: 1 })).toBe("2 crew · 1 issue");
    expect(conversationMetaLine({ crewCount: 0, issueCount: 0 })).toBe("");
    expect(messageAuthor({ direction: "out", senderKind: "owner" }, "ton618")).toBe("You");
    expect(messageAuthor({ direction: "out", senderKind: "bot" }, "ton618")).toBe("ton618");
    // The connector's own notices (the /issue confirmation) are not the captain's words.
    expect(messageAuthor({ direction: "out", senderKind: "connector" }, "ton618")).toBe("Lark");
    expect(messageAuthor({ direction: "in", senderKind: "external", senderName: "Alice" }, "ton618")).toBe("Alice");
    const last = { id: "m", conversationId: "x", createdAt: "", text: "on  it\n now" };
    expect(conversationPreview(conv({ id: "x", lastMessage: { ...last, direction: "out", senderKind: "bot" } }), "ton618")).toBe(
      "ton618: on it now",
    );
    expect(conversationPreview(conv({ id: "x", lastMessage: { ...last, direction: "in", senderKind: "external" } }), "ton618")).toBe(
      "on it now",
    );
    expect(conversationPreview(conv({ id: "x", meta: { lastMessageText: "hi" } }), "ton618")).toBe("hi");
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

describe("Lark display name sanitization & overview stats", () => {
  test("never exposes raw Lark open_ids as display names or message authors", () => {
    expect(looksLikeLarkRawId("ou_54f46a45bb8d2fecc7af1c5a0f7c1000")).toBe(true);
    expect(looksLikeLarkRawId("Alice Chen")).toBe(false);
    expect(cleanLarkDisplayName("ou_54f46a45bb8d2fecc7af1c5a0f7c1000")).toBe("");
    expect(cleanLarkDisplayName("Alice Chen (ou_54f46a45bb8d2fecc7af1c5a0f7c1000)")).toBe("Alice Chen");

    expect(
      safeConversationName(
        conv({
          id: "raw",
          name: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000",
          meta: { sender: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000" },
        }),
        "Feishu",
      ),
    ).toBe("Feishu user");

    expect(
      messageAuthor(
        { direction: "in", senderKind: "external", senderName: "ou_54f46a45bb8d2fecc7af1c5a0f7c1000" },
        "ton618",
      ),
    ).toBe("Someone");

    expect(conversationInitials("Alice Chen")).toBe("AC");
    expect(conversationInitials("林伟")).toBe("林");
    expect(conversationInitials("Core Infra · topic")).toBe("CI");
  });

  test("computes per-conversation and provider overview work totals", () => {
    const c1 = conv({
      id: "c1",
      status: "running",
      workingThreadCount: 2,
      completedCrewCount: 3,
      issueCount: 4,
      openIssueCount: 1,
      doneIssueCount: 3,
    });
    expect(conversationWorkStats(c1)).toEqual({
      workingThreads: 2,
      completedThreads: 3,
      openIssues: 1,
      doneIssues: 3,
      totalIssues: 4,
    });

    const totals = providerOverviewTotals(
      {
        kind: "lark",
        label: "Feishu",
        connectorId: "c1",
        status: "running",
        dms: 1,
        groups: 0,
        active: 1,
        workingThreads: 2,
        completedThreads: 3,
        needsYou: 1,
        unread: 0,
        openIssues: 1,
        doneIssues: 3,
        issuesToday: 1,
      },
      [c1],
    );
    expect(totals).toEqual({
      workingThreads: 2,
      completedTasks: 6,
      needsYou: 1,
      openIssues: 1,
      doneIssues: 3,
      conversations: 1,
    });
  });
});
