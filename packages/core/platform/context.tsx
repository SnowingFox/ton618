import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { Ton618ApiClient } from "../api/client";
import { shouldRetryQuery } from "../api/retry";
import {
  shouldRecoverWorkspaceState,
  WorkspaceWSClient,
  type WSConnectionStatus,
} from "../api/ws-client";
import { applyWorkspaceEventToQueryClient } from "../queries/keys";
import { useComposerStore } from "../stores/composer-store";
import { useShellStore } from "../stores/shell-store";
import { useThemeStore } from "../stores/theme-store";
import { bindUpdaterBridge } from "../stores/updater-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import {
  createBrowserStorage,
  getCoreStorageAdapter,
  setCoreStorageAdapter,
} from "./storage";
import type { PlatformAdapter, StorageAdapter } from "./types";

export interface CoreContextValue {
  platform: PlatformAdapter;
  storage: StorageAdapter;
  api: Ton618ApiClient;
  queryClient: QueryClient;
  workspaceWs: WorkspaceWSClient;
  workspaceWsStatus: WSConnectionStatus;
}

const CoreContext = createContext<CoreContextValue | null>(null);

export interface CoreProviderProps {
  platform: PlatformAdapter;
  storage?: StorageAdapter;
  queryClient?: QueryClient;
  autoConnectWorkspaceEvents?: boolean;
  children: ReactNode;
}

function createDefaultQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 10_000,
        retry: shouldRetryQuery,
        refetchOnWindowFocus: false,
      },
      mutations: {
        retry: 0,
      },
    },
  });
}

export function CoreProvider({
  platform,
  storage,
  queryClient: externalQueryClient,
  autoConnectWorkspaceEvents = true,
  children,
}: CoreProviderProps) {
  const resolvedStorage = useMemo<StorageAdapter>(
    () => storage ?? createBrowserStorage(),
    [storage],
  );

  const queryClient = useMemo<QueryClient>(
    () => externalQueryClient ?? createDefaultQueryClient(),
    [externalQueryClient],
  );

  // The platform's token source (an API key for remote servers; none for the local owner).
  const getAuthToken = platform.getAuthToken;
  const api = useMemo<Ton618ApiClient>(
    () => new Ton618ApiClient({ baseUrl: platform.apiBaseUrl, getAuthToken }),
    [platform.apiBaseUrl, getAuthToken],
  );

  const workspaceWs = useMemo<WorkspaceWSClient>(
    () => new WorkspaceWSClient({ wsBaseUrl: platform.wsBaseUrl, getAuthToken }),
    [platform.wsBaseUrl, getAuthToken],
  );

  const [workspaceWsStatus, setWorkspaceWsStatus] =
    useState<WSConnectionStatus>("idle");
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);

  useEffect(() => {
    if (getCoreStorageAdapter() !== resolvedStorage) {
      setCoreStorageAdapter(resolvedStorage);
      void useThemeStore.persist.rehydrate();
      void useShellStore.persist.rehydrate();
      void useComposerStore.persist.rehydrate();
      void useWorkspaceStore.persist.rehydrate();
    }
  }, [resolvedStorage]);

  useEffect(() => {
    return bindUpdaterBridge(platform.updater);
  }, [platform.updater]);

  useEffect(() => {
    if (!autoConnectWorkspaceEvents) {
      return;
    }
    let previousStatus = workspaceWs.getStatus();
    const unsubStatus = workspaceWs.onStatusChange((status) => {
      // /ws/events has no replay buffer: anything emitted while the socket was
      // down is lost, so recover by refetching active queries after a reconnect.
      if (shouldRecoverWorkspaceState(previousStatus, status)) {
        void queryClient.invalidateQueries({ refetchType: "active" });
      }
      previousStatus = status;
      setWorkspaceWsStatus(status);
    });
    const unsubEvents = workspaceWs.onEvent((event) => {
      applyWorkspaceEventToQueryClient(queryClient, event);
    });

    workspaceWs.connect();

    return () => {
      unsubStatus();
      unsubEvents();
      workspaceWs.close();
    };
  }, [autoConnectWorkspaceEvents, queryClient, workspaceWs]);

  useEffect(() => {
    if (!autoConnectWorkspaceEvents) {
      return;
    }
    const status = workspaceWs.getStatus();
    if (status === "idle" || status === "closed") {
      return;
    }
    if (workspaceWs.getConnectedWorkspaceId() !== activeWorkspaceId) {
      workspaceWs.reconnect();
    }
  }, [activeWorkspaceId, autoConnectWorkspaceEvents, workspaceWs]);

  const value = useMemo<CoreContextValue>(
    () => ({
      platform,
      storage: resolvedStorage,
      api,
      queryClient,
      workspaceWs,
      workspaceWsStatus,
    }),
    [
      platform,
      resolvedStorage,
      api,
      queryClient,
      workspaceWs,
      workspaceWsStatus,
    ],
  );

  return (
    <QueryClientProvider client={queryClient}>
      <CoreContext.Provider value={value}>{children}</CoreContext.Provider>
    </QueryClientProvider>
  );
}

export function useCore(): CoreContextValue {
  const ctx = useContext(CoreContext);
  if (!ctx) {
    throw new Error("useCore must be used within a <CoreProvider>");
  }
  return ctx;
}

export function useApi(): Ton618ApiClient {
  return useCore().api;
}

export function usePlatform(): PlatformAdapter {
  return useCore().platform;
}

export function useStorage(): StorageAdapter {
  return useCore().storage;
}

export function useWorkspaceWsStatus(): WSConnectionStatus {
  return useCore().workspaceWsStatus;
}
