import {
  useMutation,
  useQuery,
  useQueryClient,
  type MutationOptions,
  type QueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type {
  AnswerQuestionInput,
  CreateBranchInput,
  CreateMcpServerInput,
  CreateProjectInput,
  CreateProviderInput,
  CreateTargetInput,
  CreateSideThreadInput,
  CreateThreadInput,
  CreateWorktreeInput,
  DecidePlanInput,
  EditTurnInput,
  GetThreadOptions,
  HealthResponse,
  ListThreadsParams,
  ProbeProviderInput,
  ProbeProviderResult,
  DeleteBranchInput,
  RemoveWorktreeInput,
  SendTurnInput,
  SetThreadWorktreeInput,
  SendTurnResult,
  UpdateProjectInput,
  AddProjectFoldersInput,
  AddProjectLocationInput,
  UpdateProviderInput,
  UpdateTargetInput,
  UpdateThreadInput,
} from "../api/client";
import {
  ThreadWSClient,
  type WSConnectionStatus,
} from "../api/ws-client";
import { useApi, usePlatform } from "../platform/context";
import type { Ton618ApiClient } from "../api/client";
import { createHoverIntent, type HoverIntent } from "./hover-intent";
import { useAuthMe } from "./github";
import { threadAccess, type ThreadAccess } from "./thread-access";
import type { ApprovalDecision } from "../protocol/blocks";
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
import type { WSClientMessage, WSServerMessage } from "../protocol/events";
import type {
  BrowserCommand,
  BrowserHostStatus,
  BrowserTab,
  OpenBrowserTabInput,
} from "../protocol/browser";
import type {
  BackgroundJob,
  CaptainCard,
  CreateCaptainInput,
  FleetSummary,
  GatewayRelayStatus,
  RewindTurnResult,
  SteerReceipt,
  ThreadContextUsage,
  UpdateCaptainInput,
  UsageAnalyticsResponse,
  UsageQuery,
} from "../protocol/fleet";
import type { BotMemory, BotSoul } from "../protocol/fleet";
import type { HarnessId } from "../protocol/blocks";
import type { ModelCatalogEntry, QuotaStatus } from "../protocol/models";
import type {
  BootstrapResponse,
  DiscoveredProvider,
  MCPServer,
  ProviderConfig,
  UserPreferences,
} from "../protocol/providers";
import type {
  BranchList,
  DirEntry,
  DockerAction,
  DockerContainerInfo,
  EnableBypassPermissionsResult,
  ExecutionTarget,
  GitHeadInfo,
  GitHubRepo,
  GitHubStatus,
  GitStatusAndDiff,
  NodeInfo,
  Project,
  ProjectFileContent,
  ProjectOverview,
  ProjectPullRequestsResponse,
  SkillEntry,
  TargetFileEntry,
  Thread,
  ThreadDetail,
  ThreadGitInfo,
  ThreadPullRequestsResponse,
  ThreadWorktreeResult,
  TurnAttachment,
  TurnIntent,
  TurnRecord,
  WorktreeInfo,
  WorktreeList,
} from "../protocol/targets";
import { shouldHydrateFromServer } from "../stores/thread-snapshot";
import {
  useThreadStreamStore,
  type ThreadStreamState,
} from "../stores/thread-stream-store";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import {
  discardThreadSnapshot,
  hydrateThreadFromSnapshot,
  scheduleThreadSnapshot,
} from "./thread-snapshots";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { applyRewindResult } from "./rewind";
import { createFrameBatcher } from "./frame-batcher";

/**
 * Events that end or start a turn, or need the user, apply at once instead of waiting for
 * the frame batch: the query cache flips its live flag in the same message handler.
 */
const FLUSH_NOW_EVENTS: ReadonlySet<string> = new Set([
  "turn_started",
  "turn_completed",
  "turn_failed",
  "turn_cancelled",
  "thread_rewound",
  "approval_requested",
  "question_requested",
  "plan_proposed",
]);

export { applyWorkspaceEventToQueryClient, queryKeys };
export * from "./machines";
export * from "./cloud";
export * from "./admin";
export * from "./github";
export * from "./auth";
export * from "./issues";
export * from "./flows";
export * from "./drive";
export * from "./memory";
export * from "./automations";
export * from "./thread-waiting";
export * from "./outcomes";
export * from "./connectors";
export * from "./model-connections";
export * from "./dev-auth";
export * from "./integrations";
export * from "./thread-live-status";
import { helloDisagreesWithDetail } from "./thread-live-status";
export * from "./hover-intent";
export * from "./thread-snapshots";
export * from "./rewind";
export * from "./thread-access";
export * from "./workstreams";

type QueryOptionOverrides<
  TData,
  TQueryKey extends QueryKey = QueryKey,
> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

function combineEnabled<TData, TQueryKey extends QueryKey>(
  required: boolean,
  userEnabled: QueryOptionOverrides<TData, TQueryKey>["enabled"],
): QueryOptionOverrides<TData, TQueryKey>["enabled"] {
  if (!required) {
    return false;
  }
  if (typeof userEnabled === "function") {
    return (query) => required && userEnabled(query);
  }
  return userEnabled ?? true;
}

// ==================== Queries ====================

export function useHealth(
  options?: QueryOptionOverrides<
    HealthResponse,
    ReturnType<typeof queryKeys.health>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.health(),
    queryFn: ({ signal }) => api.health(signal),
  });
}

export function useRefreshHealth() {
  const api = useApi();
  const queryClient = useQueryClient();
  return () =>
    queryClient.fetchQuery({
      queryKey: queryKeys.health(),
      queryFn: ({ signal }) => api.health(signal),
      staleTime: 0,
    });
}

export function useBootstrap(
  options?: QueryOptionOverrides<
    BootstrapResponse,
    ReturnType<typeof queryKeys.bootstrap>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.bootstrap(),
    queryFn: ({ signal }) => api.bootstrap(signal),
  });
}

export function useNodes(
  options?: QueryOptionOverrides<NodeInfo[], typeof queryKeys.nodes.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.nodes.all,
    queryFn: ({ signal }) => api.listNodes(signal),
  });
}

export function useTargets(
  options?: QueryOptionOverrides<
    ExecutionTarget[],
    typeof queryKeys.targets.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.all,
    queryFn: ({ signal }) => api.listTargets(signal),
  });
}

export function useProjects(
  options?: QueryOptionOverrides<Project[], typeof queryKeys.projects.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.all,
    queryFn: ({ signal }) => api.listProjects(signal),
  });
}

