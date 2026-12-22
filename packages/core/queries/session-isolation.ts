import type { Query, QueryClient } from "@tanstack/react-query";
import { forgetAllOwnTurns } from "../ads/own-turns";
import type { WorkspaceWSClient } from "../api/ws-client";
import { getCoreStorageAdapter } from "../platform/storage";
import type { AuthMe } from "../protocol/auth";
import { useComposerStore } from "../stores/composer-store";
import { useShellStore } from "../stores/shell-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { resetCloudManualSleepState } from "./cloud-manual-sleep";
import { queryKeys } from "./keys";
import { clearThreadSnapshots } from "./thread-snapshots";

export type ClientStateResetScope = "auth" | "workspace";
export type ClientStateResetListener = (scope: ClientStateResetScope) => void;

const resetListeners = new Set<ClientStateResetListener>();

/**
 * View-layer persisted storage keys wiped on auth changes even if the owning
 * view module was never imported during this SPA session (TON-292).
 */
const PERSISTED_VIEW_STORAGE_KEYS = [
  "ton618.workspace-panel",
  "ton618.side-chats",
] as const;

/** The same for values with one key each: answers typed or being sent in a captain chat (TON-387). */
const PERSISTED_VIEW_STORAGE_PREFIXES = ["needs-you:", "needs-you-submission:"] as const;

const NON_WORKSPACE_QUERY_ROOTS = new Set([
  "health",
  "desktop",
  "devAuth",
  "auth",
  "invitations",
]);

/**
 * Register a cleanup callback run on auth changes ("auth") and workspace switches
 * ("workspace"). Keeps `@ton618/core` decoupled from view-layer stores and caches
 * such as `workspacePanelStore`, `sideChatStore`, and `shellSessionCache`.
 */
export function registerClientStateResetListener(
  listener: ClientStateResetListener,
): () => void {
  resetListeners.add(listener);
  return () => {
    resetListeners.delete(listener);
  };
}

function notifyResetListeners(scope: ClientStateResetScope): void {
  for (const listener of resetListeners) {
    try {
      listener(scope);
    } catch {
      // One failing listener must never block the rest of session cleanup.
    }
  }
}

/**
 * True for queries whose data belongs to the active workspace (threads, projects,
 * drive, cloud, outcomes, workstreams, automations, flows, etc.). Allowlisting the
 * tiny set of server/user-level roots ensures newly added workspace queries are
 * automatically isolated on workspace switch (TON-292).
 */
export function isWorkspaceScopedQuery(query: Pick<Query, "queryKey">): boolean {
  const root = query.queryKey[0];
  if (typeof root !== "string") return true;
  // Unlike the account endpoints, whoami includes the role in the active workspace.
  if (root === "auth" && query.queryKey[1] === "whoami") return true;
  if (NON_WORKSPACE_QUERY_ROOTS.has(root)) return false;
  // `["workspaces"]` is the user's workspace list; deeper keys hold workspace members/invites.
  if (root === "workspaces" && query.queryKey.length === 1) return false;
  return true;
}

function resetPersistedAuthStores(clearWorkspaceStorage: boolean): void {
  forgetAllOwnTurns();
  clearThreadSnapshots();
  useThreadStreamStore.getState().reset();
  useComposerStore.getState().reset();
  void useComposerStore.persist?.clearStorage?.();
  useThreadInteractionStore.getState().reset();
  void useThreadInteractionStore.persist?.clearStorage?.();
  useShellStore.getState().reset();
  void useShellStore.persist?.clearStorage?.();
  useWorkspaceStore.getState().clear();
  if (clearWorkspaceStorage) {
    void useWorkspaceStore.persist?.clearStorage?.();
  }
  resetCloudManualSleepState();
  const storage = getCoreStorageAdapter();
  const prefixed = storage.keys().filter((key) => PERSISTED_VIEW_STORAGE_PREFIXES.some((prefix) => key.startsWith(prefix)));
  for (const key of [...PERSISTED_VIEW_STORAGE_KEYS, ...prefixed]) {
    try {
      void storage.removeItem(key);
    } catch {
      // Storage unavailable; in-memory stores were already reset.
    }
  }
  notifyResetListeners("auth");
}

