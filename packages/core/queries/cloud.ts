import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  CloudAdminOverview,
  CloudApplyResult,
  CloudConfig,
  CloudDesktopSession,
  CloudDiskUse,
  CloudEndSeen,
  CloudKept,
  CloudMemory,
  CloudSandboxUsage,
  CloudSandboxUsageQuery,
  CloudMetricsRange,
  CloudProjectSnapshots,
  CloudSnapshot,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxLogPage,
  CloudSandboxMetric,
  CloudSandboxPage,
  CloudService,
  CloudThreadUsage,
  CloudServiceInput,
  CloudServiceTestResult,
  ListAdminCloudSandboxesParams,
  ListCloudSandboxesParams,
  ThreadCloudChanges,
} from "../protocol/cloud";
import {
  clearCloudThreadManuallySlept,
  findCachedSandboxThreadId,
  isCloudThreadManuallySlept,
  markCloudThreadManuallySlept,
} from "./cloud-manual-sleep";
import { nextThreadSandbox, queryKeys } from "./keys";
import { sameThreads } from "./reader-scope";
import { useWorkspaceMutation } from "./workspace-mutation";

export {
  CLOUD_MANUAL_SLEEP_TTL_MS,
  clearCloudThreadManuallySlept,
  isCloudThreadManuallySlept,
  markCloudThreadManuallySlept,
  resetCloudManualSleepState,
} from "./cloud-manual-sleep";

// ==================== Cloud sandboxes (TON-203) ====================
// Contract: docs/cloud/CONTRACT.md. Live updates arrive as `cloud_sandbox.updated`,
// `cloud_snapshot.updated` and `cloud_service.updated` workspace events (keys.ts patches the
// caches below), so most queries need no polling.

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

/** GET /api/cloud: is Cloud on, provider + services (names only), sizes, limits, running count. */
export function useCloudConfig(options?: QueryOptionOverrides<CloudConfig, ReturnType<typeof queryKeys.cloud.config>>) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.cloud.config(),
    queryFn: ({ signal }) => api.getCloudConfig(signal),
  });
}

/** What holds the caller's Cloud memory. Refetched on cloud_sandbox.updated. */
export function useCloudMemory(options?: QueryOptionOverrides<CloudMemory, ReturnType<typeof queryKeys.cloud.memory>>) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.memory(),
    queryFn: ({ signal }) => api.getCloudMemory(signal),
  });
}

/** What the person's own sandboxes used in this workspace in a range. The last range stays while the next one loads. */
export function useSandboxUsage(query: CloudSandboxUsageQuery) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.cloud.sandboxUsage(query),
    queryFn: ({ signal }) => api.getSandboxUsage(query, signal),
    placeholderData: (prev) => prev,
    staleTime: 30_000,
  });
}

/** One page of the caller's sandbox history (members: their own; admins: the workspace). */
export function useCloudSandboxes(
  params?: ListCloudSandboxesParams,
  options?: QueryOptionOverrides<CloudSandboxPage, ReturnType<typeof queryKeys.cloud.list>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.list(params),
    queryFn: ({ signal }) => api.listCloudSandboxes(params, signal),
  });
}

/** Infinite scroll over the history list (cursor pages, newest first). */
export function useInfiniteCloudSandboxes(params?: Omit<ListCloudSandboxesParams, "cursor">, options?: { enabled?: boolean }) {
  const api = useApi();
  return useInfiniteQuery<CloudSandboxPage, Error, InfiniteData<CloudSandboxPage, string | undefined>, QueryKey, string | undefined>({
    ...options,
    queryKey: [...queryKeys.cloud.list(params), "infinite"],
    initialPageParam: undefined,
    queryFn: ({ pageParam, signal }) => api.listCloudSandboxes({ ...params, cursor: pageParam }, signal),
    getNextPageParam: (last) => last.next || undefined,
  });
}