export function useProject(
  id: string | undefined,
  options?: QueryOptionOverrides<
    Project,
    ReturnType<typeof queryKeys.projects.detail>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.detail(id ?? ""),
    queryFn: ({ signal }) => api.getProject(id!, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useProjectOverview(
  id: string | undefined,
  opts?: { commitLimit?: number; summaryOnly?: boolean },
  options?: QueryOptionOverrides<
    ProjectOverview,
    ReturnType<typeof queryKeys.projects.overview>
  >,
) {
  const api = useApi();
  const commitLimit = opts?.commitLimit ?? 20;
  const summaryOnly = opts?.summaryOnly ?? false;
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.overview(id ?? "", commitLimit, summaryOnly),
    queryFn: ({ signal }) =>
      api.getProjectOverview(id!, { commitLimit, summaryOnly }, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useProjectFile(
  id: string | undefined,
  filePath: string | undefined,
  options?: QueryOptionOverrides<
    ProjectFileContent,
    ReturnType<typeof queryKeys.projects.file>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.file(id ?? "", filePath ?? ""),
    queryFn: ({ signal }) => api.getProjectFile(id!, filePath!, signal),
    enabled: combineEnabled(Boolean(id && filePath), options?.enabled),
  });
}

/** A project's files: its target's checkout, or (cloud project / offline device) its GitHub repo. */
export function useProjectFiles(
  id: string | undefined,
  query?: string,
  options?: QueryOptionOverrides<
    TargetFileEntry[],
    ReturnType<typeof queryKeys.projects.files>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.files(id ?? "", query),
    queryFn: ({ signal }) => api.listProjectFiles(id!, query, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useThreads(
  params?: ListThreadsParams,
  options?: QueryOptionOverrides<
    Thread[],
    ReturnType<typeof queryKeys.threads.list>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.threads.list(params),
    queryFn: ({ signal }) => api.listThreads(params, signal),
  });
}

/**
 * Turns fetched when a thread opens and per "load earlier turns" page. Kept small: one
 * big turn can carry megabytes of tool output and subagent steps.
 */
export const DEFAULT_THREAD_WINDOW_TURNS = 6;

export type UseThreadOptions = QueryOptionOverrides<ThreadDetail, QueryKey> &
  GetThreadOptions;

export function useThread(
  id: string | undefined,
  options?: UseThreadOptions,
) {
  const api = useApi();
  const { limitTurns, compactAttachments, ...queryOptions } = options ?? {};
  const effectiveLimit =
    limitTurns !== undefined ? limitTurns : DEFAULT_THREAD_WINDOW_TURNS;
  const effectiveCompact = compactAttachments ?? true;
  // Use a distinct query key when a caller requests a custom window (e.g. hover preview
  // with limitTurns: 4) so it never overwrites the main thread detail cache.
  const isCustomWindow =
    limitTurns !== undefined && limitTurns !== DEFAULT_THREAD_WINDOW_TURNS;
  const queryKey: QueryKey = isCustomWindow
    ? ([...queryKeys.threads.detail(id ?? ""), "window", effectiveLimit] as const)
    : queryKeys.threads.detail(id ?? "");

  return useQuery({
    refetchOnWindowFocus: false,
    staleTime: 5_000,
    ...queryOptions,
    queryKey,
    queryFn: ({ signal }) =>
      api.getThread(id!, signal, {
        limitTurns: effectiveLimit,
        compactAttachments: effectiveCompact,
      }),
    enabled: combineEnabled(Boolean(id), queryOptions.enabled),
  });
}

/** Prefetch a thread's detail and hydrate its stream store on hover so switching feels instant. */
export function usePrefetchThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useCallback(
    (threadId: string) => {
      if (!threadId) return;
      void queryClient
        .prefetchQuery({
          queryKey: queryKeys.threads.detail(threadId),
          queryFn: ({ signal }) =>
            api.getThread(threadId, signal, {
              limitTurns: DEFAULT_THREAD_WINDOW_TURNS,
              compactAttachments: true,
            }),
          staleTime: 10_000,
        })
        .then(() => {
          const detail = queryClient.getQueryData<ThreadDetail>(
            queryKeys.threads.detail(threadId),
          );
          if (!detail) return;
          const current = useThreadStreamStore.getState().threads[threadId];
          if (shouldHydrateFromServer(current, detail)) {
            useThreadStreamStore.getState().hydrate(threadId, detail);
            scheduleThreadSnapshot(threadId);
          }
        })
        .catch(() => {});
    },
    [api, queryClient],
  );
}

export interface PrefetchThreadOnHover {
  /** Pointer entered / focus reached a thread row. */
  start: (threadId: string) => void;
  /** Pointer left / focus left the row. */
  cancel: (threadId?: string) => void;
}

/**
 * Hover-intent prefetch: the thread detail is only fetched once the pointer rests on a
 * row for `PREFETCH_HOVER_INTENT_MS`, so sweeping over the sidebar fetches nothing.
 */
export function usePrefetchThreadOnHover(): PrefetchThreadOnHover {
  const prefetch = usePrefetchThread();
  const prefetchRef = useRef(prefetch);
  prefetchRef.current = prefetch;
  const intentRef = useRef<HoverIntent | null>(null);
  if (intentRef.current === null) {
    intentRef.current = createHoverIntent((threadId) => prefetchRef.current(threadId));
  }
  useEffect(() => () => intentRef.current?.cancel(), []);
  return useMemo(
    () => ({
      start: (threadId: string) => intentRef.current?.enter(threadId),
      cancel: (threadId?: string) => intentRef.current?.leave(threadId),
    }),
    [],
  );
}

/** The server's cap on turns per history request. */
export const MAX_HISTORY_PAGE_TURNS = 50;

/**
 * Turns to ask for in one history request. Paging up asks for one page; a jump to an older
 * turn asks for every page down to the one holding it in a single request (TON-152), capped
 * at the server's limit.
 */
export function historyPageLimit(
  beforeTurnIndex: number,
  pageSize: number,
  untilTurnIndex?: number,
): number {
  if (untilTurnIndex === undefined || untilTurnIndex >= beforeTurnIndex) return pageSize;
  const pages = Math.ceil((beforeTurnIndex - untilTurnIndex) / pageSize);
  return Math.min(MAX_HISTORY_PAGE_TURNS, Math.max(pageSize, pages * pageSize));
}

export interface LoadEarlierOptions {
  /** Load down to (and including) the page holding this turn index. */
  untilTurnIndex?: number;
}

export interface UseLoadEarlierTurnsResult {
  loadEarlier: (options?: LoadEarlierOptions) => Promise<boolean>;
  loadingEarlier: boolean;
  hasMoreTurns: boolean;
  totalTurns: number;
}

/**
 * Fetches older turns/blocks for a paginated thread (`beforeTurnIndex`) and prepends
 * them into `useThreadStreamStore`, guarding against duplicate in-flight fetches.
 */
export function useLoadEarlierTurns(
  threadId: string | undefined,
  pageSize = DEFAULT_THREAD_WINDOW_TURNS,
): UseLoadEarlierTurnsResult {
  const api = useApi();
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const inFlightIdsRef = useRef<Set<string>>(new Set());
  const activeThreadIdRef = useRef<string | undefined>(threadId);
  activeThreadIdRef.current = threadId;

  const hasMoreTurns = useThreadStreamStore((state) =>
    threadId ? Boolean(state.threads[threadId]?.hasMoreTurns) : false,
  );
  const totalTurns = useThreadStreamStore((state) =>
    threadId ? (state.threads[threadId]?.totalTurns ?? 0) : 0,
  );

  // Sync loading indicator to whether the newly active thread has an in-flight fetch.
  useEffect(() => {
    setLoadingEarlier(Boolean(threadId && inFlightIdsRef.current.has(threadId)));
  }, [threadId]);

  const loadEarlier = useCallback(async (options?: LoadEarlierOptions): Promise<boolean> => {
    if (!threadId) return false;
    if (inFlightIdsRef.current.has(threadId)) return false;
    const stream = useThreadStreamStore.getState().threads[threadId];
    // Snapshot state is replaced wholesale by the server detail; page onto that instead.
    if (!stream || !stream.hasMoreTurns || stream.hydratedFromSnapshot) return false;
    const beforeTurnIndex =
      stream.oldestTurnIndex ??
      stream.turnsById[stream.turnOrder[0] ?? ""]?.turnIndex ??
      null;
    if (beforeTurnIndex === null || beforeTurnIndex <= 1) {
      return false;
    }

    inFlightIdsRef.current.add(threadId);
    setLoadingEarlier(true);
    try {
      const page = await api.getThreadHistory(threadId, {
        beforeTurnIndex,
        limit: historyPageLimit(beforeTurnIndex, pageSize, options?.untilTurnIndex),
        compactAttachments: true,
      });
      useThreadStreamStore.getState().prependHistory(threadId, page);
      return page.turns.length > 0;
    } catch {
      return false;
    } finally {
      inFlightIdsRef.current.delete(threadId);
      if (activeThreadIdRef.current === threadId) {
        setLoadingEarlier(false);
      }
    }
  }, [api, threadId, pageSize]);

  return {
    loadEarlier,
    loadingEarlier,
    hasMoreTurns,
    totalTurns,
  };
}

export function useModels(
  options?: QueryOptionOverrides<
    ModelCatalogEntry[],
    typeof queryKeys.models.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.models.all,
    queryFn: ({ signal }) => api.listModels(signal),
  });
}