function resetAndClearQueries(
  queryClient: QueryClient,
  predicate?: (query: Query) => boolean,
): void {
  void queryClient.cancelQueries(predicate ? { predicate } : undefined);
  const cache = queryClient.getQueryCache();
  for (const query of cache.getAll()) {
    if (!predicate || predicate(query)) {
      query.reset();
    }
  }
  if (predicate) {
    queryClient.removeQueries({ predicate });
  } else {
    queryClient.clear();
  }
}

export interface AuthResetOptions {
  queryClient: QueryClient;
  workspaceWs?: Pick<WorkspaceWSClient, "close" | "reconnect" | "getStatus">;
  /** When signing IN, apply the new session's metadata immediately after wiping prior state. */
  nextSession?: {
    csrfToken?: string | null;
    workspaceId?: string | null;
    userId?: string | null;
  };
  /** Keep `["devAuth", ...]` personas cached on TON618_DEV_AUTH servers. */
  preserveDevAuth?: boolean;
}

/**
 * Wipe all user- and workspace-scoped client state on SPA sign-out or sign-in:
 * closes the workspace WS, cancels & clears TanStack Query caches, resets all
 * core/view stores (in-memory and persisted) and shell session caches (TON-292).
 */
export function resetClientStateForAuthChange(options: AuthResetOptions): void {
  options.workspaceWs?.close();
  const hasNextSession = Boolean(
    options.nextSession?.csrfToken ||
      options.nextSession?.workspaceId ||
      options.nextSession?.userId,
  );
  resetPersistedAuthStores(!hasNextSession);

  if (options.nextSession) {
    const store = useWorkspaceStore.getState();
    if (options.nextSession.csrfToken) {
      store.setCsrfToken(options.nextSession.csrfToken);
    }
    if (options.nextSession.workspaceId) {
      store.setActiveWorkspaceId(options.nextSession.workspaceId);
    }
    if (options.nextSession.userId) {
      store.setLastUserId(options.nextSession.userId);
    }
  }

  if (options.preserveDevAuth) {
    resetAndClearQueries(options.queryClient, (q) => q.queryKey[0] !== "devAuth");
  } else {
    resetAndClearQueries(options.queryClient);
  }
}

export interface WorkspaceSwitchResetOptions {
  queryClient: QueryClient;
  workspaceWs?: Pick<WorkspaceWSClient, "reconnect" | "getStatus"> & {
    getConnectedWorkspaceId?: () => string | null;
  };
  nextWorkspaceId: string;
  /** Skip invalidating auth.me (e.g. when called while syncing a fresh auth.me response). */
  skipAuthMeInvalidate?: boolean;
}

/**
 * Isolate client state on workspace switch, creation, or invitation join:
 * updates `activeWorkspaceId`, reconnects `/ws/events`, cancels and removes/resets
 * all workspace-scoped queries, resets `threadStreamStore` and workspace-bound UI
 * state, and clears `shellSessionCache` (TON-292).
 */
