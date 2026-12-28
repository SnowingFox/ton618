import { QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Ton618ApiClient } from "../api/client";
import { shouldRetryQuery } from "../api/retry";
import {
  WorkspaceWSClient,
  type WSConnectionStatus,
} from "../api/ws-client";
import { dropRefusedAdmin } from "../queries/admin-access";
import { applyWorkspaceEventToQueryClient, queryKeys } from "../queries/keys";
import { forgetOpenThreads, listenForInvites } from "../queries/only-viewer-cache";
import { dropRefusedSandbox } from "../queries/sandbox-access-loss";
import { readComputersAfterReconnect } from "../queries/target-status";
import { dropRefusedCaptainStore, dropRefusedThread } from "../queries/thread-access-loss";
import { bindThreadSnapshots } from "../queries/thread-snapshots";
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
import type { WorkspaceEvent } from "../protocol/events";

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

/** The server said "no session" (TON-130 F10): retrying only repeats the 401. */
function isUnauthorizedError(error: unknown): boolean {
  if (!error || typeof error !== "object") return false;
  const e = error as { status?: number; code?: string };
  return e.status === 401 || e.code === "unauthorized";
}

/** The app's query client with its defaults (tests and embedders pass one to CoreProvider). */
export function createDefaultQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (error, query) => {
        dropRefusedThread(client, error, query);
        dropRefusedSandbox(client, error, query);
        dropRefusedCaptainStore(client, error, query.queryKey);
        dropRefusedAdmin(client, error, query);
      },
    }),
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
  return client;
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

  useEffect(
    () => bindThreadSnapshots(platform.snapshotCache, queryClient, platform.apiBaseUrl),
    [platform.snapshotCache, queryClient, platform.apiBaseUrl],
  );
  useEffect(() => listenForInvites(queryClient), [queryClient]);

  // The events socket needs a session: connect once `auth/me` answers (local mode answers for the
  // local owner), and close it again when that answer is a 401 or is dropped (sign-out). Before,
  // a signed-out /signin page kept retrying the socket against 401s (TON-130 F10).
  const [sessionReady, setSessionReady] = useState(false);
  useEffect(() => {
    if (!autoConnectWorkspaceEvents) return;
    const key = queryKeys.auth.me();
    // Only a real change sets state. This query sends an event for every render of every component
    // that reads it, and React keeps each same-value update until this provider renders again,
    // which it hardly ever does: half a million of them after 20 minutes (TON-360).
    let shown: boolean | undefined;
    const read = () => {
      const state = queryClient.getQueryState(key);
      const ready = Boolean(state?.data) && !isUnauthorizedError(state?.error);
      if (ready === shown) return;
      shown = ready;
      setSessionReady(ready);
    };
    read();
    // Cache events also fire while a component renders (its useQuery adds an observer), so the
    // read waits for a microtask: setting state here during another component's render is the
    // "Cannot update a component while rendering a different component" warning.
    let live = true;
    const unsubscribe = queryClient.getQueryCache().subscribe((event) => {
      if (event.query.queryHash === JSON.stringify(key)) queueMicrotask(() => live && read());
    });
    return () => {
      live = false;
      unsubscribe();
    };
  }, [autoConnectWorkspaceEvents, queryClient]);

  useEffect(() => {
    if (!autoConnectWorkspaceEvents || !sessionReady) {
      return;
    }
    let wasReconnecting = false;
    const unsubStatus = workspaceWs.onStatusChange((status) => {
      setWorkspaceWsStatus(status);
      if (status === "reconnecting") {
        wasReconnecting = true;
      } else if (status === "connected" && wasReconnecting) {
        wasReconnecting = false;
        // Back after a drop (a hot reload closes every socket): thread status events sent
        // meanwhile are gone, so refresh what thread glyphs and rows read (TON-138).
        // The open thread too: access to it may have been lost meanwhile (TON-360).
        void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
        // Somebody may have been invited or joined meanwhile.
        forgetOpenThreads(queryClient);
        void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.fleet.summary() });
        // A project may have been deleted, or the person's role changed (which closes the socket).
        void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
        // A computer may have gone away or come back.
        readComputersAfterReconnect(queryClient);
      }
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
  }, [autoConnectWorkspaceEvents, sessionReady, queryClient, workspaceWs]);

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

/** Calls `listener` for every workspace event this client receives (unsubscribes on unmount). */
export function useWorkspaceEvent(listener: (event: WorkspaceEvent) => void): void {
  const { workspaceWs } = useCore();
  const ref = useRef(listener);
  ref.current = listener;
  useEffect(() => workspaceWs.onEvent((event) => ref.current(event)), [workspaceWs]);
}