export function useQuotas(
  options?: QueryOptionOverrides<QuotaStatus[], typeof queryKeys.quotas.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.quotas.all,
    queryFn: ({ signal }) => api.listQuotas(signal),
  });
}

export function useProviders(
  options?: QueryOptionOverrides<
    ProviderConfig[],
    typeof queryKeys.providers.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.providers.all,
    queryFn: ({ signal }) => api.listProviders(signal),
  });
}

export function usePreferences(
  options?: QueryOptionOverrides<
    UserPreferences,
    typeof queryKeys.preferences.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.preferences.all,
    queryFn: ({ signal }) => api.getPreferences(signal),
  });
}

export function useMcpServers(
  options?: QueryOptionOverrides<MCPServer[], typeof queryKeys.mcpServers.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.mcpServers.all,
    queryFn: ({ signal }) => api.listMcpServers(signal),
  });
}

export function useTargetFiles(
  targetId: string | undefined,
  cwd: string | undefined,
  query?: string,
  options?: QueryOptionOverrides<
    TargetFileEntry[],
    ReturnType<typeof queryKeys.targets.files>
  > & { limit?: number },
) {
  const api = useApi();
  const limit = options?.limit;
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.files(targetId ?? "", cwd ?? "", query, limit),
    queryFn: ({ signal }) =>
      api.listTargetFiles(targetId!, cwd!, query, signal, limit),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetFile(
  targetId: string | undefined,
  cwd: string | undefined,
  filePath: string | undefined,
  options?: QueryOptionOverrides<
    ProjectFileContent,
    ReturnType<typeof queryKeys.targets.file>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.file(targetId ?? "", cwd ?? "", filePath ?? ""),
    queryFn: ({ signal }) =>
      api.getTargetFile(targetId!, cwd!, filePath!, signal),
    enabled: combineEnabled(
      Boolean(targetId && cwd && filePath),
      options?.enabled,
    ),
  });
}

export function useTargetSkills(
  targetId: string | undefined,
  cwd: string | undefined,
  harness?: HarnessId,
  options?: QueryOptionOverrides<
    SkillEntry[],
    ReturnType<typeof queryKeys.targets.skills>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.targets.skills(targetId ?? "", cwd, harness),
    queryFn: ({ signal }) =>
      api.listTargetSkills(targetId!, cwd, harness, signal),
    enabled: combineEnabled(Boolean(targetId), options?.enabled),
  });
}

