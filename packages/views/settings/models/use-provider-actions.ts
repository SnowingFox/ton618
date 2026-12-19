import * as React from "react";
import {
  queryKeys,
  useCore,
  type DisconnectProviderResult,
  type ReconnectProviderResult,
  type RefreshProviderResult,
} from "@galaxia/core";

/**
 * Shared provider lifecycle actions (refresh models, disconnect, reconnect) with
 * coordinated React Query cache invalidation across models, providers, quotas,
 * gateway status, and bootstrap.
 */
export function useProviderActions() {
  const { api, queryClient } = useCore();
  const [refreshingId, setRefreshingId] = React.useState<string | null>(null);
  const [disconnectingId, setDisconnectingId] = React.useState<string | null>(
    null,
  );
  const [reconnectingId, setReconnectingId] = React.useState<string | null>(
    null,
  );

  const invalidateProviderCaches = React.useCallback(async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.models.all }),
      queryClient.invalidateQueries({ queryKey: queryKeys.providers.all }),
      queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all }),
      queryClient.invalidateQueries({ queryKey: queryKeys.gateway.status() }),
      queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() }),
    ]);
  }, [queryClient]);

  const refreshProvider = React.useCallback(
    async (
      id: string,
      opts?: { nodeId?: string; targetId?: string },
    ): Promise<RefreshProviderResult> => {
      setRefreshingId(id);
      try {
        const res = await api.refreshProvider(id, opts);
        await invalidateProviderCaches();
        return res;
      } finally {
        setRefreshingId((cur) => (cur === id ? null : cur));
      }
    },
    [api, invalidateProviderCaches],
  );

  const disconnectProvider = React.useCallback(
    async (id: string): Promise<DisconnectProviderResult> => {
      setDisconnectingId(id);
      try {
        const res = await api.disconnectProvider(id);
        await invalidateProviderCaches();
        return res;
      } finally {
        setDisconnectingId((cur) => (cur === id ? null : cur));
      }
    },
    [api, invalidateProviderCaches],
  );

  const reconnectProvider = React.useCallback(
    async (id: string): Promise<ReconnectProviderResult> => {
      setReconnectingId(id);
      try {
        const res = await api.reconnectProvider(id);
        await invalidateProviderCaches();
        return res;
      } finally {
        setReconnectingId((cur) => (cur === id ? null : cur));
      }
    },
    [api, invalidateProviderCaches],
  );

  return {
    refreshProvider,
    disconnectProvider,
    reconnectProvider,
    refreshingId,
    disconnectingId,
    reconnectingId,
    invalidateProviderCaches,
  };
}