/** One sandbox with its lifecycle timeline. */
export function useCloudSandbox(
  id: string | null | undefined,
  options?: QueryOptionOverrides<CloudSandboxDetail, ReturnType<typeof queryKeys.cloud.detail>>,
) {
  const api = useApi();
  const key = id?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.detail(key),
    queryFn: ({ signal }) => api.getCloudSandbox(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** The thread's live sandbox, or null when it has none (204). Patched by cloud_sandbox.updated. */
export function useThreadSandbox(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<CloudSandbox | null, ReturnType<typeof queryKeys.cloud.thread>>,
) {
  const api = useApi();
  const key = threadId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.thread(key),
    queryFn: ({ signal }) => api.getThreadSandbox(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

export function useCloudSandboxMetrics(
  id: string | null | undefined,
  range: CloudMetricsRange = "1h",
  options?: QueryOptionOverrides<CloudSandboxMetric[], ReturnType<typeof queryKeys.cloud.metrics>>,
) {
  const api = useApi();
  const key = id?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.metrics(key, range),
    queryFn: ({ signal }) => api.getCloudSandboxMetrics(key, range, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

export function useCloudSandboxLogs(
  id: string | null | undefined,
  level?: string,
  options?: QueryOptionOverrides<CloudSandboxLogPage, ReturnType<typeof queryKeys.cloud.logs>>,
) {
  const api = useApi();
  const key = id?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.logs(key, level ?? ""),
    queryFn: ({ signal }) => api.getCloudSandboxLogs(key, { level }, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/**
 * Every sandbox the thread used ("This thread · 3 sandboxes · $0.09") and its newest one, live or
 * ended (TON-209). Patched and refetched on cloud_sandbox.updated.
 */
export function useThreadCloudUsage(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<CloudThreadUsage, ReturnType<typeof queryKeys.cloud.threadUsage>>,
) {
  const api = useApi();
  const key = threadId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.threadUsage(key),
    queryFn: ({ signal }) => api.getThreadCloudUsage(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** GET /api/threads/{id}/cloud-changes (TON-213): downloadable change set state, works offline. */
export function useThreadCloudChanges(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<ThreadCloudChanges, ReturnType<typeof queryKeys.cloud.threadChanges>>,
) {
  const api = useApi();
  const key = threadId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.threadChanges(key),
    queryFn: ({ signal }) => api.getThreadCloudChanges(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** POST /api/threads/{id}/cloud-changes/apply (TON-213). */
export function useApplyThreadCloudChanges() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ applied: boolean; result?: CloudApplyResult }, Error, { threadId: string }>({
    mutationFn: ({ threadId }) => api.applyThreadCloudChanges(threadId),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadChanges(threadId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId) });
    },
  });
}

/**
 * Saves one Cloud setting of the workspace. An answer has the other settings as they were when the server made it, and a read
 * that began before the save has the old one. So only the changed fields count, reads under way are dropped, and the settings
 * are read again. The answer of another workspace, or of the person before, changes nothing.
 */
function useCloudSetting<TVars>(save: (api: ReturnType<typeof useApi>, vars: TVars) => Promise<CloudConfig>, changed: (now: CloudConfig) => Partial<CloudConfig>) {
  const api = useApi();
  const queryClient = useQueryClient();
  const queryKey = queryKeys.cloud.config();
  return useWorkspaceMutation<CloudConfig, Error, TVars>({
    mutationFn: async (vars, assertCurrent) => {
      const now = await save(api, vars);
      assertCurrent();
      await queryClient.cancelQueries({ queryKey, exact: true });
      return now;
    },
    onSuccess: (now) => {
      queryClient.setQueryData<CloudConfig>(queryKey, (prev) => (prev ? { ...prev, ...changed(now) } : now));
      void queryClient.invalidateQueries({ queryKey, exact: true });
    },
    onError: () => void queryClient.invalidateQueries({ queryKey, exact: true }),
  });
}

/** Set the workspace's default sandbox size (owners/admins; "" = the deployment default). */
export function useSetCloudDefaultSize() {
  return useCloudSetting<{ size: string }>(
    (api, { size }) => api.setCloudDefaultSize(size),
    ({ defaultSize, workspaceDefaultSize, ratePerHourMicros }) => ({ defaultSize, workspaceDefaultSize, ratePerHourMicros }),
  );
}

/** Set how many crew may work in one sandbox of the workspace (owners/admins; 0 = unset, TON-430). */
export function useSetCrewPerSandbox() {
  return useCloudSetting<{ crew: number }>(
    (api, { crew }) => api.setCrewPerSandbox(crew),
    ({ crewPerSandbox, crewPerSandboxSet }) => ({ crewPerSandbox, crewPerSandboxSet }),
  );
}

/** Write a sandbox into every cached place it appears. */
export function writeCloudSandbox(queryClient: QueryClient, sb: CloudSandbox) {
  queryClient.setQueriesData<CloudSandboxPage>({ queryKey: ["cloud", "sandboxes"] }, (prev) =>
    prev && Array.isArray(prev.sandboxes)
      ? { ...prev, sandboxes: prev.sandboxes.map((item) => (item.id === sb.id ? sb : item)) }
      : prev,
  );
  queryClient.setQueryData<CloudSandboxDetail>(queryKeys.cloud.detail(sb.id), (prev) =>
    prev ? { ...prev, sandbox: sb } : prev,
  );
  if (sb.threadId) {
    queryClient.setQueryData<CloudSandbox | null>(queryKeys.cloud.thread(sb.threadId), (prev) =>
      nextThreadSandbox(prev, sb),
    );
    void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadUsage(sb.threadId) });
  }
  // The other threads of a shared sandbox show the same one (TON-430), until no thread uses it any more.
  queryClient.setQueriesData<CloudSandbox | null>({ queryKey: ["cloud", "thread"] }, (prev) =>
    prev?.id === sb.id ? (sb.noThread ? null : nextThreadSandbox(prev, sb)) : prev,
  );
  queryClient.setQueriesData<CloudThreadUsage>({ queryKey: ["cloud", "thread-usage"] }, (prev) => (prev?.latest?.id === sb.id ? { ...prev, latest: sb } : prev));
  // The operator reads another view of it.
  void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.adminSandbox(sb.id) });
}

/** The server refused an action: the sandbox is not what the page shows, so every place that shows it reads it again, once. */
function rereadSandbox(queryClient: QueryClient, id: string, threadId?: string) {
  void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(id) });
  void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.adminSandbox(id) });
  void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.memory() });
  void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.lists() });
  void queryClient.invalidateQueries({ queryKey: ["cloud", "admin-sandboxes"] });
  void queryClient.invalidateQueries({
    queryKey: ["cloud", "thread"],
    predicate: ({ queryKey: [, , thread], state }) => thread === threadId || (state.data as CloudSandbox | null | undefined)?.id === id,
  });
}

