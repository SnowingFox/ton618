/**
 * Billing, connectors/grants and /admin observability queries (machines round, W8).
 * Cursor lists page with `before` = the cursor of the last row already loaded; see
 * `ledgerCursor` / `timeCursor` and `nextPageCursor` for the exact rule.
 */
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import type {
  AdminEventsQuery,
  AdminRange,
  AdminRunsQuery,
  AdminStorageStatus,
  AdminUsageOverviewQuery,
  AuditLogQuery,
  BillingUsageQuery,
  CheckGrantInput,
  CheckGrantResult,
  CheckoutCreditsInput,
  CheckoutPlanInput,
  GatewayRequestsQuery,
  MachineMetricsRange,
  UsageSummaryQuery,
} from "../api/client";
import { useApi } from "../platform/context";
import { useWorkspaceMutation } from "./workspace-mutation";
import type {
  AdminOverview,
  AdminRun,
  AdminStability,
  AdminTrace,
  AdminUsageOverview,
  AuditLogEntry,
  GatewayRequestLog,
  MachineMetricsSeries,
  TelemetryEvent,
} from "../protocol/admin";
import type {
  ConnectorAccount,
  ConnectorInfo,
  CreateGrantInput,
  PermissionGrant,
  WhoAmI,
} from "../protocol/auth";
import type {
  BillingAccount,
  BillingCheckoutResult,
  BillingPlan,
  BillingPolicyInput,
  BillingUsageReport,
  UsageSummary,
  ChangePlanInput,
  LedgerEntry,
  TopUpInput,
} from "../protocol/billing";
import type { MachineDetail } from "../protocol/machines";
import { queryKeys } from "./keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

/** Rows per cursor page for every admin list. */
export const ADMIN_PAGE_SIZE = 50;

/** Overview tiles refresh while the page is open. */
export const ADMIN_OVERVIEW_POLL_MS = 15_000;
/** Machine list and machine detail refresh faster: state changes in seconds. */
export const ADMIN_MACHINES_POLL_MS = 10_000;

// ==================== Cursor helpers ====================

/** Ledger and audit rows page by their numeric id. */
export function ledgerCursor(row: { id: number }): string {
  return String(row.id);
}

/** Telemetry rows (events, gateway requests) page by their RFC3339 time. */
export function timeCursor(row: { time: string }): string {
  return row.time;
}

/** Runs page by their start time. */
export function runCursor(row: { startedAt: string }): string {
  return row.startedAt;
}

/**
 * The `before` cursor for the next page, or undefined when the last page came back short
 * (the server had nothing older).
 */
export function nextPageCursor<T>(
  lastPage: readonly T[],
  pageSize: number,
  cursorOf: (row: T) => string,
): string | undefined {
  if (lastPage.length < pageSize) return undefined;
  const last = lastPage[lastPage.length - 1];
  return last === undefined ? undefined : cursorOf(last);
}

function useCursorList<T>(
  key: QueryKey,
  fetchPage: (before: string | undefined, signal: AbortSignal) => Promise<T[]>,
  cursorOf: (row: T) => string,
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  return useInfiniteQuery<T[], Error, InfiniteData<T[], string | undefined>, QueryKey, string | undefined>({
    queryKey: key,
    initialPageParam: undefined,
    queryFn: ({ pageParam, signal }) => fetchPage(pageParam, signal),
    getNextPageParam: (lastPage) => nextPageCursor(lastPage, ADMIN_PAGE_SIZE, cursorOf),
    enabled: options?.enabled,
    refetchInterval: options?.refetchInterval,
  });
}

// ==================== Auth ====================

/** True for the local owner (loopback) and for owner/admin roles. */
export function isAdminPrincipal(who: WhoAmI | undefined | null): boolean {
  if (!who) return false;
  if (who.kind === "local_owner") return true;
  return who.role === "owner" || who.role === "admin";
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
  if (who.role !== "owner" && who.role !== "admin") return false;
  return who.workspaceKind === "team" || (who.workspaceMemberCount ?? 0) > 1;
}

// ==================== Billing ====================

export function useBillingPlans(
  options?: QueryOptionOverrides<BillingPlan[], ReturnType<typeof queryKeys.billing.plans>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 5 * 60_000,
    ...options,
    queryKey: queryKeys.billing.plans(),
    queryFn: ({ signal }) => api.listBillingPlans(signal),
  });
}

export function useBillingAccount(
  options?: QueryOptionOverrides<BillingAccount, ReturnType<typeof queryKeys.billing.account>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.billing.account(),
    queryFn: ({ signal }) => api.getBillingAccount(signal),
  });
}

/** Billing activity, newest first; `fetchNextPage` loads older entries. */
export function useLedger(options?: { enabled?: boolean }) {
  const api = useApi();
  return useCursorList<LedgerEntry>(
    queryKeys.billing.ledger(ADMIN_PAGE_SIZE),
    (before, signal) => api.listLedger({ limit: ADMIN_PAGE_SIZE, before }, signal),
    ledgerCursor,
    options,
  );
}

