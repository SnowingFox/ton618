import type { Query, QueryClient } from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import type { AuthMe, WhoAmI } from "../protocol/auth";
import { useWorkspaceStore } from "../stores/workspace-store";
import { queryKeys } from "./query-key-factory";

export function isAdminRole(role: WhoAmI["role"] | undefined): boolean {
  return role === "owner" || role === "admin";
}

/** True for the local owner (loopback) and for owner/admin roles. */
export function isAdminPrincipal(who: WhoAmI | undefined | null): boolean {
  if (!who) return false;
  if (who.kind === "local_owner") return true;
  return isAdminRole(who.role);
}

/** True for the server operator (or local owner in local mode). */
export function isOperatorPrincipal(who: WhoAmI | undefined | null): boolean {
  if (!who) return false;
  if (typeof who.operator === "boolean") return who.operator;
  return who.kind === "local_owner";
}

/**
 * True when the caller may open the /admin area:
 * - server operators (including local owner in local mode)
 * - workspace owners/admins of a team workspace or any multi-member workspace
 * False for ordinary members and for non-operator users in a 1-person personal workspace.
 */
export function canOpenAdmin(who: WhoAmI | undefined | null): boolean {
  if (!who) return false;
  if (isOperatorPrincipal(who)) return true;
  if (!isAdminRole(who.role)) return false;
  return who.workspaceKind === "team" || (who.workspaceMemberCount ?? 0) > 1;
}

const OPERATOR_CLOUD_QUERY_KEYS: ReadonlySet<unknown> = new Set([
  "admin",
  "kept",
  "admin-sandboxes",
  "admin-sandbox",
]);

function isOperatorCloudQuery(query: Pick<Query, "queryKey">): boolean {
  const [root, second] = query.queryKey;
  return root === "cloud" && OPERATOR_CLOUD_QUERY_KEYS.has(second);
}

function isAdminReportQuery(query: Pick<Query, "queryKey">): boolean {
  return query.queryKey[0] === "admin" || isOperatorCloudQuery(query);
}

function isOperatorReportQuery(query: Pick<Query, "queryKey">): boolean {
  const [root, second, , fourth] = query.queryKey;
  if (root === "admin" && second === "usage-overview" && fourth === "all") return true;
  if (root === "admin" && (second === "machines" || second === "turn-hold")) return true;
  return isOperatorCloudQuery(query);
}

type AdminCacheQuery = Pick<Query<unknown, unknown>, "queryKey" | "reset"> & {
  setState: (state: { data: undefined; dataUpdatedAt: number }) => void;
};

/**
 * Cancel in-flight reads, reset observed entries (so no stale rows survive on screen),
 * and remove cached admin reports across every range and scope.
 * When `refusedQuery` is passed from QueryCache.onError, its cached data is cleared without
 * resetting its error state so the failed query never retriggers a duplicate read.
 */
export function clearAdminQueries(
  queryClient: QueryClient,
  scope: "all" | "operator" = "all",
  refusedQuery?: AdminCacheQuery,
): void {
  const predicate = scope === "operator" ? isOperatorReportQuery : isAdminReportQuery;
  void queryClient.cancelQueries({ predicate });
  for (const query of queryClient.getQueryCache().getAll()) {
    if (!predicate(query)) continue;
    if (refusedQuery && query === refusedQuery) {
      query.setState({ data: undefined, dataUpdatedAt: 0 });
    } else {
      query.reset();
    }
  }
  queryClient.removeQueries({
    predicate: (query) => predicate(query) && (!refusedQuery || query !== refusedQuery),
  });
}

/**
 * Reconcile a fresh `/api/auth/me` role for the active workspace against cached
 * `/api/auth/whoami` and `/api/admin/*` reports so a same-account role demotion
 * closes the Admin gate and wipes cached/in-flight reports immediately.
 * Note: `/api/auth/me` does not authoritatively populate `operator` (its embedded
 * WhoAmI serializes the zero value `false`), so operator status is owned by
 * `/api/auth/whoami` and `403 operator_only` refusals rather than `me.operator`.
 */