export function useTargetGit(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    GitStatusAndDiff,
    ReturnType<typeof queryKeys.targets.git>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.git(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.getTargetGit(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetDirs(
  targetId: string | undefined,
  query?: string,
  limit?: number,
  options?: QueryOptionOverrides<
    DirEntry[],
    ReturnType<typeof queryKeys.targets.dirs>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.dirs(targetId ?? "", query, limit),
    queryFn: ({ signal }) =>
      api.listTargetDirs(targetId!, query, limit, signal),
    enabled: combineEnabled(Boolean(targetId), options?.enabled),
  });
}

export function useTargetBranches(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    BranchList,
    ReturnType<typeof queryKeys.targets.branches>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.branches(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.listTargetBranches(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

/** Where `cwd` sits in git (repo / worktree / branch). `isRepo: false` for plain folders. */
export function useTargetHead(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    GitHeadInfo,
    ReturnType<typeof queryKeys.targets.head>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.targets.head(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.getTargetHead(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetWorktrees(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    WorktreeList,
    ReturnType<typeof queryKeys.targets.worktrees>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.targets.worktrees(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.listTargetWorktrees(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useThreadGit(
  threadId: string | undefined,
  options?: QueryOptionOverrides<
    ThreadGitInfo,
    ReturnType<typeof queryKeys.threads.git>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.threads.git(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadGit(threadId!, signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

export function useThreadPRs(
  threadId: string | undefined,
  options?: QueryOptionOverrides<
    ThreadPullRequestsResponse,
    ReturnType<typeof queryKeys.threads.prs>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.threads.prs(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadPRs(threadId!, false, signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

export function useProjectPRs(
  projectId: string | undefined,
  options?: QueryOptionOverrides<
    ProjectPullRequestsResponse,
    ReturnType<typeof queryKeys.projects.prs>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.projects.prs(projectId ?? ""),
    queryFn: ({ signal }) => api.listProjectPRs(projectId!, false, signal),
    enabled: combineEnabled(Boolean(projectId), options?.enabled),
  });
}

export function useGitHubStatus(
  options?: QueryOptionOverrides<
    GitHubStatus,
    ReturnType<typeof queryKeys.github.status>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.status(),
    queryFn: ({ signal }) => api.getGitHubStatus(signal),
  });
}

export function useGitHubRepos(
  query?: string,
  limit?: number,
  options?: QueryOptionOverrides<
    GitHubRepo[],
    ReturnType<typeof queryKeys.github.repos>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.repos(query, limit),
    queryFn: ({ signal }) => api.listGitHubRepos(query, limit, signal),
  });
}

export function useGitHubBranches(
  owner: string | undefined,
  repo: string | undefined,
  options?: QueryOptionOverrides<
    BranchList,
    ReturnType<typeof queryKeys.github.branches>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.branches(owner ?? "", repo ?? ""),
    queryFn: ({ signal }) => api.listGitHubBranches(owner!, repo!, signal),
    enabled: combineEnabled(Boolean(owner && repo), options?.enabled),
  });
}

export function useDiscoverDocker(
  nodeId?: string,
  options?: QueryOptionOverrides<
    DockerContainerInfo[],
    ReturnType<typeof queryKeys.targets.discoverDocker>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.discoverDocker(nodeId),
    queryFn: ({ signal }) => api.discoverDockerContainers(nodeId, signal),
  });
}

// ==================== Thread Stream Hook ====================

export interface UseThreadStreamResult {
  detail: ThreadDetail | undefined;
  stream: ThreadStreamState | undefined;
  wsStatus: WSConnectionStatus;
  isLoading: boolean;
  /** The thread detail is being (re)fetched: what the page holds may be out of date. */
  isFetching: boolean;
  error: Error | null;
  send: (message: WSClientMessage) => boolean;
}

export interface UseThreadStreamOptions {
  /**
   * The thread is shown beside the page's own thread (a side thread in the panel, TON-163): it
   * streams the same way but doesn't become the store's active thread.
   */
  secondary?: boolean;
}

export function useThreadStream(
  threadId: string | undefined,
  options?: UseThreadStreamOptions,
): UseThreadStreamResult {
  const platform = usePlatform();
  const queryClient = useQueryClient();
  const threadQuery = useThread(threadId);
  const stream = useThreadStreamStore((state) =>
    threadId ? state.threads[threadId] : undefined,
  );
  const clientRef = useRef<ThreadWSClient | null>(null);
  const secondary = Boolean(options?.secondary);

  // The thread on screen is never evicted from memory; opening it bumps its recency.
  useEffect(() => {
    if (!threadId || secondary) return;
    useThreadStreamStore.getState().setActiveThread(threadId);
    return () => {
      if (useThreadStreamStore.getState().activeThreadId === threadId) {
        useThreadStreamStore.getState().setActiveThread(null);
      }
    };
  }, [threadId, secondary]);

  // No in-memory state yet: paint the persisted snapshot while the network loads.
  // The server detail then replaces it whatever its seq (shouldHydrateFromServer).
  useEffect(() => {
    if (!threadId || threadQuery.data) return;
    if (useThreadStreamStore.getState().threads[threadId]) return;
    void hydrateThreadFromSnapshot(threadId);
    // Only on thread switch; a later snapshot read could never win against live data.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId]);

  useEffect(() => {
    if (!threadId || !threadQuery.data) return;
    const current = useThreadStreamStore.getState().threads[threadId];
    // Avoid rebuilding the entire thread state on equal-seq background refetches;
    // only re-hydrate on first load, newer seqs, live-status divergence, or over a snapshot.
    if (shouldHydrateFromServer(current, threadQuery.data)) {
      useThreadStreamStore.getState().hydrate(threadId, threadQuery.data);
      scheduleThreadSnapshot(threadId);
    }
  }, [threadId, threadQuery.data]);

  // The server could not load the thread: never leave disk state standing in for it
  // (the page shows the error), and forget it for good when the thread is gone.
  const loadError = threadQuery.error;
  useEffect(() => {
    if (!threadId || !loadError) return;
    const current = useThreadStreamStore.getState().threads[threadId];
    if (!current?.hydratedFromSnapshot) return;
    useThreadStreamStore.getState().clearThread(threadId);
    const status = (loadError as { status?: unknown }).status;
    if (status === 403 || status === 404) discardThreadSnapshot(threadId);
  }, [threadId, loadError]);

  // The WS resumes from the stream's seq, so it waits until server state replaced a
  // snapshot (one effect after the detail lands): never resume from disk state.
  const snapshotOnly = useThreadStreamStore((state) =>
    threadId ? Boolean(state.threads[threadId]?.hydratedFromSnapshot) : false,
  );
  const readyToStream = Boolean(threadId) && !threadQuery.isPending && !snapshotOnly;

  useEffect(() => {
    if (!threadId || !readyToStream) return;

    const initialSeq =
      useThreadStreamStore.getState().threads[threadId]?.lastAppliedSeq ?? 0;

    const client = new ThreadWSClient({
      wsBaseUrl: platform.wsBaseUrl,
      getAuthToken: platform.getAuthToken,
      threadId,
      initialAfterSeq: initialSeq,
      getAfterSeq: () =>
        useThreadStreamStore.getState().threads[threadId]?.lastAppliedSeq ?? 0,
    });
    clientRef.current = client;

    // Coalesce WS replays and delta storms into one atomic store commit per animation frame
    // (TON-147): applied per message, a fast stream re-rendered the transcript 1,000+ times
    // a second. Turn boundaries flush at once so the page never sees a turn end late.
    const batcher = createFrameBatcher<{
      seq: number;
      ts: string;
      event: Extract<WSServerMessage, { type: "event" }>["event"];
    }>((batch) => useThreadStreamStore.getState().applyEventsBatch(threadId, batch));

    const unsubStatus = client.onStatusChange((status) => {
      useThreadStreamStore.getState().setWsStatus(threadId, status);
    });
    const unsubMsg = client.onMessage((msg) => {
      if (msg.type === "event") {
        batcher.push({ seq: msg.seq, ts: msg.ts, event: msg.event });
        if (FLUSH_NOW_EVENTS.has(msg.event.type)) batcher.flush();
      } else {
        useThreadStreamStore.getState().applyServerMessage(threadId, msg);
        if (msg.type === "hello") {
          // The server says, on every (re)subscribe, which turn is live on the thread right
          // now. Keep the detail's live flag in step with it: a client that missed
          // turn_started (hot reload, a dropped socket, a wake while the tab slept) otherwise
          // showed a running thread with no loading at all (TON-138).
          const prev = queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId));
          if (helloDisagreesWithDetail(prev, msg.activeTurnId)) {
            void queryClient.invalidateQueries({
              queryKey: queryKeys.threads.detail(threadId),
              exact: true,
            });
          }
        }
        return;
      }
      const eventType = msg.event.type;
      if (eventType === "turn_started") {
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          (prev) =>
            prev
              ? {
                  ...prev,
                  liveActive: true,
                  activeTurnId: msg.event.turnId,
                  thread: {
                    ...prev.thread,
                    status: "running",
                    lastTurnId: msg.event.turnId,
                  },
                }
              : prev,
        );
      } else if (
        eventType === "turn_completed" ||
        eventType === "turn_failed" ||
        eventType === "turn_cancelled"
      ) {
        const nextStatus =
          eventType === "turn_failed" ? "error" : "idle";
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          (prev) =>
            prev
              ? {
                  ...prev,
                  liveActive: false,
                  activeTurnId: undefined,
                  thread: {
                    ...prev.thread,
                    status: nextStatus,
                  },
                }
              : prev,
        );
        // Context window changes after every turn; refresh lazily.
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.context(threadId),
        });
        // Persist the finished turn (after the batch above lands in the store).
        scheduleThreadSnapshot(threadId);
      } else if (eventType === "turn_usage") {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.context(threadId),
        });
      } else if (eventType === "thread_rewound") {
        // Rewound (here or in another tab / browser): queued messages sent into the removed
        // turns must never be sent again (TON-129). Overwrite the persisted window too.
        const ev = msg.event;
        useThreadInteractionStore
          .getState()
          .dropSteersForTurns(threadId, [ev.turnId, ...(ev.removedTurnIds ?? [])]);
        scheduleThreadSnapshot(threadId);
      } else if (eventType === "steer_cancelled") {
        // Withdrawn on the server (possibly from another tab): never send it from here.
        const ev = msg.event;
        if (ev.steerId) {
          useThreadInteractionStore
            .getState()
            .dismissSteerIds(threadId, [ev.steerId], Date.now());
        }
      }
    });

    client.connect();

    return () => {
      // What already arrived still lands (the socket resumes after the store's seq).
      batcher.flush();
      batcher.dispose();
      unsubStatus();
      unsubMsg();
      client.close();
      if (clientRef.current === client) {
        clientRef.current = null;
      }
    };
  }, [platform.wsBaseUrl, platform.getAuthToken, queryClient, readyToStream, threadId]);

  const send = useCallback((message: WSClientMessage): boolean => {
    return clientRef.current?.send(message) ?? false;
  }, []);

  return {
    detail: threadQuery.data,
    stream,
    wsStatus: stream?.wsStatus ?? "idle",
    isLoading: threadQuery.isLoading,
    isFetching: threadQuery.isFetching,
    error: threadQuery.error,
    send,
  };
}

