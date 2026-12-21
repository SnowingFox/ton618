import assert from "node:assert/strict";
import { afterEach, describe, it as test } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { Ton618ApiClient } from "../api/client";
import type { ThreadDetail, ThreadHistoryPage } from "../protocol/thread-detail";
import type { TurnReaction } from "../protocol/workstreams";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import {
  groupMessageReactions,
  isBotReaction,
  isOptimisticTurnId,
  seedThreadDetailReactions,
  seedThreadHistoryReactions,
  seedTurnReactionsCache,
} from "./reactions";

function makeReaction(
  turnId: string,
  emoji: string,
  opts: Partial<TurnReaction> = {},
): TurnReaction {
  return {
    turnId,
    threadId: "ws-1",
    messageKey: "assistant",
    userId: "u-ana",
    userName: "Ana Ruiz",
    emoji,
    createdAt: "2026-12-20T10:00:00Z",
    updatedAt: "2026-12-20T10:00:00Z",
    ...opts,
  };
}

function makeWorkstreamDetail(
  turns: Array<{ id: string }>,
  reactions?: TurnReaction[],
): Pick<ThreadDetail, "thread" | "turns" | "reactions"> {
  return {
    thread: {
      id: "ws-1",
      workspaceId: "w-1",
      targetId: "tgt-cloud",
      cwd: "/workspace",
      title: "Team room",
      harness: "claude-code",
      modelKey: "claude-sonnet-4-5",
      routeId: "official",
      effort: "medium",
      status: "idle",
      isCaptain: true,
      captainKind: "workstream",
      createdAt: "2026-12-20T10:00:00Z",
      updatedAt: "2026-12-20T10:00:00Z",
      lastActivityAt: "2026-12-20T10:00:00Z",
    },
    turns: turns.map((t, i) => ({
      id: t.id,
      threadId: "ws-1",
      turnIndex: i + 1,
      userMessage: `msg ${i + 1}`,
      harness: "claude-code",
      modelKey: "claude-sonnet-4-5",
      routeId: "official",
      status: "completed",
      startedAt: "2026-12-20T10:00:00Z",
    })),
    reactions,
  };
}

const origFetch = globalThis.fetch;

afterEach(() => {
  globalThis.fetch = origFetch;
});