export function syncActiveWorkspaceRoleToAdminState(
  me: AuthMe,
  queryClient: QueryClient,
): void {
  if (me.kind === "local_owner") return;

  const store = useWorkspaceStore.getState();
  const activeWsId = store.activeWorkspaceId || me.activeWorkspaceId || me.workspaceId || null;
  const activeWs = activeWsId ? me.workspaces?.find((w) => w.id === activeWsId) : undefined;
  const confirmedRole = activeWs?.role ?? me.role;
  const confirmedKind = activeWs?.kind ?? me.workspaceKind;
  const prevWho = queryClient.getQueryData<WhoAmI>(queryKeys.auth.whoami());
  const hasCachedAdmin = queryClient
    .getQueryCache()
    .getAll()
    .some((q) => isAdminReportQuery(q) && (q.state.data !== undefined || q.state.fetchStatus === "fetching"));

  const lostAdminRole = confirmedRole !== undefined && !isAdminRole(confirmedRole);
  if (lostAdminRole) {
    const prevHadAccess = prevWho ? canOpenAdmin(prevWho) || prevWho.role !== confirmedRole : false;
    if (prevWho && (prevHadAccess || prevWho.operator)) {
      queryClient.setQueryData<WhoAmI>(queryKeys.auth.whoami(), {
        ...prevWho,
        role: confirmedRole,
        workspaceKind: confirmedKind ?? prevWho.workspaceKind,
        operator: false,
      });
    }
    if (prevHadAccess || hasCachedAdmin) {
      clearAdminQueries(queryClient, "all");
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.whoami() });
    }
    return;
  }

  const roleChanged = Boolean(prevWho && confirmedRole && prevWho.role !== confirmedRole);
  const kindChanged = Boolean(
    prevWho && confirmedKind && prevWho.workspaceKind && prevWho.workspaceKind !== confirmedKind,
  );
  if ((roleChanged || kindChanged) && prevWho) {
    const nextWho: WhoAmI = {
      ...prevWho,
      role: confirmedRole ?? prevWho.role,
      workspaceKind: confirmedKind ?? prevWho.workspaceKind,
    };
    queryClient.setQueryData<WhoAmI>(queryKeys.auth.whoami(), nextWho);
    if (!canOpenAdmin(nextWho)) {
      clearAdminQueries(queryClient, "all");
    }
    void queryClient.invalidateQueries({ queryKey: queryKeys.auth.whoami() });
  }
}

export type AdminRefusalEffect = "none" | "operator_revoked" | "admin_revoked";

/**
 * React to an authorization refusal (401/403) from an admin endpoint without
 * treating transient 5xx/network errors as permission loss.
 * - 403 `operator_only`: drop operator-only reports and revalidate `whoami`, keeping workspace admin access.
 * - Any other 401/403: close the Admin gate immediately, cancel & wipe every admin report across ranges/scopes, and revalidate `whoami`.
 */
export function handleAdminAccessRefusal(
  queryClient: QueryClient,
  error: unknown,
  refusedQuery?: AdminCacheQuery,
): AdminRefusalEffect {
  if (!(error instanceof Ton618ApiError) || (error.status !== 401 && error.status !== 403)) {
    return "none";
  }

  if (error.status === 403 && error.code === "operator_only") {
    queryClient.setQueryData<WhoAmI | undefined>(queryKeys.auth.whoami(), (prev) =>
      prev ? { ...prev, operator: false } : prev,
    );
    clearAdminQueries(queryClient, "operator", refusedQuery);
    void queryClient.invalidateQueries({ queryKey: queryKeys.auth.whoami() });
    return "operator_revoked";
  }

  queryClient.setQueryData<WhoAmI | undefined>(queryKeys.auth.whoami(), (prev) =>
    prev ? { ...prev, role: "member", operator: false } : prev,
  );
  clearAdminQueries(queryClient, "all", refusedQuery);
  void queryClient.invalidateQueries({ queryKey: queryKeys.auth.whoami() });
  return "admin_revoked";
}

/**
 * QueryCache.onError hook: any admin or operator-only read refused with 401/403
 * immediately retires the corresponding cached reports across all Admin pages
 * (Overview, Executions, Stability, Updates, Cloud providers, etc.).
 * Unrelated resource refusals (threads, user sandboxes, projects) are ignored.
 */
export function dropRefusedAdmin(
  queryClient: QueryClient,
  error: unknown,
  query: AdminCacheQuery,
): AdminRefusalEffect {
  if (!isAdminReportQuery(query)) return "none";
  return handleAdminAccessRefusal(queryClient, error, query);
}