// ==================== Mutations ====================

/** Side threads of `threadId` (TON-163), kept fresh by `thread.created` / `thread.updated`. */
export function useSideThreads(
  threadId: string | undefined,
  options?: QueryOptionOverrides<Thread[], ReturnType<typeof queryKeys.threads.sideThreads>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.threads.sideThreads(threadId ?? ""),
    queryFn: ({ signal }) => api.listSideThreads(threadId ?? "", signal),
    enabled: Boolean(threadId) && (options?.enabled ?? true),
  });
}

/** Open a side thread of a thread (TON-163). */
export function useCreateSideThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, { threadId: string; input?: CreateSideThreadInput }>({
    mutationFn: ({ threadId, input }) => api.createSideThread(threadId, input),
    onSuccess: (created, { threadId }) => {
      queryClient.setQueryData<Thread[]>(queryKeys.threads.sideThreads(threadId), (prev) =>
        Array.isArray(prev) && !prev.some((t) => t.id === created.id) ? [created, ...prev] : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.sideThreads(threadId) });
    },
  });
}

export function useCreateThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, CreateThreadInput>({
    mutationFn: (input) => api.createThread(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useUpdateThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, { id: string; patch: UpdateThreadInput }>({
    mutationFn: ({ id, patch }) => api.updateThread(id, patch),
    onSuccess: (updated, vars) => {
      if (vars.patch.archived) discardThreadSnapshot(updated.id);
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(updated.id),
        // The PATCH reply has no per-person fields (unread, TON-170): keep the cached ones.
        (prev) => (prev ? { ...prev, thread: { ...updated, unread: prev.thread.unread } } : prev),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      if (vars.patch.targetId !== undefined || vars.patch.machineId !== undefined) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      }
      if (vars.patch.runOn !== undefined || vars.patch.targetId !== undefined) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.thread(updated.id) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadChanges(updated.id) });
      }
    },
  });
}

/**
 * Mark a thread read or unread for the signed-in person (TON-170). Optimistic: every cached
 * list and the detail flip at once, and roll back if the server refuses.
 */
