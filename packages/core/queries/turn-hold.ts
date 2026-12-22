import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { TurnHold } from "../protocol/turn-hold";
import { queryKeys } from "./query-key-factory";

/** The operator's hold on new turns (TON-386), kept fresh while the page is open. */
export function useTurnHold() {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.admin.turnHold(),
    queryFn: ({ signal }) => api.turnHold.status(signal),
    refetchInterval: 3_000,
    retry: false,
  });
}

/** `minutes` holds new turns (`changeEnd` moves the end of the hold that is on); `null` resumes them. */
export function useSetTurnHold() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnHold, Error, { minutes: number | null; changeEnd?: boolean }>({
    mutationFn: ({ minutes, changeEnd }) => (minutes === null ? api.turnHold.resume() : api.turnHold.hold(minutes, changeEnd)),
    onSuccess: async (hold) => {
      // A status that was asked for before this action would undo it.
      await queryClient.cancelQueries({ queryKey: queryKeys.admin.turnHold(), exact: true });
      queryClient.setQueryData(queryKeys.admin.turnHold(), hold);
    },
  });
}
