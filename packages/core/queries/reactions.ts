import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { TurnReaction, TurnReactionsResponse } from "../api/client";
import type { ThreadDetail, ThreadHistoryPage, TurnRecord } from "../protocol/targets";
import { usesChatLayout } from "../protocol/workstreams";
import { queryKeys } from "./keys";

export const DEFAULT_REACTION_MESSAGE_KEY = "assistant";

const EMPTY_TURN_REACTIONS: TurnReactionsResponse = { reactions: [] };

/** True for client-only optimistic turn IDs (`optimistic-<uuid>`) that do not exist on the server yet. */
export function isOptimisticTurnId(turnId: string | null | undefined): boolean {
  return Boolean(turnId && turnId.startsWith("optimistic-"));
}

export interface ReactionChipGroup {
  emoji: string;
  count: number;
  mine: boolean;
  names: string[];
}

/**
 * Seeds per-turn reaction query entries from a batched `ThreadDetail` / `ThreadHistoryPage`
 * payload so mounting dozens of chat bubbles fires zero per-turn `GET .../reactions` requests
 * (TON-296), while preserving any newer mutation or live WS refetch that finished after `fetchedAt`.
 */
export function seedTurnReactionsCache(
  queryClient: QueryClient,
  threadId: string,
  turns: readonly Pick<TurnRecord, "id">[],
  reactions: readonly TurnReaction[] | undefined,
  fetchedAt = Date.now(),
): void {
  if (!threadId || turns.length === 0) return;
  const byTurn = new Map<string, TurnReaction[]>();
  if (reactions && reactions.length > 0) {
    for (const r of reactions) {
      if (!r.turnId || isOptimisticTurnId(r.turnId)) continue;
      let bucket = byTurn.get(r.turnId);
      if (!bucket) {
        bucket = [];
        byTurn.set(r.turnId, bucket);
      }
      bucket.push(r);
    }
  }
  for (const turn of turns) {
    if (!turn.id || isOptimisticTurnId(turn.id)) continue;
    const key = queryKeys.reactions.turn(threadId, turn.id);
    const state = queryClient.getQueryState(key);
    if (
      state &&
      (state.fetchStatus === "fetching" ||
        (state.dataUpdateCount > 0 && state.dataUpdatedAt > fetchedAt))
    ) {
      continue;
    }
    queryClient.setQueryData<TurnReactionsResponse>(
      key,
      { reactions: byTurn.get(turn.id) ?? [] },
      { updatedAt: fetchedAt },
    );
  }
}

export function seedThreadDetailReactions(
  queryClient: QueryClient,
  threadId: string,
  detail: Pick<ThreadDetail, "thread" | "turns" | "reactions">,
  fetchedAt = Date.now(),
): void {
  if (detail.reactions === undefined && !usesChatLayout(detail.thread)) return;
  seedTurnReactionsCache(queryClient, threadId, detail.turns, detail.reactions, fetchedAt);
}

export function seedThreadHistoryReactions(
  queryClient: QueryClient,
  threadId: string,
  page: Pick<ThreadHistoryPage, "turns" | "reactions">,
  fetchedAt = Date.now(),
): void {
  if (page.reactions === undefined) {
    const detail = queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId));
    if (!usesChatLayout(detail?.thread)) return;
  }
  seedTurnReactionsCache(queryClient, threadId, page.turns, page.reactions, fetchedAt);
}

/**
 * Reads cached reactions for a single turn. Initial data comes from the batched `ThreadDetail`
 * and `ThreadHistoryPage` responses (seeded via `seedTurnReactionsCache`), so mounting chat turns
 * never triggers an N+1 fetch storm or 404s on `optimistic-*` turn IDs (TON-296).
 *
 * Realtime `turn.reaction` workspace events still invalidate `queryKeys.reactions.turn(threadId, turnId)`
 * and trigger a single targeted refetch for that specific turn only.
 */
export function useTurnReactions(threadId: string, turnId: string) {
  const api = useApi();
  const enabled = Boolean(threadId && turnId && !isOptimisticTurnId(turnId));
  return useQuery<TurnReactionsResponse>({
    queryKey: queryKeys.reactions.turn(threadId, turnId),
    queryFn: ({ signal }) => {
      if (!threadId || !turnId || isOptimisticTurnId(turnId)) {
        return Promise.resolve(EMPTY_TURN_REACTIONS);
      }
      return api.listTurnReactions(threadId, turnId, signal);
    },
    enabled,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    initialData: EMPTY_TURN_REACTIONS,
  });
}

export interface SetTurnReactionInput {
  threadId: string;
  turnId: string;
  emoji: string | null;
  messageKey?: string;
  toggle?: boolean;
}

export function useSetTurnReaction() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnReactionsResponse, Error, SetTurnReactionInput>({
    mutationFn: ({ threadId, turnId, emoji, messageKey, toggle = true }) => {
      if (!threadId || !turnId || isOptimisticTurnId(turnId)) {
        return Promise.reject(new Error("Cannot react to a message before it is sent"));
      }
      return api.setTurnReaction(threadId, turnId, emoji, { messageKey, toggle });
    },
    onSuccess: (data, variables) => {
      queryClient.setQueryData(queryKeys.reactions.turn(variables.threadId, variables.turnId), data);
    },
  });
}

/** True when a persisted reaction was placed by a bot/captain actor rather than a human user. */
export function isBotReaction(reaction: Pick<TurnReaction, "actorKind" | "userId" | "botId">): boolean {
  return reaction.actorKind === "bot" || (!reaction.userId && Boolean(reaction.botId));
}

/**
 * Groups persisted reactions for a single message bubble (`messageKey`) into display chips
 * (emoji + count + whether viewer reacted + display names for the tooltip).
 */
export function groupMessageReactions(
  reactions: readonly TurnReaction[] | undefined,
  messageKey: string,
  viewerId?: string,
  memberNames?: ReadonlyMap<string, string>,
  botNames?: ReadonlyMap<string, string>,
): ReactionChipGroup[] {
  if (!reactions || reactions.length === 0) return [];
  const key = messageKey || DEFAULT_REACTION_MESSAGE_KEY;
  const byEmoji = new Map<string, { count: number; mine: boolean; names: string[] }>();
  for (const r of reactions) {
    const rKey = r.messageKey || DEFAULT_REACTION_MESSAGE_KEY;
    if (rKey !== key || !r.emoji) continue;
    let bucket = byEmoji.get(r.emoji);
    if (!bucket) {
      bucket = { count: 0, mine: false, names: [] };
      byEmoji.set(r.emoji, bucket);
    }
    bucket.count += 1;
    const isBot = isBotReaction(r);
    const isMine = !isBot && Boolean(viewerId && r.userId === viewerId);
    if (isMine) bucket.mine = true;
    const label = isMine
      ? "You"
      : isBot
        ? r.userName?.trim() || (r.botId ? botNames?.get(r.botId) : undefined) || "Captain"
        : r.userName?.trim() || (r.userId ? memberNames?.get(r.userId) : undefined) || "Someone";
    if (!bucket.names.includes(label)) bucket.names.push(label);
  }
  return Array.from(byEmoji.entries()).map(([emoji, v]) => ({
    emoji,
    count: v.count,
    mine: v.mine,
    names: v.names,
  }));
}