export function useSetThreadUnread() {
  const api = useApi();
  const queryClient = useQueryClient();
  const patch = (id: string, unread: boolean) => {
    queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail(id), (prev) =>
      prev && Boolean(prev.thread.unread) !== unread ? { ...prev, thread: { ...prev.thread, unread } } : prev,
    );
    queryClient.setQueriesData<Thread[]>({ queryKey: ["threads", "list"] }, (prev) =>
      Array.isArray(prev) && prev.some((t) => t.id === id && Boolean(t.unread) !== unread)
        ? prev.map((t) => (t.id === id ? { ...t, unread } : t))
        : prev,
    );
  };
  return useMutation<{ id: string; unread: boolean }, Error, { id: string; unread: boolean }, { previous: boolean }>({
    mutationFn: ({ id, unread }) => api.setThreadUnread(id, unread),
    onMutate: ({ id, unread }) => {
      patch(id, unread);
      return { previous: !unread };
    },
    onError: (_err, { id }, ctx) => {
      if (ctx) patch(id, ctx.previous);
    },
  });
}

/**
 * What the signed-in caller may do on `thread` (TON-116): edit, share, delete, archive. While the
 * caller is loading everything is allowed (the server enforces the rules), so nothing flashes.
 */
export function useThreadAccess(thread: Thread | undefined): ThreadAccess {
  const me = useAuthMe();
  const loaded = Boolean(me.data);
  const { kind, userId, role } = me.data ?? {};
  const creator = thread?.createdByUserId;
  const editorsKey = (thread?.editorUserIds ?? []).join(",");
  return useMemo(
    () =>
      threadAccess(
        thread ? { createdByUserId: creator, editorUserIds: editorsKey ? editorsKey.split(",") : [] } : undefined,
        loaded && kind ? { kind, userId, role } : undefined,
      ),
    // `thread` itself changes identity on every stream event; only these fields matter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [Boolean(thread), creator, editorsKey, loaded, kind, userId, role],
  );
}

/** Point a thread at a branch: in place (`checkout`) or in an isolated worktree. */
export function useSetThreadWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ThreadWorktreeResult,
    Error,
    { id: string; input: SetThreadWorktreeInput }
  >({
    mutationFn: ({ id, input }) => api.setThreadWorktree(id, input),
    onSuccess: (result) => {
      const updated = result.thread;
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(updated.id),
        (prev) => (prev ? { ...prev, thread: updated } : prev),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      void queryClient.invalidateQueries({
        queryKey: ["targets", updated.targetId],
      });
    },
  });
}

