import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { TurnReactionsResponse } from "../api/client";
import { queryKeys } from "./keys";

export function useTurnReactions(threadId: string, turnId: string) {
  const api = useApi();
  return useQuery<TurnReactionsResponse>({
    queryKey: queryKeys.reactions.turn(threadId, turnId),
    queryFn: ({ signal }) => api.listTurnReactions(threadId, turnId, signal),
    enabled: Boolean(threadId && turnId),
    staleTime: 30_000,
  });
}

export function useSetTurnReaction() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnReactionsResponse, Error, { threadId: string; turnId: string; emoji: string | null }>({
    mutationFn: ({ threadId, turnId, emoji }) => api.setTurnReaction(threadId, turnId, emoji),
    onSuccess: (data, variables) => {
      queryClient.setQueryData(queryKeys.reactions.turn(variables.threadId, variables.turnId), data);
    },
  });
}