interface SandboxActionVars {
  id: string;
  threadId?: string;
  /** End: what the person saw when they chose it. */
  seen?: CloudEndSeen;
}

interface SandboxActionContext {
  threadId?: string;
  wasManuallySlept: boolean;
  threadsAreKnown: () => boolean;
}

/** Shows the answer of an action. When the person lost a thread meanwhile, it can name that one, so it is read again instead. */
function showSandboxAnswer(queryClient: QueryClient, sb: CloudSandbox, threadsAreKnown: (() => boolean) | undefined) {
  if (threadsAreKnown?.()) writeCloudSandbox(queryClient, sb);
  else rereadSandbox(queryClient, sb.id);
}

function useSandboxAction(
  run: (api: ReturnType<typeof useApi>, id: string, seen?: CloudEndSeen) => Promise<CloudSandbox>,
  sleepEffect?: "mark" | "clear",
) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<CloudSandbox, Error, SandboxActionVars, SandboxActionContext>({
    mutationFn: ({ id, seen }) => run(api, id, seen),
    onMutate: (vars) => {
      const threadId = vars.threadId ?? findCachedSandboxThreadId(queryClient, vars.id);
      const wasManuallySlept = Boolean(threadId && isCloudThreadManuallySlept(threadId));
      if (threadId && sleepEffect === "mark") {
        markCloudThreadManuallySlept(threadId);
      } else if (threadId && sleepEffect === "clear") {
        clearCloudThreadManuallySlept(threadId);
      }
      return { threadId, wasManuallySlept, threadsAreKnown: sameThreads() };
    },
    onError: (_err, { id }, ctx) => {
      if (ctx?.threadId && sleepEffect === "mark" && !ctx.wasManuallySlept) {
        clearCloudThreadManuallySlept(ctx.threadId);
      }
      rereadSandbox(queryClient, id, ctx?.threadId);
    },
    onSuccess: (sb, _vars, ctx) => {
      if (sb.threadId && sleepEffect === "mark") {
        markCloudThreadManuallySlept(sb.threadId);
      } else if (sb.threadId && sleepEffect === "clear") {
        clearCloudThreadManuallySlept(sb.threadId);
      }
      showSandboxAnswer(queryClient, sb, ctx?.threadsAreKnown);
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.memory() }); // its event says so too, when one comes
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(sb.id) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.lists() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
    },
  });
}