export function useCreateTargetBranch() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    GitHeadInfo,
    Error,
    { targetId: string; input: CreateBranchInput }
  >({
    mutationFn: ({ targetId, input }) => api.createTargetBranch(targetId, input),
    onSuccess: (_head, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useCreateTargetWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    WorktreeInfo,
    Error,
    { targetId: string; input: CreateWorktreeInput }
  >({
    mutationFn: ({ targetId, input }) =>
      api.createTargetWorktree(targetId, input),
    onSuccess: (_wt, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useDeleteTargetBranch() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { targetId: string; input: DeleteBranchInput }>({
    mutationFn: ({ targetId, input }) => api.deleteTargetBranch(targetId, input),
    onSuccess: (_v, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useRemoveTargetWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { targetId: string; input: RemoveWorktreeInput }
  >({
    mutationFn: ({ targetId, input }) =>
      api.removeTargetWorktree(targetId, input),
    onSuccess: (_v, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useDeleteThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteThread(id),
    onSuccess: (_data, id) => {
      discardThreadSnapshot(id);
      useThreadStreamStore.getState().clearThread(id);
      queryClient.removeQueries({ queryKey: queryKeys.threads.detail(id) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useSendTurn() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    SendTurnResult,
    Error,
    { threadId: string; input: SendTurnInput }
  >({
    mutationFn: ({ threadId, input }) => api.sendTurn(threadId, input),
    onSuccess: (_turn, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useEditTurn() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    TurnRecord,
    Error,
    { threadId: string; turnId: string; input: EditTurnInput }
  >({
    mutationFn: ({ threadId, turnId, input }) =>
      api.editTurn(threadId, turnId, input),
    onSuccess: async (_turn, { threadId }) => {
      discardThreadSnapshot(threadId);
      try {
        const fresh = await api.getThread(threadId, undefined, {
          limitTurns: DEFAULT_THREAD_WINDOW_TURNS,
          compactAttachments: true,
        });
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          fresh,
        );
        useThreadStreamStore.getState().hydrate(threadId, fresh);
        scheduleThreadSnapshot(threadId);
      } catch {
        useThreadStreamStore.getState().clearThread(threadId);
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.detail(threadId),
        });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useCancelTurn() {
  const api = useApi();
  return useMutation<void, Error, string>({
    mutationFn: (threadId) => api.cancelTurn(threadId),
  });
}

/** Retry a thread's failed project checkout (re-runs its last message once the repo is ready). */
export function useRetryCheckout() {
  const api = useApi();
  return useMutation<TurnRecord | undefined, Error, string>({
    mutationFn: (threadId) => api.retryCheckout(threadId),
  });
}

export function useSteerTurn() {
  const api = useApi();
  return useMutation<
    SteerReceipt | undefined,
    Error,
    { threadId: string; text: string; attachments?: TurnAttachment[]; intent?: TurnIntent }
  >({
    mutationFn: ({ threadId, text, attachments, intent }) =>
      api.steerTurn(threadId, text, attachments, intent),
  });
}

export function useCancelSteer() {
  const api = useApi();
  return useMutation<void, Error, { threadId: string; steerId: string }>({
    mutationFn: ({ threadId, steerId }) => api.cancelSteer(threadId, steerId),
  });
}

export interface UseRewindTurnOptions {
  /**
   * Runs once the rewind succeeded and the removed message is back in the composer. It is
   * part of the hook's own options, so it runs even when the message row that started the
   * rewind has unmounted meanwhile; callbacks passed to `mutate()` would not (TON-128).
   */
  onRewound?: (result: RewindTurnResult) => void;
  onError?: (error: Error) => void;
}

export interface RewindTurnVariables {
  threadId: string;
  turnId: string;
  restoreFiles?: boolean;
}

/**
 * Options of the rewind mutation (exported for tests). Everything that must happen after a
 * rewind lives here, in the mutation's own callbacks: TanStack only runs callbacks passed to
 * `mutate()` while the calling component is still mounted, and the message row that starts a
 * rewind is removed from the transcript by the rewind itself (TON-128).
 */
export function rewindTurnMutationOptions(
  api: Pick<Ton618ApiClient, "rewindTurn">,
  queryClient: QueryClient,
  getOptions: () => UseRewindTurnOptions | undefined,
): MutationOptions<RewindTurnResult, Error, RewindTurnVariables> {
  return {
    mutationFn: ({ threadId, turnId, restoreFiles }) =>
      api.rewindTurn(threadId, turnId, { restoreFiles }),
    onSuccess: (result, { threadId, turnId }) => {
      const rewoundTurnId = result.turnId || turnId;
      const removed = [rewoundTurnId, ...(result.removedTurnIds ?? [])];
      // The prompt goes back in the composer and queued steers of the removed turns are
      // forgotten first: nothing below may stop that (TON-128, TON-129).
      applyRewindResult(threadId, {
        ...result,
        turnId: rewoundTurnId,
        removedTurnIds: result.removedTurnIds ?? [],
      });
      // The server truncated turns/blocks: trim the local stream the same way (the WS
      // `thread_rewound` event may already have done it) instead of clearing it, so the
      // transcript never goes blank and the socket's status stays (TON-40), then refetch.
      discardThreadSnapshot(threadId);
      useThreadStreamStore.getState().removeTurns(threadId, removed);
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.context(threadId),
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      getOptions()?.onRewound?.(result);
    },
    onError: (error) => getOptions()?.onError?.(error),
  };
}

export function useRewindTurn(options?: UseRewindTurnOptions) {
  const api = useApi();
  const queryClient = useQueryClient();
  const optionsRef = useRef(options);
  optionsRef.current = options;
  return useMutation<RewindTurnResult, Error, RewindTurnVariables>(
    rewindTurnMutationOptions(api, queryClient, () => optionsRef.current),
  );
}

export function useCompactThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (threadId) => api.compactThread(threadId),
    onSuccess: (_data, threadId) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useDecidePlan() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; planId: string; input: DecidePlanInput }
  >({
    mutationFn: ({ threadId, planId, input }) =>
      api.decidePlan(threadId, planId, input),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useDecideApproval() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; approvalId: string; decision: ApprovalDecision }
  >({
    mutationFn: ({ threadId, approvalId, decision }) =>
      api.decideApproval(threadId, approvalId, decision),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useAnswerQuestion() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; questionId: string; input: AnswerQuestionInput }
  >({
    mutationFn: ({ threadId, questionId, input }) =>
      api.answerQuestion(threadId, questionId, input),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useStopTask() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { threadId: string; taskId: string }>({
    mutationFn: ({ threadId, taskId }) => api.stopTask(threadId, taskId),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useResumeTask() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; taskId: string; message?: string }
  >({
    mutationFn: ({ threadId, taskId, message }) =>
      api.resumeTask(threadId, taskId, message),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useCreateTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ExecutionTarget, Error, CreateTargetInput>({
    mutationFn: (input) => api.createTarget(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdateTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ExecutionTarget,
    Error,
    { id: string; patch: UpdateTargetInput }
  >({
    mutationFn: ({ id, patch }) => api.updateTarget(id, patch),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDeleteTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteTarget(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ExecutionTarget, Error, string>({
    mutationFn: (id) => api.probeTarget(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDockerAction() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ExecutionTarget | void,
    Error,
    { id: string; action: DockerAction }
  >({
    mutationFn: ({ id, action }) => api.dockerAction(id, action),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({
        queryKey: ["targets", "discover", "docker"],
      });
    },
  });
}

export function useEnableTargetBypassPermissions() {
  const api = useApi();
  return useMutation<
    EnableBypassPermissionsResult,
    Error,
    { targetId: string; cwd?: string }
  >({
    mutationFn: ({ targetId, cwd }) =>
      api.enableTargetBypassPermissions(targetId, cwd),
  });
}

export function useCreateProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ProviderConfig, Error, CreateProviderInput>({
    mutationFn: (input) => api.createProvider(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdateProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ProviderConfig,
    Error,
    { id: string; input: UpdateProviderInput }
  >({
    mutationFn: ({ id, input }) => api.updateProvider(id, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeProvider() {
  const api = useApi();
  return useMutation<ProbeProviderResult, Error, ProbeProviderInput>({
    mutationFn: (input) => api.probeProvider(input),
  });
}

export function useDeleteProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteProvider(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDiscoverProviders() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DiscoveredProvider[], Error, string | undefined>({
    mutationFn: (nodeId) => api.discoverProviders(nodeId),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeQuotas() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<QuotaStatus[], Error, string | undefined>({
    mutationFn: (targetId) => api.probeQuotas(targetId),
    onSuccess: (quotas) => {
      if (quotas.length > 0) {
        queryClient.setQueryData<QuotaStatus[]>(queryKeys.quotas.all, quotas);
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Puts a just-created project in the cached list so pickers can show it as selected
 * before the refetch lands (TON-139). */
export function upsertProjectInList(
  list: readonly Project[] | undefined,
  project: Project,
): Project[] | undefined {
  if (!list) return undefined;
  return list.some((p) => p.id === project.id)
    ? list.map((p) => (p.id === project.id ? project : p))
    : [...list, project];
}

export function useCreateProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, CreateProjectInput>({
    mutationFn: (input) => api.createProject(input),
    onSuccess: (project) => {
      queryClient.setQueryData<Project[] | undefined>(queryKeys.projects.all, (list) =>
        upsertProjectInList(list, project),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdateProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { id: string; patch: UpdateProjectInput }>(
    {
      mutationFn: ({ id, patch }) => api.updateProject(id, patch),
      onSuccess: () => {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.projects.all,
        });
        void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      },
    },
  );
}

/** The project also lives on one more of my machines (TON-161). */
export function useAddProjectLocation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { projectId: string } & AddProjectLocationInput>({
    mutationFn: ({ projectId, ...input }) => api.addProjectLocation(projectId, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Forget where the project lives on one machine (files are never touched). */
export function useRemoveProjectLocation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { projectId: string; targetId: string }>({
    mutationFn: ({ projectId, targetId }) => api.removeProjectLocation(projectId, targetId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Project folders (TON-194): add, remove, make primary, locate on a machine. */
export function useProjectFolderActions() {
  const api = useApi();
  const queryClient = useQueryClient();
  const settle = (project: Project) => {
    queryClient.setQueryData(queryKeys.projects.detail(project.id), project);
    void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
    void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
  };
  const add = useMutation<Project, Error, { projectId: string } & AddProjectFoldersInput>({
    mutationFn: ({ projectId, ...input }) => api.addProjectFolders(projectId, input),
    onSuccess: settle,
  });
  const remove = useMutation<Project, Error, { projectId: string; folderId: string }>({
    mutationFn: ({ projectId, folderId }) => api.removeProjectFolder(projectId, folderId),
    onSuccess: settle,
  });
  const setPrimary = useMutation<Project, Error, { projectId: string; folderId: string; targetId?: string }>({
    mutationFn: ({ projectId, folderId, targetId }) => api.setPrimaryProjectFolder(projectId, folderId, targetId),
    onSuccess: settle,
  });
  const locate = useMutation<Project, Error, { projectId: string; folderId: string; targetId: string; path: string }>({
    mutationFn: ({ projectId, folderId, targetId, path }) => api.putProjectFolderPath(projectId, folderId, targetId, path),
    onSuccess: settle,
  });
  return { add, remove, setPrimary, locate };
}

export function useDeleteProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteProject(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdatePreferences() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<UserPreferences, Error, Partial<UserPreferences>>({
    mutationFn: (patch) => api.updatePreferences(patch),
    onSuccess: (updated) => {
      queryClient.setQueryData<UserPreferences>(
        queryKeys.preferences.all,
        updated,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useCreateMcpServer() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<MCPServer, Error, CreateMcpServerInput>({
    mutationFn: (input) => api.createMcpServer(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.mcpServers.all,
      });
    },
  });
}

export function useDeleteMcpServer() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteMcpServer(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.mcpServers.all,
      });
    },
  });
}

// ==================== Jobs / Gateway / Usage / Captains ====================

/** Background jobs (harness installs). Live-updated via /ws/events job.* frames. */
export function useJobs(
  options?: QueryOptionOverrides<BackgroundJob[], typeof queryKeys.jobs.all>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: (query) =>
      (query.state.data ?? []).some((job) => job.status === "running")
        ? 1500
        : false,
    ...options,
    queryKey: queryKeys.jobs.all,
    queryFn: ({ signal }) => api.listJobs(signal),
  });
}

export function useInstallHarness() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    BackgroundJob,
    Error,
    { targetId: string; harness: HarnessId }
  >({
    mutationFn: ({ targetId, harness }) => api.installHarness(targetId, harness),
    onSuccess: (job) => {
      queryClient.setQueryData<BackgroundJob[]>(queryKeys.jobs.all, (prev) => {
        const list = Array.isArray(prev) ? prev : [];
        return [job, ...list.filter((item) => item.id !== job.id)];
      });
    },
  });
}

export function useGatewayStatus(
  options?: QueryOptionOverrides<
    GatewayRelayStatus,
    ReturnType<typeof queryKeys.gateway.status>
  >,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 15_000,
    ...options,
    queryKey: queryKeys.gateway.status(),
    queryFn: ({ signal }) => api.getGatewayStatus(signal),
  });
}

export function useUsage(
  query: UsageQuery,
  options?: QueryOptionOverrides<
    UsageAnalyticsResponse,
    ReturnType<typeof queryKeys.usage.query>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.usage.query(query),
    queryFn: ({ signal }) => api.getUsage(query, signal),
  });
}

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
    CaptainCard,
    Error,
    { id: string; patch: UpdateCaptainInput }
  >({
    mutationFn: ({ id, patch }) => api.updateCaptain(id, patch),
    onSuccess: (_card, { id, patch }) => {
      if (patch.archived) discardThreadSnapshot(id);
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
  return useMutation<void, Error, { captainId: string; threadId: string }>({
    mutationFn: ({ captainId, threadId }) =>
      api.releaseCaptainCrew(captainId, threadId),
    onSuccess: () => invalidateCaptainQueries(queryClient),
  });
}

// ==================== Bots: SOUL.md & MEMORY.md ====================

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

/** Context window usage for a thread (refreshes after each turn via invalidation). */
export function useThreadContext(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<
    ThreadContextUsage,
    ReturnType<typeof queryKeys.threads.context>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 15_000,
    retry: false,
    ...options,
    queryKey: queryKeys.threads.context(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadContext(threadId ?? "", signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

// ==================== Connectors (Lark, GitHub) ====================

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

// ==================== Integrations (TON-75) ====================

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

// ==================== Desktop browser ====================

/** Desktop browser host status + every tab (filter by thread in the caller). Live via `browser.tabs`. */
export function useBrowserStatus(
  options?: QueryOptionOverrides<
    BrowserHostStatus,
    ReturnType<typeof queryKeys.browser.status>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.browser.status(),
    queryFn: ({ signal }) => api.getBrowserStatus(undefined, signal),
  });
}

function upsertBrowserTab(
  queryClient: ReturnType<typeof useQueryClient>,
  tab: BrowserTab,
) {
  queryClient.setQueryData<BrowserHostStatus>(
    queryKeys.browser.status(),
    (prev) => {
      const tabs = prev?.tabs ?? [];
      const idx = tabs.findIndex((t) => t.tabId === tab.tabId);
      const next =
        idx === -1
          ? [...tabs, tab]
          : tabs.map((t) => (t.tabId === tab.tabId ? { ...t, ...tab } : t));
      return { connected: true, ...prev, tabs: next };
    },
  );
}

export function useOpenBrowserTab() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: OpenBrowserTabInput) => api.openBrowserTab(input),
    onSuccess: (tab) => {
      if (tab?.tabId) upsertBrowserTab(queryClient, tab);
    },
  });
}

export function useBrowserTabCommand() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      tabId: string;
      command: BrowserCommand;
      args?: Record<string, unknown>;
    }) => api.execBrowserCommand<unknown>(input.tabId, input.command, input.args),
    onSuccess: (result) => {
      if (
        result &&
        typeof result === "object" &&
        "tabId" in result &&
        "url" in result &&
        "createdAt" in result
      ) {
        upsertBrowserTab(queryClient, result as BrowserTab);
      }
    },
  });
}

export function useCloseBrowserTab() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tabId: string) => api.closeBrowserTab(tabId),
    onMutate: (tabId) => {
      queryClient.setQueryData<BrowserHostStatus>(
        queryKeys.browser.status(),
        (prev) =>
          prev ? { ...prev, tabs: prev.tabs.filter((t) => t.tabId !== tabId) } : prev,
      );
    },
  });
}
