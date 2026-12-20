import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { TurnReaction, TurnReactionsResponse } from "../api/client";
import { queryKeys } from "./keys";

export const DEFAULT_REACTION_MESSAGE_KEY = "assistant";

export interface ReactionChipGroup {
  emoji: string;
  count: number;
  mine: boolean;
  names: string[];
}

export function useTurnReactions(threadId: string, turnId: string) {
  const api = useApi();
  return useQuery<TurnReactionsResponse>({
    queryKey: queryKeys.reactions.turn(threadId, turnId),
    queryFn: ({ signal }) => api.listTurnReactions(threadId, turnId, signal),
    enabled: Boolean(threadId && turnId),
    staleTime: 30_000,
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
    mutationFn: ({ threadId, turnId, emoji, messageKey, toggle = true }) =>
      api.setTurnReaction(threadId, turnId, emoji, { messageKey, toggle }),
    onSuccess: (data, variables) => {
      queryClient.setQueryData(queryKeys.reactions.turn(variables.threadId, variables.turnId), data);
    },
  });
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
    const isMine = Boolean(viewerId && r.userId === viewerId);
    if (isMine) bucket.mine = true;
    const label = isMine
      ? "You"
      : r.userName?.trim() || memberNames?.get(r.userId) || "Someone";
    if (!bucket.names.includes(label)) bucket.names.push(label);
  }
  return Array.from(byEmoji.entries()).map(([emoji, v]) => ({
    emoji,
    count: v.count,
    mine: v.mine,
    names: v.names,
  }));
}