/** Owner / admin actions (never from turn tokens). */
export const usePauseCloudSandbox = () => useSandboxAction((api, id) => api.pauseCloudSandbox(id), "mark");
export const useResumeCloudSandbox = () => useSandboxAction((api, id) => api.resumeCloudSandbox(id), "clear");
export const useSaveCloudSandbox = () => useSandboxAction((api, id) => api.saveCloudSandbox(id), "mark");
export const useKillCloudSandbox = () => useSandboxAction((api, id, seen) => api.killCloudSandbox(id, seen), "mark");

/** Wake a cloud thread's sandbox (or start a fresh one) for interactive Shell / Desktop or auto-wake. */
export function useWakeThreadSandbox() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<CloudSandbox, Error, { threadId: string; source?: "manual" | "auto" }, Pick<SandboxActionContext, "threadsAreKnown">>({
    mutationFn: ({ threadId, source }) => api.wakeThreadSandbox(threadId, source),
    onMutate: ({ threadId, source }) => {
      if (source !== "auto") {
        clearCloudThreadManuallySlept(threadId);
      }
      return { threadsAreKnown: sameThreads() };
    },
    onSuccess: (sb, { threadId, source }, ctx) => {
      if (source !== "auto") {
        clearCloudThreadManuallySlept(sb.threadId || threadId);
      }
      showSandboxAnswer(queryClient, sb, ctx?.threadsAreKnown);
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(sb.id) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.lists() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
    },
  });
}

export function useExtendCloudSandbox() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<CloudSandbox, Error, { id: string; minutes?: number }, Pick<SandboxActionContext, "threadsAreKnown">>({
    onMutate: () => ({ threadsAreKnown: sameThreads() }),
    mutationFn: ({ id, minutes }) => api.extendCloudSandbox(id, minutes),
    onError: (_err, { id }) => rereadSandbox(queryClient, id),
    onSuccess: (sb, _vars, ctx) => {
      showSandboxAnswer(queryClient, sb, ctx?.threadsAreKnown);
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(sb.id) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.memory() });
    },
  });
}

/** Start (or attach read-only to) the sandbox's on-demand XFCE/VNC desktop stack (TON-225). */
export function useStartCloudDesktop() {
  const api = useApi();
  return useMutation<CloudDesktopSession, Error, { id: string; width?: number; height?: number }>({
    mutationFn: ({ id, width, height }) => api.startCloudSandboxDesktop(id, { width, height }),
  });
}

/** Resize a running cloud machine's remote desktop to match the pane dimensions (TON-225). */
export function useResizeCloudDesktop() {
  const api = useApi();
  return useMutation<CloudDesktopSession, Error, { id: string; width: number; height: number }>({
    mutationFn: ({ id, width, height }) => api.resizeCloudSandboxDesktop(id, width, height),
  });
}

// ==================== Snapshots (git-keyed, shared across projects on a repo) ====================

