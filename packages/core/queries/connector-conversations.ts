import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  useApi,
} from "../platform/context";
import type {
  Connector,
  ConnectorReplyResult,
  ConnectorTestResult,
  CreateConnectorInput,
  ExternalConversation,
  BotIntegrations,
  IntegrationConversationDetail,
  UpdateConversationInput,
  UpdateConnectorInput,
} from "../protocol/connectors";
import {
  queryKeys,
} from "./keys";
import type {
  QueryOptionOverrides,
} from "./query-options";

/** Connectors with live runner status (refreshed by `connectors.updated` workspace events). */
export function useConnectors(
  options?: QueryOptionOverrides<Connector[], typeof queryKeys.connectors.all>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 30_000,
    ...options,
    queryKey: queryKeys.connectors.all,
    queryFn: ({ signal }) => api.listConnectors(signal),
  });
}

/** External conversations (Lark chats, GitHub issues/PRs), newest activity first. */
export function useExternalConversations(
  params: { connectorId?: string; botId?: string } = {},
  options?: QueryOptionOverrides<
    ExternalConversation[],
    ReturnType<typeof queryKeys.connectors.conversations>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.connectors.conversations(params.connectorId, params.botId),
    queryFn: ({ signal }) => api.listExternalConversations(params, signal),
  });
}

function invalidateConnectorQueries(queryClient: ReturnType<typeof useQueryClient>) {
  void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
}

export function useCreateConnector() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Connector, Error, CreateConnectorInput>({
    mutationFn: (input) => api.createConnector(input),
    onSuccess: () => invalidateConnectorQueries(queryClient),
  });
}

export function useUpdateConnector() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Connector, Error, { id: string; patch: UpdateConnectorInput }>({
    mutationFn: ({ id, patch }) => api.updateConnector(id, patch),
    onSuccess: (updated) => {
      queryClient.setQueryData<Connector[]>(queryKeys.connectors.all, (prev) =>
        Array.isArray(prev)
          ? prev.map((c) => (c.id === updated.id ? updated : c))
          : prev,
      );
      invalidateConnectorQueries(queryClient);
    },
  });
}

export function useDeleteConnector() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteConnector(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<Connector[]>(queryKeys.connectors.all, (prev) =>
        Array.isArray(prev) ? prev.filter((c) => c.id !== id) : prev,
      );
      invalidateConnectorQueries(queryClient);
    },
  });
}

export function useTestConnector() {
  const api = useApi();
  return useMutation<ConnectorTestResult, Error, string>({
    mutationFn: (id) => api.testConnector(id),
  });
}

export function useReplyExternalConversation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ConnectorReplyResult,
    Error,
    { conversationId: string; text: string },
    { prev?: IntegrationConversationDetail }
  >({
    mutationFn: ({ conversationId, text }) =>
      api.replyExternalConversation(conversationId, text),
    // Optimistic: the reply shows in an open conversation the moment it is sent.
    onMutate: async ({ conversationId, text }) => {
      const key = queryKeys.connectors.conversationDetail(conversationId);
      await queryClient.cancelQueries({ queryKey: key });
      const prev = queryClient.getQueryData<IntegrationConversationDetail>(key);
      if (prev) {
        queryClient.setQueryData<IntegrationConversationDetail>(key, {
          ...prev,
          messages: [
            ...prev.messages,
            {
              id: `optimistic-${Date.now()}`,
              conversationId,
              direction: "out",
              senderKind: "owner",
              text: text.trim(),
              createdAt: new Date().toISOString(),
            },
          ],
        });
      }
      return { prev };
    },
    onError: (_err, { conversationId }, ctx) => {
      if (ctx?.prev) {
        queryClient.setQueryData(queryKeys.connectors.conversationDetail(conversationId), ctx.prev);
      }
    },
    onSettled: () => invalidateConnectorQueries(queryClient),
  });
}

/** How often an open Integrations view re-reads conversation states (live progress). */
export const INTEGRATIONS_POLL_MS = 10_000;

/** A captain's integration conversations with per-provider counts. */
export function useBotIntegrations(
  botId: string | undefined,
  options?: QueryOptionOverrides<
    BotIntegrations,
    ReturnType<typeof queryKeys.connectors.integrations>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 5_000,
    enabled: Boolean(botId),
    ...options,
    queryKey: queryKeys.connectors.integrations(botId ?? ""),
    queryFn: ({ signal }) => api.getBotIntegrations(botId ?? "", signal),
  });
}

/** One integration conversation: message log, thread, crew and issues. */
export function useConversationDetail(
  conversationId: string | undefined,
  options?: QueryOptionOverrides<
    IntegrationConversationDetail,
    ReturnType<typeof queryKeys.connectors.conversationDetail>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 3_000,
    enabled: Boolean(conversationId),
    ...options,
    queryKey: queryKeys.connectors.conversationDetail(conversationId ?? ""),
    queryFn: ({ signal }) => api.getConversationDetail(conversationId ?? "", signal),
  });
}

/** Mute / pause / mark read. Optimistic on the captain's list. */
export function useUpdateConversation(botId?: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ExternalConversation,
    Error,
    { conversationId: string; patch: UpdateConversationInput },
    { prev?: BotIntegrations }
  >({
    mutationFn: ({ conversationId, patch }) => api.updateConversation(conversationId, patch),
    onMutate: ({ conversationId, patch }) => {
      if (!botId) return {};
      const key = queryKeys.connectors.integrations(botId);
      const prev = queryClient.getQueryData<BotIntegrations>(key);
      if (prev) {
        queryClient.setQueryData<BotIntegrations>(key, {
          ...prev,
          conversations: prev.conversations.map((c) =>
            c.id !== conversationId
              ? c
              : {
                  ...c,
                  ...(patch.muted !== undefined ? { muted: patch.muted } : {}),
                  ...(patch.paused !== undefined
                    ? { paused: patch.paused, status: patch.paused ? "paused" : c.status === "paused" ? "idle" : c.status }
                    : {}),
                  ...(patch.read ? { unread: false } : {}),
                },
          ),
        });
      }
      return { prev };
    },
    onError: (_err, _vars, ctx) => {
      if (botId && ctx?.prev) {
        queryClient.setQueryData(queryKeys.connectors.integrations(botId), ctx.prev);
      }
    },
    onSettled: () => invalidateConnectorQueries(queryClient),
  });
}
