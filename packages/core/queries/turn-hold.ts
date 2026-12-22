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

/** `minutes` holds new turns (or moves the end of the hold); `null` resumes them. */
export function useSetTurnHold() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnHold, Error, { minutes: number | null }>({
    mutationFn: ({ minutes }) => (minutes === null ? api.turnHold.resume() : api.turnHold.hold(minutes)),
    onSuccess: (hold) => queryClient.setQueryData(queryKeys.admin.turnHold(), hold),
  });
}