/** The project's primary-repo snapshots, default branch first. */
export function useProjectCloudSnapshots(
  projectId: string | null | undefined,
  options?: QueryOptionOverrides<CloudProjectSnapshots, ReturnType<typeof queryKeys.cloud.snapshots>>,
) {
  const api = useApi();
  const key = projectId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.snapshots(key),
    queryFn: ({ signal }) => api.getProjectCloudSnapshots(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

export function useCloudSnapshotLog(
  projectId: string | null | undefined,
  snapshotId: string | null | undefined,
  options?: QueryOptionOverrides<string, ReturnType<typeof queryKeys.cloud.snapshotLog>>,
) {
  const api = useApi();
  const p = projectId?.trim() ?? "";
  const sid = snapshotId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.snapshotLog(p, sid),
    queryFn: ({ signal }) => api.getCloudSnapshotLog(p, sid, signal),
    enabled: Boolean(p && sid) && (options?.enabled ?? true),
  });
}

/** Rebuild a branch's snapshot (no branch = default). */
export function useRebuildCloudSnapshot() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CloudSnapshot, Error, { projectId: string; branch?: string }>({
    mutationFn: ({ projectId, branch }) => api.rebuildCloudSnapshot(projectId, branch),
    onSuccess: (_snap, vars) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.snapshots(vars.projectId) });
    },
  });
}

// ==================== Admin: providers and services (operator only) ====================

/** GET /api/admin/cloud: services grouped by provider type, with health. */
export function useCloudServices(
  options?: QueryOptionOverrides<CloudAdminOverview, ReturnType<typeof queryKeys.cloud.admin>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.admin(),
    queryFn: ({ signal }) => api.getAdminCloud(signal),
  });
}

function useServiceMutation<TVars, TData>(run: (api: ReturnType<typeof useApi>, vars: TVars) => Promise<TData>) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TData, Error, TVars>({
    mutationFn: (vars) => run(api, vars),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.admin() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
    },
  });
}

export const useCreateCloudService = () =>
  useServiceMutation<{ input: CloudServiceInput }, CloudService>((api, v) => api.createCloudService(v.input));
export const useUpdateCloudService = () =>
  useServiceMutation<{ id: string; patch: CloudServiceInput }, CloudService>((api, v) => api.updateCloudService(v.id, v.patch));
export const useDeleteCloudService = () =>
  useServiceMutation<{ id: string }, void>((api, v) => api.deleteCloudService(v.id));
export const useReorderCloudServices = () =>
  useServiceMutation<{ ids: string[] }, CloudService[]>((api, v) => api.reorderCloudServices(v.ids));
export const useTestCloudService = () =>
  useServiceMutation<{ id: string }, CloudServiceTestResult>((api, v) => api.testCloudService(v.id));

/** Cross-workspace sandbox search (q = request id, sandbox id, thread or workspace). */
export function useAdminCloudSandboxes(
  params?: ListAdminCloudSandboxesParams,
  options?: QueryOptionOverrides<CloudSandboxPage, ReturnType<typeof queryKeys.cloud.adminSandboxes>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.adminSandboxes(params),
    queryFn: ({ signal }) => api.listAdminCloudSandboxes(params, signal),
  });
}

/** Sandboxes that can't be paused, and those that no live record owns. */
export function useCloudKept() {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.cloud.kept(),
    queryFn: ({ signal }) => api.getCloudKept(signal),
  });
}

/** Operator: ends a disk that no thread uses any more. */
export function useEndCloudLeftover() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CloudSandbox, Error, CloudDiskUse>({
    mutationFn: (seen) => api.endCloudLeftover(seen),
    onSuccess: (_sandbox, { id }) =>
      queryClient.setQueryData<CloudKept>(queryKeys.cloud.kept(), (prev) =>
        prev ? { ...prev, leftovers: prev.leftovers.filter((s) => s.id !== id) } : prev,
      ),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.kept() }),
  });
}

export function useAdminCloudSandbox(
  id: string | null | undefined,
  options?: QueryOptionOverrides<CloudSandboxDetail, ReturnType<typeof queryKeys.cloud.adminSandbox>>,
) {
  const api = useApi();
  const key = id?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.cloud.adminSandbox(key),
    queryFn: ({ signal }) => api.getAdminCloudSandbox(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}
