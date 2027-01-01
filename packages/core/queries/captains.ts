import type { UndeliveredMessages } from "../protocol/undelivered-messages";
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  useApi,
} from "../platform/context";
import type {
  CaptainCard,
  CreateCaptainInput,
  FleetSummary,
  UpdateCaptainInput,
  BotMemory,
  BotSoul,
} from "../protocol/fleet";
import type {
  Thread,
} from "../protocol/targets";
import {
  queryKeys,
} from "./keys";
import {
  discardThreadSnapshot,
} from "./thread-snapshots";
import {
  type QueryOptionOverrides,
  combineEnabled,
} from "./query-options";

export function useCaptains(
  options?: QueryOptionOverrides<CaptainCard[], typeof queryKeys.captains.all>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 10_000,
    ...options,
    queryKey: queryKeys.captains.all,
    queryFn: ({ signal }) => api.listCaptains(signal),
  });
}

/** Managed connector agents (`captainKind === "connector"`), decoupled from sidebar Captains (TON-605). */
export function useConnectorAgents(
  options?: QueryOptionOverrides<CaptainCard[], typeof queryKeys.captains.connectors>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 10_000,
    ...options,
    queryKey: queryKeys.captains.connectors,
    queryFn: ({ signal }) => api.listConnectorAgents(signal),
  });
}

export function useCaptainCrew(
  captainId: string | null | undefined,
  options?: QueryOptionOverrides<
    Thread[],
    ReturnType<typeof queryKeys.captains.crew>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.captains.crew(captainId ?? ""),
    queryFn: ({ signal }) => api.listCaptainCrew(captainId ?? "", false, signal),
    enabled: combineEnabled(Boolean(captainId), options?.enabled),
  });
}

/**
 * A captain's crew including archived threads, each with its all-turn usage summary
 * (totalTokens, totalCostUsd, byModel). Used for the captain's usage breakdown and team total.
 */
export function useCaptainCrewUsage(
  captainId: string | null | undefined,
  options?: QueryOptionOverrides<
    Thread[],
    ReturnType<typeof queryKeys.captains.crewUsage>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.captains.crewUsage(captainId ?? ""),
    queryFn: ({ signal }) => api.listCaptainCrew(captainId ?? "", true, signal, true),
    enabled: combineEnabled(Boolean(captainId), options?.enabled),
  });
}

export function useFleetSummary(
  options?: QueryOptionOverrides<
    FleetSummary,
    ReturnType<typeof queryKeys.fleet.summary>
  >,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 5_000,
    ...options,
    queryKey: queryKeys.fleet.summary(),
    queryFn: ({ signal }) => api.getFleetSummary(signal),
  });
}

function invalidateCaptainQueries(
  queryClient: ReturnType<typeof useQueryClient>,
) {
  void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
  void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
  void queryClient.invalidateQueries({ queryKey: queryKeys.fleet.summary() });
  void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
}

export function useCreateCaptain() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainCard, Error, CreateCaptainInput>({
    mutationFn: (input) => api.createCaptain(input),
    onSuccess: () => invalidateCaptainQueries(queryClient),
  });
}

export function useUpdateCaptain() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    CaptainCard & UndeliveredMessages,
    Error,
    { id: string; patch: UpdateCaptainInput }
  >({
    mutationFn: ({ id, patch }) => api.updateCaptain(id, patch),
    onSuccess: (card, { id, patch }) => {
      if (patch.archived) discardThreadSnapshot(id);
      // The saved card is current: reopening Edit must never start from the pre-save copy (TON-333).
      if (card?.id) {
        queryClient.setQueryData(queryKeys.bots.card(card.id), card);
        queryClient.setQueryData<CaptainCard[]>(queryKeys.captains.all, (list) =>
          // The answer has no per-person fields (unread, TON-170): keep the cached one.
          list?.map((c) => (c.id === card.id ? { ...card, unread: c.unread } : c)),
        );
      }
      invalidateCaptainQueries(queryClient);
    },
  });
}

export function useRecruitCaptainCrew() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, { captainId: string; threadId: string }>({
    mutationFn: ({ captainId, threadId }) =>
      api.recruitCaptainCrew(captainId, threadId),
    onSuccess: () => invalidateCaptainQueries(queryClient),
  });
}

export function useReleaseCaptainCrew() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<UndeliveredMessages | undefined, Error, { captainId: string; threadId: string }>({
    mutationFn: ({ captainId, threadId }) =>
      api.releaseCaptainCrew(captainId, threadId),
    onSuccess: () => invalidateCaptainQueries(queryClient),
  });
}

/**
 * One Captain's card by id (GET /api/bots/{id}). The Captains list only covers the busiest
 * threads, so forms that edit a Captain missing from it load the card on its own (TON-333).
 */
export function useBotCard(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<CaptainCard, ReturnType<typeof queryKeys.bots.card>>,
) {
  const api = useApi();
  return useQuery({
    retry: false,
    ...options,
    queryKey: queryKeys.bots.card(botId ?? ""),
    queryFn: ({ signal }) => api.getBot(botId ?? "", signal),
    enabled: combineEnabled(Boolean(botId), options?.enabled),
  });
}

/** A bot's SOUL.md (read from its home on its target). */
export function useBotSoul(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<BotSoul, ReturnType<typeof queryKeys.bots.soul>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    retry: false,
    ...options,
    queryKey: queryKeys.bots.soul(botId ?? ""),
    queryFn: ({ signal }) => api.getBotSoul(botId ?? "", signal),
    enabled: combineEnabled(Boolean(botId), options?.enabled),
  });
}

/** A bot's MEMORY.md and memory/*.md notes. */
export function useBotMemory(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<
    BotMemory,
    ReturnType<typeof queryKeys.bots.memory>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    retry: false,
    ...options,
    queryKey: queryKeys.bots.memory(botId ?? ""),
    queryFn: ({ signal }) => api.getBotMemory(botId ?? "", signal),
    enabled: combineEnabled(Boolean(botId), options?.enabled),
  });
}

export function useSetBotSoul() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<BotSoul, Error, { botId: string; soul: string }>({
    mutationFn: ({ botId, soul }) => api.setBotSoul(botId, soul),
    onSuccess: (data, { botId }) => {
      queryClient.setQueryData(queryKeys.bots.soul(botId), data);
    },
  });
}

export function useAddBotMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<BotMemory, Error, { botId: string; fact: string }>({
    mutationFn: ({ botId, fact }) => api.addBotMemory(botId, fact),
    onSuccess: (data, { botId }) => {
      queryClient.setQueryData(queryKeys.bots.memory(botId), data);
    },
  });
}