export function resetClientStateForWorkspaceSwitch(
  options: WorkspaceSwitchResetOptions,
): void {
  const nextWorkspaceId = options.nextWorkspaceId.trim();
  if (!nextWorkspaceId) return;

  useWorkspaceStore.getState().setActiveWorkspaceId(nextWorkspaceId);

  const wsStatus = options.workspaceWs?.getStatus();
  if (
    wsStatus &&
    wsStatus !== "idle" &&
    wsStatus !== "closed" &&
    options.workspaceWs?.getConnectedWorkspaceId?.() !== nextWorkspaceId
  ) {
    options.workspaceWs!.reconnect();
  }

  void options.queryClient.cancelQueries({ predicate: isWorkspaceScopedQuery });
  options.queryClient.removeQueries({
    predicate: isWorkspaceScopedQuery,
    type: "inactive",
  });
  void options.queryClient.resetQueries({
    predicate: isWorkspaceScopedQuery,
    type: "active",
  });

  useThreadStreamStore.getState().reset();
  useShellStore.getState().closeRightPanel();
  useShellStore.getState().setDiffDrawerOpen(false);
  const composer = useComposerStore.getState();
  composer.setSelectedProjectId(null);
  composer.setSelectedTargetId(null);
  composer.setSelectedBranch(null);
  resetCloudManualSleepState();
  notifyResetListeners("workspace");

  if (!options.skipAuthMeInvalidate) {
    options.queryClient.setQueryData<AuthMe | undefined>(
      queryKeys.auth.me(),
      (prev) => (prev ? { ...prev, activeWorkspaceId: nextWorkspaceId } : prev),
    );
    void options.queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
  }
  void options.queryClient.invalidateQueries({
    queryKey: ["workspaces"],
    exact: true,
  });
  void options.queryClient.invalidateQueries({
    queryKey: ["invitations", "pending"],
  });
}

function isPreservedOnIdentitySwap(query: Pick<Query, "queryKey">): boolean {
  const [root, second] = query.queryKey;
  if (root === "health" || root === "desktop" || root === "devAuth") return true;
  if (root === "auth" && (second === "me" || second === "providers")) return true;
  return false;
}

/**
 * Sync `/api/auth/me` into client state, wiping stale persisted/cached state if
 * the authenticated user changed (e.g. OAuth redirect or another tab signed in
 * as a different user) or if the user's previous active workspace is no longer valid.
 */
export function syncAuthIdentityToClientState(
  me: AuthMe,
  queryClient: QueryClient,
  workspaceWs?: Pick<WorkspaceWSClient, "close" | "reconnect" | "getStatus">,
): void {
  const store = useWorkspaceStore.getState();
  const prevUserId = store.lastUserId;
  const nextUserId = me.userId?.trim() || null;

  if (prevUserId && nextUserId && prevUserId !== nextUserId) {
    const nextWorkspaceId =
      me.activeWorkspaceId || me.workspaceId || me.workspaces?.[0]?.id || null;
    resetPersistedAuthStores(false);
    const freshStore = useWorkspaceStore.getState();
    freshStore.setLastUserId(nextUserId);
    if (me.csrfToken) freshStore.setCsrfToken(me.csrfToken);
    if (nextWorkspaceId) freshStore.setActiveWorkspaceId(nextWorkspaceId);

    const predicate = (q: Query) => !isPreservedOnIdentitySwap(q);
    void queryClient.cancelQueries({ predicate });
    queryClient.removeQueries({ predicate, type: "inactive" });
    void queryClient.resetQueries({ predicate, type: "active" });

    const wsStatus = workspaceWs?.getStatus();
    if (wsStatus && wsStatus !== "idle" && wsStatus !== "closed") {
      workspaceWs!.reconnect();
    }
    return;
  }

  if (nextUserId && store.lastUserId !== nextUserId) {
    store.setLastUserId(nextUserId);
  }
  if (me.csrfToken && store.csrfToken !== me.csrfToken) {
    store.setCsrfToken(me.csrfToken);
  }
  const hasValidActive =
    Boolean(store.activeWorkspaceId) &&
    (!me.workspaces?.length ||
      me.workspaces.some((w) => w.id === store.activeWorkspaceId));
  if (!hasValidActive) {
    const nextWorkspaceId =
      me.activeWorkspaceId || me.workspaceId || me.workspaces?.[0]?.id || null;
    if (nextWorkspaceId) {
      if (store.activeWorkspaceId && store.activeWorkspaceId !== nextWorkspaceId) {
        resetClientStateForWorkspaceSwitch({
          queryClient,
          workspaceWs,
          nextWorkspaceId,
          skipAuthMeInvalidate: true,
        });
      } else {
        store.setActiveWorkspaceId(nextWorkspaceId);
      }
    }
  }
}