describe("TON-296 turn reaction cache seeding & optimistic guard", () => {
  test("isOptimisticTurnId identifies optimistic-* turn IDs and rejects real IDs", () => {
    assert.equal(isOptimisticTurnId("optimistic-abc-123"), true);
    assert.equal(isOptimisticTurnId("optimistic-"), true);
    assert.equal(isOptimisticTurnId("turn-123"), false);
    assert.equal(isOptimisticTurnId("019abc"), false);
    assert.equal(isOptimisticTurnId(""), false);
    assert.equal(isOptimisticTurnId(undefined), false);
    assert.equal(isOptimisticTurnId(null), false);
  });

  test("seedThreadDetailReactions populates every turn in the window and skips optimistic IDs", () => {
    const qc = new QueryClient();
    const r1 = makeReaction("turn-1", "👍", { messageKey: "user" });
    const r2 = makeReaction("turn-1", "🎉", { messageKey: "assistant" });
    const r3 = makeReaction("turn-3", "❤️", { userId: "u-ben", userName: "Ben" });

    seedThreadDetailReactions(
      qc,
      "ws-1",
      makeWorkstreamDetail(
        [{ id: "turn-1" }, { id: "turn-2" }, { id: "turn-3" }, { id: "optimistic-99" }],
        [r1, r2, r3],
      ),
      1_000,
    );

    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-1")), {
      reactions: [r1, r2],
    });
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-2")), {
      reactions: [],
    });
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-3")), {
      reactions: [r3],
    });
    assert.equal(qc.getQueryData(queryKeys.reactions.turn("ws-1", "optimistic-99")), undefined);
  });

  test("seedThreadDetailReactions clears stale reactions on workstream threads when server omits empty reactions", () => {
    const qc = new QueryClient();
    qc.setQueryData(
      queryKeys.reactions.turn("ws-1", "turn-1"),
      { reactions: [makeReaction("turn-1", "👍")] },
      { updatedAt: 500 },
    );

    seedThreadDetailReactions(qc, "ws-1", makeWorkstreamDetail([{ id: "turn-1" }], undefined), 1_000);
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-1")), { reactions: [] });
  });

  test("seedTurnReactionsCache overwrites unseeded initialData but does not clobber newer mutations", () => {
    const qc = new QueryClient();
    const fetchedAt = 1_000;

    // Turn 1 only has initialData (dataUpdateCount === 0, newer timestamp T=1_050 from snapshot mount).
    const obs = new QueryObserver(qc, {
      queryKey: queryKeys.reactions.turn("ws-1", "turn-1"),
      queryFn: async () => ({ reactions: [] }),
      staleTime: Infinity,
      initialData: { reactions: [] },
      initialDataUpdatedAt: 1_050,
    });
    const unsub = obs.subscribe(() => {});

    // Turn 2 received a real user mutation at T=1_080 (after fetchedAt=1_000).
    const freshMutationReaction = makeReaction("turn-2", "✅");
    qc.setQueryData(
      queryKeys.reactions.turn("ws-1", "turn-2"),
      { reactions: [freshMutationReaction] },
      { updatedAt: 1_080 },
    );

    const serverReaction1 = makeReaction("turn-1", "🎉");
    seedTurnReactionsCache(
      qc,
      "ws-1",
      [{ id: "turn-1" }, { id: "turn-2" }],
      [serverReaction1],
      fetchedAt,
    );

    // initialData WAS replaced with server reactions.
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-1")), {
      reactions: [serverReaction1],
    });
    // Newer mutation was NOT clobbered by older ThreadDetail response.
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-2")), {
      reactions: [freshMutationReaction],
    });
    unsub();
  });

  test("seedThreadHistoryReactions populates older history page turns", () => {
    const qc = new QueryClient();
    const rOld = makeReaction("turn-old-1", "👀");
    const page: Pick<ThreadHistoryPage, "turns" | "reactions"> = {
      turns: [
        {
          id: "turn-old-1",
          threadId: "ws-1",
          turnIndex: 1,
          userMessage: "older 1",
          harness: "claude-code",
          modelKey: "claude-sonnet-4-5",
          routeId: "official",
          status: "completed",
          startedAt: "2026-12-20T09:00:00Z",
        },
        {
          id: "turn-old-2",
          threadId: "ws-1",
          turnIndex: 2,
          userMessage: "older 2",
          harness: "claude-code",
          modelKey: "claude-sonnet-4-5",
          routeId: "official",
          status: "completed",
          startedAt: "2026-12-20T09:05:00Z",
        },
      ],
      reactions: [rOld],
    };

    seedThreadHistoryReactions(qc, "ws-1", page, 2_000);
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-old-1")), {
      reactions: [rOld],
    });
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-old-2")), {
      reactions: [],
    });
  });

  test("turn.reaction workspace event triggers a targeted refetch for ONLY the affected real turn", async () => {
    const fetchedUrls: string[] = [];
    const updatedReaction = makeReaction("turn-2", "❤️", { userId: "u-ben", userName: "Ben" });
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      fetchedUrls.push(url);
      return new Response(JSON.stringify({ reactions: [updatedReaction] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const api = new Ton618ApiClient({ baseUrl: "http://127.0.0.1:1" });
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    const unsubs: Array<() => void> = [];
    for (const turnId of ["turn-1", "turn-2", "turn-3", "optimistic-4"]) {
      const enabled = !isOptimisticTurnId(turnId);
      const obs = new QueryObserver(qc, {
        queryKey: queryKeys.reactions.turn("ws-1", turnId),
        queryFn: ({ signal }) => api.listTurnReactions("ws-1", turnId, signal),
        enabled,
        staleTime: Infinity,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
        initialData: { reactions: [] },
      });
      unsubs.push(obs.subscribe(() => {}));
    }

    await new Promise((r) => setTimeout(r, 20));
    assert.deepEqual(fetchedUrls, []);

    // WS event for turn-2 refetches ONLY turn-2.
    applyWorkspaceEventToQueryClient(qc, {
      type: "turn.reaction",
      threadId: "ws-1",
      turnId: "turn-2",
    });
    // Even a stray event targeting an optimistic ID must never fetch.
    applyWorkspaceEventToQueryClient(qc, {
      type: "turn.reaction",
      threadId: "ws-1",
      turnId: "optimistic-4",
    });

    await new Promise((r) => setTimeout(r, 30));
    assert.deepEqual(fetchedUrls, ["http://127.0.0.1:1/api/threads/ws-1/turns/turn-2/reactions"]);
    assert.deepEqual(qc.getQueryData(queryKeys.reactions.turn("ws-1", "turn-2")), {
      reactions: [updatedReaction],
    });

    for (const unsub of unsubs) unsub();
  });

  test("TON-317 groupMessageReactions attributes bot reactions to captain name without marking mine", () => {
    const botReaction = makeReaction("turn-1", "👍", {
      messageKey: "user",
      actorKind: "bot",
      userId: "",
      botId: "cap-aaa",
      userName: "aaa",
    });
    const botFallbackReaction = makeReaction("turn-1", "🎉", {
      messageKey: "user",
      actorKind: "bot",
      userId: "",
      botId: "cap-aaa",
      userName: "",
    });
    const humanReaction = makeReaction("turn-1", "👍", {
      messageKey: "user",
      actorKind: "user",
      userId: "u-ana",
      userName: "Ana Ruiz",
    });

    assert.equal(isBotReaction(botReaction), true);
    assert.equal(isBotReaction(humanReaction), false);

    const groupedOnlyBot = groupMessageReactions(
      [botReaction, botFallbackReaction],
      "user",
      "u-ana",
      new Map([["u-ana", "Ana Ruiz"]]),
      new Map([["cap-aaa", "Captain AAA"]]),
    );
    assert.deepEqual(groupedOnlyBot, [
      { emoji: "👍", count: 1, mine: false, names: ["aaa"] },
      { emoji: "🎉", count: 1, mine: false, names: ["Captain AAA"] },
    ]);

    const groupedMixed = groupMessageReactions([botReaction, humanReaction], "user", "u-ana");
    assert.deepEqual(groupedMixed, [
      { emoji: "👍", count: 2, mine: true, names: ["aaa", "You"] },
    ]);
  });
});