export function useBillingUsage(
  query: BillingUsageQuery,
  options?: QueryOptionOverrides<BillingUsageReport, ReturnType<typeof queryKeys.billing.usage>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.billing.usage(query),
    queryFn: ({ signal }) => api.getBillingUsage(query, signal),
  });
}

/** What's left this period plus spend, est. API value and tokens over a range (GET /api/usage/summary). */
export function useUsageSummary(
  query: UsageSummaryQuery,
  options?: QueryOptionOverrides<UsageSummary, ReturnType<typeof queryKeys.billing.summary>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.billing.summary(query),
    queryFn: ({ signal }) => api.getUsageSummary(query, signal),
  });
}

function useSetAccount() {
  const queryClient = useQueryClient();
  return (account: BillingAccount) => {
    queryClient.setQueryData(queryKeys.billing.account(), account);
    void queryClient.invalidateQueries({ queryKey: queryKeys.billing.all });
    void queryClient.invalidateQueries({ queryKey: queryKeys.admin.all });
  };
}

export function useTopUp() {
  const api = useApi();
  const setAccount = useSetAccount();
  return useWorkspaceMutation<BillingAccount, Error, TopUpInput>({
    mutationFn: (input) => api.topUp(input),
    onSuccess: setAccount,
  });
}

export function useChangePlan() {
  const api = useApi();
  const setAccount = useSetAccount();
  return useWorkspaceMutation<BillingAccount, Error, ChangePlanInput>({
    mutationFn: (input) => api.changePlan(input),
    onSuccess: setAccount,
  });
}

export function useUpdateBillingPolicy() {
  const api = useApi();
  const queryClient = useQueryClient();
  const setAccount = useSetAccount();
  return useWorkspaceMutation<BillingAccount, Error, BillingPolicyInput>({
    mutationFn: (input) => api.updateBillingPolicy(input),
    onSuccess: (account) => {
      setAccount(account);
      void queryClient.invalidateQueries({ queryKey: ["workspaces"] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useCheckoutCredits() {
  const api = useApi();
  const setAccount = useSetAccount();
  return useWorkspaceMutation<BillingCheckoutResult, Error, CheckoutCreditsInput>({
    mutationFn: (input) => api.checkoutCredits(input),
    onSuccess: (result) => {
      if (result.account) {
        setAccount(result.account);
      }
    },
  });
}

export function useCheckoutPlan() {
  const api = useApi();
  const setAccount = useSetAccount();
  return useWorkspaceMutation<BillingCheckoutResult, Error, CheckoutPlanInput>({
    mutationFn: (input) => api.checkoutPlan(input),
    onSuccess: (result) => {
      if (result.account) {
        setAccount(result.account);
      }
    },
  });
}

export function useCreateBillingPortal() {
  const api = useApi();
  return useWorkspaceMutation<{ portalUrl: string }, Error, string | void>({
    mutationFn: (returnUrl) =>
      api.createBillingPortal(typeof returnUrl === "string" ? returnUrl : undefined),
  });
}

// ==================== Permission connectors & grants ====================

/** Connector accounts for permissions (GitHub, Lark); not the bot connectors. */
export function usePermissionConnectors(
  options?: QueryOptionOverrides<ConnectorInfo[], typeof queryKeys.permissionConnectors.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.permissionConnectors.all,
    queryFn: ({ signal }) => api.listPermissionConnectors(signal),
  });
}

export function useDiscoverPermissionConnector() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ConnectorAccount[], Error, string>({
    mutationFn: (id) => api.discoverPermissionConnector(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.permissionConnectors.all });
    },
  });
}

export function useGrants(
  options?: QueryOptionOverrides<PermissionGrant[], typeof queryKeys.grants.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.grants.all,
    queryFn: ({ signal }) => api.listGrants(signal),
  });
}

function useInvalidateGrants() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.grants.all });
    // Grant changes are audited.
    void queryClient.invalidateQueries({ queryKey: ["admin", "audit"] });
  };
}

export function useCreateGrant() {
  const api = useApi();
  const invalidate = useInvalidateGrants();
  return useMutation<PermissionGrant, Error, CreateGrantInput>({
    mutationFn: (input) => api.createGrant(input),
    onSuccess: invalidate,
  });
}

export function useDeleteGrant() {
  const api = useApi();
  const queryClient = useQueryClient();
  const invalidate = useInvalidateGrants();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteGrant(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<PermissionGrant[]>(queryKeys.grants.all, (prev) =>
        Array.isArray(prev) ? prev.filter((g) => g.id !== id) : prev,
      );
      invalidate();
    },
  });
}

export function useCheckGrant() {
  const api = useApi();
  return useMutation<CheckGrantResult, Error, CheckGrantInput>({
    mutationFn: (input) => api.checkGrant(input),
  });
}

// ==================== Admin observability ====================

export function useAdminOverview(
  range: AdminRange,
  options?: QueryOptionOverrides<AdminOverview, ReturnType<typeof queryKeys.admin.overview>>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: ADMIN_OVERVIEW_POLL_MS,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.admin.overview(range),
    queryFn: ({ signal }) => api.getAdminOverview(range, signal),
  });
}

export function useAdminUsageOverview(
  query: AdminUsageOverviewQuery,
  options?: QueryOptionOverrides<
    AdminUsageOverview,
    ReturnType<typeof queryKeys.admin.usageOverview>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.admin.usageOverview(query),
    queryFn: ({ signal }) => api.getAdminUsageOverview(query, signal),
  });
}

export function useAdminStorage(
  options?: QueryOptionOverrides<
    AdminStorageStatus,
    ReturnType<typeof queryKeys.admin.storage>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.admin.storage(),
    queryFn: ({ signal }) => api.getAdminStorage(signal),
  });
}

export function useAdminMachines(
  options?: QueryOptionOverrides<MachineDetail[], ReturnType<typeof queryKeys.admin.machines>>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: ADMIN_MACHINES_POLL_MS,
    ...options,
    queryKey: queryKeys.admin.machines(),
    queryFn: ({ signal }) => api.listAdminMachines(signal),
  });
}

/** Full machine detail (instances, checkpoints, leases) for /admin/machines/:id. */
export function useAdminMachine(
  id: string | null | undefined,
  options?: QueryOptionOverrides<MachineDetail, ReturnType<typeof queryKeys.admin.machine>>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: ADMIN_MACHINES_POLL_MS,
    ...options,
    queryKey: queryKeys.admin.machine(id ?? ""),
    queryFn: ({ signal }) => api.getMachine(id ?? "", signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useAdminMachineMetrics(
  id: string | null | undefined,
  range: MachineMetricsRange,
  options?: QueryOptionOverrides<
    MachineMetricsSeries,
    ReturnType<typeof queryKeys.admin.machineMetrics>
  >,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: ADMIN_MACHINES_POLL_MS,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.admin.machineMetrics(id ?? "", range),
    queryFn: ({ signal }) => api.getAdminMachineMetrics(id ?? "", range, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

/** Platform events, newest first. Filters are part of the key; paging adds `before`. */
export function useAdminEvents(
  filters: Omit<AdminEventsQuery, "limit" | "before"> = {},
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  const api = useApi();
  return useCursorList<TelemetryEvent>(
    queryKeys.admin.events({ ...filters, limit: ADMIN_PAGE_SIZE }),
    (before, signal) =>
      api.listAdminEvents({ ...filters, limit: ADMIN_PAGE_SIZE, before }, signal),
    timeCursor,
    options,
  );
}

export function useAdminRuns(
  filters: Omit<AdminRunsQuery, "limit" | "before"> = {},
  options?: { enabled?: boolean },
) {
  const api = useApi();
  return useCursorList<AdminRun>(
    queryKeys.admin.runs({ ...filters, limit: ADMIN_PAGE_SIZE }),
    (before, signal) =>
      api.listAdminRuns({ ...filters, limit: ADMIN_PAGE_SIZE, before }, signal),
    runCursor,
    options,
  );
}

export function useAdminTrace(
  turnId: string | null | undefined,
  options?: QueryOptionOverrides<AdminTrace, ReturnType<typeof queryKeys.admin.trace>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.admin.trace(turnId ?? ""),
    queryFn: ({ signal }) => api.getAdminTrace(turnId ?? "", signal),
    enabled: Boolean(turnId) && (options?.enabled ?? true),
  });
}

export function useAdminStability(
  range: AdminRange,
  options?: QueryOptionOverrides<AdminStability, ReturnType<typeof queryKeys.admin.stability>>,
) {
  const api = useApi();
  return useQuery({
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.admin.stability(range),
    queryFn: ({ signal }) => api.getAdminStability(range, signal),
  });
}

export function useGatewayRequests(
  filters: Omit<GatewayRequestsQuery, "limit" | "before"> = {},
  options?: { enabled?: boolean },
) {
  const api = useApi();
  return useCursorList<GatewayRequestLog>(
    queryKeys.admin.gateway({ ...filters, limit: ADMIN_PAGE_SIZE }),
    (before, signal) =>
      api.listGatewayRequests({ ...filters, limit: ADMIN_PAGE_SIZE, before }, signal),
    timeCursor,
    options,
  );
}

export function useAuditLog(
  filters: Omit<AuditLogQuery, "limit" | "before"> = {},
  options?: { enabled?: boolean },
) {
  const api = useApi();
  return useCursorList<AuditLogEntry>(
    queryKeys.admin.audit({ ...filters, limit: ADMIN_PAGE_SIZE }),
    (before, signal) => api.listAuditLog({ ...filters, limit: ADMIN_PAGE_SIZE, before }, signal),
    ledgerCursor,
    options,
  );
}
