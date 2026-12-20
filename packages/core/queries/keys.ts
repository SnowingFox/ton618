import type { QueryClient } from "@tanstack/react-query";
import type {
  AdminEventsQuery,
  AdminRange,
  AdminRunsQuery,
  AuditLogQuery,
  BillingUsageQuery,
  GatewayRequestsQuery,
  ListThreadsParams,
  MachineMetricsRange,
  UsageSummaryQuery,
} from "../api/client";
import type { BrowserHostStatus } from "../protocol/browser";
import type { WorkspaceEvent } from "../protocol/events";
import type { BackgroundJob, UsageQuery } from "../protocol/fleet";
import type { Issue, IssueDetail, ListIssuesParams } from "../protocol/issues";
import type { Flow, FlowDetail, ListFlowsParams } from "../protocol/flows";
import type { DriveListParams } from "../protocol/drive";
import type { ListCaptainMemoryParams } from "../protocol/memory";
import type { ListAutomationsParams } from "../protocol/automations";
import type { ListOutcomesParams, Outcome } from "../protocol/outcomes";
import type {
  CloudAdminOverview,
  CloudProjectSnapshots,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxPage,
  CloudThreadUsage,
  ListAdminCloudSandboxesParams,
  ListCloudSandboxesParams,
} from "../protocol/cloud";
import type {
  DevicePairing,
  Environment,
  MachineDetail,
  Prebuild,
} from "../protocol/machines";
import type { QuotaStatus } from "../protocol/models";
import type {
  ExecutionTarget,
  NodeInfo,
  Thread,
  ThreadDetail,
} from "../protocol/targets";
import {
  applyPairingToList,
  ingestMachine,
  mergeMachine,
  mergePrebuild,
  removeMachineFromList,
  upsertMachineInList,
  upsertPrebuildInList,
  type MachineView,
} from "./machines-cache";

export const queryKeys = {
  health: () => ["health"] as const,
  bootstrap: () => ["bootstrap"] as const,
  nodes: {
    all: ["nodes"] as const,
  },
  targets: {
    all: ["targets"] as const,
    files: (id: string, cwd: string, query?: string, limit?: number) =>
      ["targets", id, "files", cwd, query ?? "", limit ?? 0] as const,
    file: (id: string, cwd: string, filePath: string) =>
      ["targets", id, "file", cwd, filePath] as const,
    skills: (id: string, cwd?: string, harness?: string) =>
      ["targets", id, "skills", cwd ?? "", harness ?? ""] as const,
    git: (id: string, cwd: string) => ["targets", id, "git", cwd] as const,
    dirs: (id: string, query?: string, limit?: number) =>
      ["targets", id, "dirs", query ?? "", limit ?? 0] as const,
    branches: (id: string, cwd: string) =>
      ["targets", id, "branches", cwd] as const,
    head: (id: string, cwd: string) => ["targets", id, "head", cwd] as const,
    worktrees: (id: string, cwd: string) =>
      ["targets", id, "worktrees", cwd] as const,
    discoverDocker: (nodeId?: string) =>
      ["targets", "discover", "docker", nodeId ?? ""] as const,
  },
  github: {
    all: ["github"] as const,
    status: () => ["github", "status"] as const,
    repos: (query?: string, limit?: number) =>
      ["github", "repos", query ?? "", limit ?? 0] as const,
    branches: (owner: string, repo: string) =>
      ["github", "repos", owner, repo, "branches"] as const,
  },
  projects: {
    all: ["projects"] as const,
    detail: (id: string) => ["projects", "detail", id] as const,
    overview: (id: string, commitLimit = 20, summaryOnly = false) =>
      ["projects", "overview", id, commitLimit, summaryOnly] as const,
    file: (id: string, filePath: string) =>
      ["projects", "file", id, filePath] as const,
    files: (id: string, query?: string) => ["projects", "files", id, query ?? ""] as const,
    prs: (id: string) => ["projects", "prs", id] as const,
    githubIssues: (id: string, state?: string) =>
      ["projects", "githubIssues", id, state ?? ""] as const,
  },
  issues: {
    all: ["issues"] as const,
    list: (params?: ListIssuesParams) =>
      ["issues", "list", params ?? {}] as const,
    detail: (idOrCode: string) => ["issues", "detail", idOrCode] as const,
    events: (idOrCode: string, filter?: string) =>
      ["issues", "events", idOrCode, filter ?? "all"] as const,
  },
  automations: {
    all: ["automations"] as const,
    list: (params?: ListAutomationsParams) => ["automations", "list", params ?? {}] as const,
    detail: (id: string) => ["automations", "detail", id] as const,
  },
  wakeups: {
    all: ["wakeups"] as const,
    thread: (threadId: string) => ["wakeups", "thread", threadId] as const,
  },
  flows: {
    all: ["flows"] as const,
    list: (params?: ListFlowsParams) => ["flows", "list", params ?? {}] as const,
    detail: (idOrCode: string) => ["flows", "detail", idOrCode] as const,
  },
  drive: {
    all: ["drive"] as const,
    captain: (captainId: string) => ["drive", captainId] as const,
    summary: (captainId: string) => ["drive", captainId, "summary"] as const,
    entries: (captainId: string, params?: DriveListParams) =>
      ["drive", captainId, "entries", params ?? {}] as const,
    stat: (captainId: string, path: string) => ["drive", captainId, "stat", path] as const,
    versions: (captainId: string, path: string) => ["drive", captainId, "versions", path] as const,
    text: (captainId: string, path: string, version?: number) =>
      ["drive", captainId, "text", path, version ?? 0] as const,
  },
  memory: {
    all: ["memory"] as const,
    captain: (captainId: string) => ["memory", captainId] as const,
    list: (captainId: string, params?: ListCaptainMemoryParams) =>
      ["memory", captainId, "list", params ?? {}] as const,
  },
  outcomes: {
    all: ["outcomes"] as const,
    list: (params?: ListOutcomesParams) => ["outcomes", "list", params ?? {}] as const,
    detail: (idOrCode: string) => ["outcomes", "detail", idOrCode] as const,
    request: (idOrCode: string, requestId: string) => ["outcomes", "request", idOrCode, requestId] as const,
  },
  threads: {
    all: ["threads"] as const,
    list: (params?: ListThreadsParams) =>
      ["threads", "list", params ?? {}] as const,
    detail: (id: string) => ["threads", "detail", id] as const,
    context: (id: string) => ["threads", "context", id] as const,
    git: (id: string) => ["threads", "git", id] as const,
    prs: (id: string) => ["threads", "prs", id] as const,
    sideThreads: (id: string) => ["threads", "side", id] as const,
  },
  reactions: {
    turn: (threadId: string, turnId: string) => ["turn-reactions", threadId, turnId] as const,
  },
  models: {
    all: ["models"] as const,
  },
  quotas: {
    all: ["quotas"] as const,
  },
  providers: {
    all: ["providers"] as const,
  },
  modelConnections: {
    all: ["modelConnections"] as const,
    codexDevice: (sessionId: string) => ["modelConnections", "codex-device", sessionId] as const,
  },
  preferences: {
    all: ["preferences"] as const,
  },
  mcpServers: {
    all: ["mcpServers"] as const,
  },
  jobs: {
    all: ["jobs"] as const,
  },
  gateway: {
    status: () => ["gateway", "status"] as const,
  },
  usage: {
    all: ["usage"] as const,
    query: (q: UsageQuery) =>
      [
        "usage",
        q.range ?? "30d",
        q.from ?? "",
        q.to ?? "",
        q.harness ?? "all",
        q.limit ?? 0,
      ] as const,
  },
  workstreams: {
    all: ["workstreams"] as const,
    detail: (id: string) => ["workstreams", id] as const,
  },
  captains: {
    all: ["captains"] as const,
    crew: (captainId: string) => ["captains", captainId, "crew"] as const,
    crewUsage: (captainId: string) =>
      ["captains", captainId, "crew", "usage"] as const,
  },
  fleet: {
    summary: () => ["fleet", "summary"] as const,
  },
  cloud: {
    all: ["cloud"] as const,
    config: () => ["cloud", "config"] as const,
    lists: () => ["cloud", "sandboxes"] as const,
    list: (params?: ListCloudSandboxesParams) => ["cloud", "sandboxes", params ?? {}] as const,
    detail: (id: string) => ["cloud", "sandbox", id] as const,
    events: (id: string) => ["cloud", "events", id] as const,
    metrics: (id: string, range = "1h") => ["cloud", "metrics", id, range] as const,
    logs: (id: string, level = "") => ["cloud", "logs", id, level] as const,
    thread: (threadId: string) => ["cloud", "thread", threadId] as const,
    threadUsage: (threadId: string) => ["cloud", "thread-usage", threadId] as const,
    threadChanges: (threadId: string) => ["cloud", "thread-changes", threadId] as const,
    snapshots: (projectId: string) => ["cloud", "snapshots", projectId] as const,
    snapshotLog: (projectId: string, snapshotId: string) => ["cloud", "snapshot-log", projectId, snapshotId] as const,
    admin: () => ["cloud", "admin"] as const,
    adminSandboxes: (params?: ListAdminCloudSandboxesParams) => ["cloud", "admin-sandboxes", params ?? {}] as const,
    adminSandbox: (id: string) => ["cloud", "admin-sandbox", id] as const,
  },
  machines: {
    all: ["machines"] as const,
    config: () => ["machines", "config"] as const,
    lists: () => ["machines", "list"] as const,
    list: (projectId?: string) => ["machines", "list", projectId ?? ""] as const,
    detail: (id: string) => ["machines", "detail", id] as const,
    events: (id: string, limit = 50) =>
      ["machines", "events", id, limit] as const,
    metrics: (id: string, range = "1h") =>
      ["machines", "metrics", id, range] as const,
  },
  devices: {
    all: ["devices"] as const,
    list: () => ["devices", "list"] as const,
    pairings: () => ["devices", "pairings"] as const,
    facts: (nodeId: string) => ["devices", "facts", nodeId] as const,
  },
  environments: {
    all: ["environments"] as const,
    project: (projectId: string) =>
      ["environments", "project", projectId] as const,
    versions: (environmentId: string) =>
      ["environments", "versions", environmentId] as const,
    prebuilds: (environmentId: string) =>
      ["environments", "prebuilds", environmentId] as const,
    prebuild: (id: string) => ["environments", "prebuild", id] as const,
  },
  auth: {
    whoami: () => ["auth", "whoami"] as const,
    me: () => ["auth", "me"] as const,
    providers: () => ["auth", "providers"] as const,
    sessions: () => ["auth", "sessions"] as const,
  },
  desktopDownload: () => ["desktop", "download"] as const,
  apiKeys: {
    all: ["apiKeys"] as const,
  },
  billing: {
    all: ["billing"] as const,
    plans: () => ["billing", "plans"] as const,
    account: () => ["billing", "account"] as const,
    ledger: (limit: number) => ["billing", "ledger", limit] as const,
    usage: (q: BillingUsageQuery) =>
      ["billing", "usage", q.groupBy ?? "day", q.from ?? "", q.to ?? ""] as const,
    /** Under billing so billing.updated (metering tick, top-up) refreshes it. */
    summary: (q: UsageSummaryQuery) =>
      [
        "billing",
        "summary",
        q.from ?? "",
        q.to ?? "",
        q.source ?? "all",
        q.bucket ?? "",
        q.tz ?? "",
      ] as const,
  },
  permissionConnectors: {
    all: ["permissions", "connectors"] as const,
  },
  grants: {
    all: ["grants"] as const,
  },
  admin: {
    all: ["admin"] as const,
    overview: (range: AdminRange) => ["admin", "overview", range] as const,
    machines: () => ["admin", "machines"] as const,
    machine: (id: string) => ["admin", "machines", id] as const,
    machineMetrics: (id: string, range: MachineMetricsRange) =>
      ["admin", "machines", id, "metrics", range] as const,
    events: (q: AdminEventsQuery) =>
      [
        "admin",
        "events",
        q.type ?? "",
        q.machineId ?? "",
        q.threadId ?? "",
        q.severity ?? "",
        q.limit ?? 0,
      ] as const,
    runs: (q: AdminRunsQuery) =>
      ["admin", "runs", q.status ?? "", q.limit ?? 0] as const,
    trace: (turnId: string) => ["admin", "trace", turnId] as const,
    stability: (range: AdminRange) => ["admin", "stability", range] as const,
    gateway: (q: GatewayRequestsQuery) =>
      ["admin", "gateway", q.apiKeyId ?? "", q.limit ?? 0] as const,
    audit: (q: AuditLogQuery) =>
      ["admin", "audit", q.action ?? "", q.limit ?? 0] as const,
    storage: () => ["admin", "storage"] as const,
  },
  bots: {
    soul: (botId: string) => ["bots", botId, "soul"] as const,
    memory: (botId: string) => ["bots", botId, "memory"] as const,
    files: (botId: string) => ["bots", botId, "files"] as const,
    file: (botId: string, path: string) =>
      ["bots", botId, "file", path] as const,
    prs: (botId: string) => ["bots", botId, "prs"] as const,
    stack: (botId: string) => ["bots", botId, "stack"] as const,
  },
  // Kept outside "connectors" on purpose: see larkRegistrationKeys (TON-72).
  larkRegistration: {
    all: ["lark-registration"] as const,
    session: (sessionId: string) => ["lark-registration", sessionId] as const,
  },
  connectors: {
    all: ["connectors"] as const,
    conversations: (connectorId?: string, botId?: string) =>
      ["connectors", "conversations", connectorId ?? "", botId ?? ""] as const,
    // Under "connectors" so connectors.updated (sent on every inbound message and reply)
    // refreshes the Integrations view.
    integrations: (botId: string) => ["connectors", "integrations", botId] as const,
    conversationDetail: (conversationId: string) =>
      ["connectors", "conversation-detail", conversationId] as const,
  },
  browser: {
    status: () => ["browser", "status"] as const,
  },
} as const;

/**
 * Write one machine into every cached list (each scoped by its `?projectId=`) and its
 * detail entry. Returns the cached view.
 */
export function writeMachineToCache(
  queryClient: QueryClient,
  machine: MachineDetail,
  nowMs: number = Date.now(),
): MachineView {
  const view = ingestMachine(machine, nowMs);
  for (const [key] of queryClient.getQueriesData<MachineView[]>({
    queryKey: queryKeys.machines.lists(),
  })) {
    const scope = typeof key[2] === "string" && key[2] ? key[2] : undefined;
    queryClient.setQueryData<MachineView[]>(key, (prev) =>
      upsertMachineInList(prev, view, scope),
    );
  }
  queryClient.setQueryData<MachineView>(
    queryKeys.machines.detail(machine.id),
    (prev) => (prev ? mergeMachine(prev, view) : view),
  );
  return view;
}

export function removeMachineFromCache(
  queryClient: QueryClient,
  machineId: string,
): void {
  queryClient.setQueriesData<MachineView[]>(
    { queryKey: queryKeys.machines.lists() },
    (prev) => removeMachineFromList(prev, machineId),
  );
  queryClient.removeQueries({ queryKey: queryKeys.machines.detail(machineId) });
  queryClient.removeQueries({
    predicate: (query) =>
      query.queryKey[0] === "machines" &&
      (query.queryKey[1] === "events" || query.queryKey[1] === "metrics") &&
      query.queryKey[2] === machineId,
  });
}

/** Prebuild history, the prebuild's own entry and the environment's current prebuild. */
export function writePrebuildToCache(
  queryClient: QueryClient,
  prebuild: Prebuild,
): void {
  queryClient.setQueryData<Prebuild[]>(
    queryKeys.environments.prebuilds(prebuild.environmentId),
    (prev) => upsertPrebuildInList(prev, prebuild),
  );
  queryClient.setQueryData<Prebuild>(
    queryKeys.environments.prebuild(prebuild.id),
    (prev) => (prev ? mergePrebuild(prev, prebuild) : prev),
  );
  queryClient.setQueriesData<Environment>(
    { queryKey: ["environments", "project"] },
    (prev) => {
      if (!prev || prev.id !== prebuild.environmentId) return prev;
      const current = prev.currentPrebuild;
      if (current?.id === prebuild.id) {
        return { ...prev, currentPrebuild: mergePrebuild(current, prebuild) };
      }
      if (prebuild.isCurrent) {
        return { ...prev, currentPrebuild: prebuild };
      }
      return prev;
    },
  );
}

function applyPairingEvent(
  queryClient: QueryClient,
  pairing: DevicePairing | undefined,
): void {
  if (pairing) {
    queryClient.setQueryData<DevicePairing[]>(
      queryKeys.devices.pairings(),
      (prev) => applyPairingToList(prev, pairing),
    );
  }
  void queryClient.invalidateQueries({ queryKey: queryKeys.devices.pairings() });
  if (!pairing || pairing.status === "approved" || pairing.status === "claimed") {
    void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
    void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
  }
}

function issueMatchesListParams(
  issue: Issue,
  params: ListIssuesParams | undefined,
): boolean {
  if (!params) return true;
  if (params.projectId && issue.projectId !== params.projectId) return false;
  if (params.captainId && issue.captainId !== params.captainId) return false;
  if (params.parentIssueId && issue.parentIssueId !== params.parentIssueId) {
    return false;
  }
  if (params.rootOnly && issue.parentIssueId) return false;
  if (params.status) {
    if (params.status === "open") {
      if (issue.status === "done" || issue.status === "cancelled") {
        return false;
      }
    } else if (issue.status !== params.status) {
      return false;
    }
  }
  if (params.threadId) {
    const linked =
      issue.assignedThreadId === params.threadId ||
      (issue.links ?? []).some((link) => link.threadId === params.threadId);
    if (!linked) return false;
  }
  if (params.q) {
    const needle = params.q.trim().toLowerCase();
    if (needle) {
      const hay = `${issue.code} ${issue.title} ${issue.description ?? ""}`.toLowerCase();
      if (!hay.includes(needle)) return false;
    }
  }
  return true;
}

/**
 * The thread's live sandbox after a cloud_sandbox.updated (TON-209). A thread has one live
 * sandbox at a time, so a live sandbox always wins (a new one after an idle kill whose end we
 * missed included). An ended one clears only itself; an older sandbox never replaces a newer one.
 */
export function nextThreadSandbox(prev: CloudSandbox | null | undefined, sb: CloudSandbox): CloudSandbox | null | undefined {
  const ended = sb.state === "killed" || sb.state === "failed";
  if (prev && prev.id !== sb.id) {
    if (ended) return prev;
    const older = Date.parse(sb.requestedAt) < Date.parse(prev.requestedAt);
    const prevLive = prev.state !== "killed" && prev.state !== "failed";
    if (older && prevLive) return prev;
    return sb;
  }
  return ended ? null : sb;
}

export function applyWorkspaceEventToQueryClient(
  queryClient: QueryClient,
  event: WorkspaceEvent,
): void {
  switch (event.type) {
    case "job.started":
    case "job.progress":
    case "job.completed":
    case "job.failed": {
      const job = event.job;
      if (job) {
        queryClient.setQueryData<BackgroundJob[]>(queryKeys.jobs.all, (prev) => {
          const list = Array.isArray(prev) ? prev : [];
          const idx = list.findIndex((item) => item.id === job.id);
          if (idx === -1) return [job, ...list];
          const copy = [...list];
          copy[idx] = { ...copy[idx], ...job };
          return copy;
        });
      }
      if (event.type === "job.completed" || event.type === "job.failed") {
        // A harness install changes target capabilities.
        void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      }
      break;
    }

    case "thread.created": {
      // A side thread (TON-163) lives in its parent's side panel, never in thread lists.
      if (event.thread.parentThreadId) {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.sideThreads(event.thread.parentThreadId),
        });
        break;
      }
      queryClient.setQueriesData<Thread[]>(
        { queryKey: ["threads", "list"] },
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          if (prev.some((t) => t.id === event.thread.id)) return prev;
          return [event.thread, ...prev];
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      break;
    }

    case "thread.updated": {
      if (event.thread) {
        const patch = event.thread;
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(event.threadId),
          (prev) => {
            if (!prev) return prev;
            return {
              ...prev,
              thread: {
                ...prev.thread,
                ...patch,
              },
            };
          },
        );
        queryClient.setQueriesData<Thread[]>(
          { queryKey: ["threads", "list"] },
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            return prev.map((item) =>
              item.id === event.threadId ? { ...item, ...patch } : item,
            );
          },
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      if (event.thread?.captainKind === "workstream" || event.thread?.isCaptain) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      }
      invalidateFlowsShowing(queryClient, { threadId: event.threadId, threadStatus: event.thread?.status });
      break;
    }

    case "thread.queue": {
      // A workstream's queued member messages (TON-228): the whole list, patched in place.
      const queuedMessages = event.queue ?? [];
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(event.threadId),
        (prev) => (prev ? { ...prev, queuedMessages } : prev),
      );
      break;
    }

    case "turn.reaction": {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.reactions.turn(event.threadId, event.turnId),
      });
      break;
    }

    case "thread.checkout": {
      // Live clone / prepare progress: patch the thread in place (no refetch per percent).
      const checkoutStatus = event.checkout;
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(event.threadId),
        (prev) =>
          prev ? { ...prev, thread: { ...prev.thread, checkoutStatus } } : prev,
      );
      queryClient.setQueriesData<Thread[]>(
        { queryKey: ["threads", "list"] },
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          return prev.map((item) =>
            item.id === event.threadId ? { ...item, checkoutStatus } : item,
          );
        },
      );
      break;
    }

    case "thread.deleted": {
      queryClient.removeQueries({
        queryKey: queryKeys.threads.detail(event.threadId),
      });
      queryClient.setQueriesData<Thread[]>(
        { queryKey: ["threads", "list"] },
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          return prev.filter((item) => item.id !== event.threadId);
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      break;
    }

    case "target.status": {
      queryClient.setQueryData<ExecutionTarget[]>(
        queryKeys.targets.all,
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          return prev.map((target) =>
            target.id === event.targetId
              ? { ...target, ...event.target, status: event.status }
              : target,
          );
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "node.status": {
      queryClient.setQueryData<NodeInfo[]>(queryKeys.nodes.all, (prev) => {
        if (!Array.isArray(prev)) return prev;
        return prev.map((node) =>
          node.id === event.nodeId
            ? { ...node, ...event.node, status: event.status }
            : node,
        );
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
      // Paired devices report online/offline through their node.
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "quota.updated": {
      if (event.quota) {
        const updated = event.quota;
        queryClient.setQueryData<QuotaStatus[]>(
          queryKeys.quotas.all,
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            const idx = prev.findIndex(
              (item) =>
                item.targetId === updated.targetId &&
                item.provider === updated.provider,
            );
            if (idx === -1) {
              return [...prev, updated];
            }
            const copy = [...prev];
            copy[idx] = updated;
            return copy;
          },
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "git.changed": {
      // A checkout moved underneath us (agent ran `git checkout -b`, `git worktree add`, ...).
      // Git data on this target is cheap to refetch and only re-runs for mounted queries.
      void queryClient.invalidateQueries({
        predicate: (query) => {
          const key = query.queryKey;
          return (
            key[0] === "targets" &&
            key[1] === event.targetId &&
            (key[2] === "branches" ||
              key[2] === "worktrees" ||
              key[2] === "head" ||
              key[2] === "git")
          );
        },
      });
      for (const threadId of event.threadIds ?? []) {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.git(threadId),
        });
      }
      break;
    }

    case "projects.updated": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "connectors.updated": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
      // The server also sends this when a QR setup session finishes: re-read open sessions so
      // the dialog flips at once instead of on its next poll.
      void queryClient.invalidateQueries({ queryKey: queryKeys.larkRegistration.all });
      break;
    }

    case "connector.account_linked":
    case "connector.account_unlinked": {
      void queryClient.invalidateQueries({ queryKey: ["connectors", "linked-accounts"] });
      void queryClient.invalidateQueries({ queryKey: ["connectors", "identities"] });
      break;
    }

    case "browser.tabs": {
      // The desktop host pushes its whole tab list; mirror it into the status query.
      const online = event.status !== "offline";
      const prev = queryClient.getQueryData<BrowserHostStatus>(
        queryKeys.browser.status(),
      );
      queryClient.setQueryData<BrowserHostStatus>(queryKeys.browser.status(), {
        connected: online,
        host: online ? prev?.host : undefined,
        tabs: event.tabs ?? [],
      });
      if (online && !prev?.host) {
        // A host just came online: fetch its info.
        void queryClient.invalidateQueries({
          queryKey: queryKeys.browser.status(),
        });
      }
      break;
    }

    case "providers.updated": {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "machine.updated": {
      if (event.machine) {
        const knownTarget =
          !event.machine.targetId ||
          (queryClient.getQueryData<ExecutionTarget[]>(queryKeys.targets.all) ?? []).some(
            (t) => t.id === event.machine?.targetId,
          );
        writeMachineToCache(queryClient, event.machine);
        // A new machine brings its execution target with it.
        if (!knownTarget) {
          void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
        }
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.lists() });
        void queryClient.invalidateQueries({
          queryKey: queryKeys.machines.detail(event.machineId),
        });
      }
      // The status timeline on the detail view.
      void queryClient.invalidateQueries({
        queryKey: ["machines", "events", event.machineId],
      });
      break;
    }

    case "machine.deleted": {
      removeMachineFromCache(queryClient, event.machineId);
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      break;
    }

    case "prebuild.updated": {
      if (event.prebuild) {
        writePrebuildToCache(queryClient, event.prebuild);
      } else {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.environments.prebuilds(event.environmentId),
        });
        void queryClient.invalidateQueries({
          queryKey: ["environments", "project"],
        });
      }
      break;
    }

    case "device.pairing": {
      applyPairingEvent(queryClient, event.pairing);
      break;
    }

    case "billing.updated": {
      // Metering tick, top-up or plan change: account, ledger and usage all move.
      void queryClient.invalidateQueries({ queryKey: queryKeys.billing.all });
      break;
    }

    case "issue.created": {
      if (event.issue) {
        const created = event.issue;
        for (const [key] of queryClient.getQueriesData<Issue[]>({
          queryKey: ["issues", "list"],
        })) {
          const params = key[2] as ListIssuesParams | undefined;
          if (!issueMatchesListParams(created, params)) continue;
          queryClient.setQueryData<Issue[]>(key, (prev) => {
            if (!Array.isArray(prev)) return prev;
            if (prev.some((item) => item.id === created.id)) return prev;
            return [created, ...prev];
          });
        }
        if (created.parentIssueId) {
          queryClient.setQueriesData<IssueDetail>(
            { queryKey: ["issues", "detail"] },
            (prev) => {
              if (!prev || prev.issue.id !== created.parentIssueId) return prev;
              if (prev.subIssues.some((sub) => sub.id === created.id)) {
                return prev;
              }
              return {
                ...prev,
                subIssues: [...prev.subIssues, created],
              };
            },
          );
        }
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      break;
    }

    case "issue.updated": {
      if (event.issue) {
        const updated = event.issue;
        const targetId = event.issueId ?? updated.id;
        queryClient.setQueriesData<Issue[]>(
          { queryKey: ["issues", "list"] },
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            return prev.map((item) =>
              item.id === targetId ? { ...item, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : item,
            );
          },
        );
        queryClient.setQueriesData<IssueDetail>(
          { queryKey: ["issues", "detail"] },
          (prev) => {
            if (!prev) return prev;
            const matchesMain =
              prev.issue.id === targetId ||
              Boolean(updated.code && prev.issue.code === updated.code);
            const hasSub = prev.subIssues.some((sub) => sub.id === targetId);
            if (!matchesMain && !hasSub) return prev;
            return {
              ...prev,
              issue: matchesMain ? { ...prev.issue, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : prev.issue,
              subIssues: hasSub
                ? prev.subIssues.map((sub) =>
                    sub.id === targetId ? { ...sub, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : sub,
                  )
                : prev.subIssues,
            };
          },
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      invalidateFlowsShowing(queryClient, { issueId: event.issueId ?? event.issue?.id });
      break;
    }

    case "issue.deleted": {
      const targetId = event.issueId ?? event.issue?.id;
      const targetCode = event.issue?.code;
      if (targetId) {
        queryClient.removeQueries({
          queryKey: queryKeys.issues.detail(targetId),
        });
      }
      if (targetCode) {
        queryClient.removeQueries({
          queryKey: queryKeys.issues.detail(targetCode),
        });
      }
      if (targetId || targetCode) {
        for (const [key, data] of queryClient.getQueriesData<IssueDetail>({
          queryKey: ["issues", "detail"],
        })) {
          if (!data) continue;
          if (
            (targetId && data.issue.id === targetId) ||
            (targetCode && data.issue.code === targetCode)
          ) {
            queryClient.removeQueries({ queryKey: key, exact: true });
          } else if (
            targetId &&
            data.subIssues.some((sub) => sub.id === targetId)
          ) {
            queryClient.setQueryData<IssueDetail>(key, (prev) =>
              prev
                ? {
                    ...prev,
                    subIssues: prev.subIssues.filter(
                      (sub) => sub.id !== targetId,
                    ),
                  }
                : prev,
            );
          }
        }
        queryClient.setQueriesData<Issue[]>(
          { queryKey: ["issues", "list"] },
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            return prev.filter(
              (item) =>
                (!targetId || item.id !== targetId) &&
                (!targetCode || item.code !== targetCode),
            );
          },
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      break;
    }

    case "flow.created":
    case "flow.updated": {
      if (event.flow) {
        const flow = event.flow;
        for (const [key] of queryClient.getQueriesData<Flow[]>({ queryKey: ["flows", "list"] })) {
          const params = key[2] as ListFlowsParams | undefined;
          queryClient.setQueryData<Flow[]>(key, (prev) => {
            if (!Array.isArray(prev)) return prev;
            const matches = flowMatchesListParams(flow, params);
            const idx = prev.findIndex((item) => item.id === flow.id);
            if (idx === -1) return matches ? [flow, ...prev] : prev;
            if (!matches) return prev.filter((item) => item.id !== flow.id);
            const copy = [...prev];
            copy[idx] = flow;
            return copy;
          });
        }
        queryClient.setQueriesData<FlowDetail>({ queryKey: ["flows", "detail"] }, (prev) =>
          prev && prev.flow.id === flow.id ? { ...prev, flow } : prev,
        );
      }
      // Details carry the event timeline, which the event does not include.
      void queryClient.invalidateQueries({ queryKey: ["flows", "detail"] });
      if (!event.flow) void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
      break;
    }

    case "automation.created":
    case "automation.updated":
    case "automation.deleted":
    case "automation.run": {
      // Lists carry usage and the last run, details the run history: refetch both.
      void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all });
      break;
    }

    case "wakeup.changed": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.wakeups.all });
      break;
    }

    case "drive.updated": {
      if (event.threadId) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(event.threadId) });
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.drive.all });
      }
      break;
    }

    case "memory.updated": {
      if (event.threadId) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.memory.captain(event.threadId) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(event.threadId) });
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.memory.all });
      }
      break;
    }

    case "flow.deleted": {
      const id = event.flowId ?? event.flow?.id;
      if (id) {
        queryClient.setQueriesData<Flow[]>({ queryKey: ["flows", "list"] }, (prev) =>
          Array.isArray(prev) ? prev.filter((item) => item.id !== id) : prev,
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
      break;
    }

    case "cloud_sandbox.updated": {
      // Patch the row everywhere it is cached (lists, detail, the thread's live sandbox), then
      // refetch lists (filters by state) and the config (running count). Details refetch for
      // the new timeline rows the event does not carry.
      const sb = event.sandbox;
      if (sb) {
        queryClient.setQueriesData<CloudSandboxPage>({ queryKey: ["cloud", "sandboxes"] }, (prev) =>
          prev && Array.isArray(prev.sandboxes)
            ? { ...prev, sandboxes: prev.sandboxes.map((item) => (item.id === sb.id ? sb : item)) }
            : prev,
        );
        queryClient.setQueryData<CloudSandboxDetail>(queryKeys.cloud.detail(sb.id), (prev) =>
          prev ? { ...prev, sandbox: sb } : prev,
        );
        if (sb.threadId) {
          // The thread's live sandbox follows the newest one (a new sandbox after an idle kill
          // replaces the ended one without a reload, TON-209). A late event about an older
          // sandbox never overwrites a newer one; its end clears only itself.
          queryClient.setQueryData<CloudSandbox | null>(queryKeys.cloud.thread(sb.threadId), (prev) =>
            nextThreadSandbox(prev, sb),
          );
          queryClient.setQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage(sb.threadId), (prev) => {
            if (!prev) return prev;
            const latest = prev.latest;
            if (latest && latest.id !== sb.id && Date.parse(sb.requestedAt) < Date.parse(latest.requestedAt)) return prev;
            return { ...prev, latest: sb };
          });
          void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadUsage(sb.threadId) });
        }
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(sb.id) });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.lists() });
      void queryClient.invalidateQueries({ queryKey: ["cloud", "admin-sandboxes"] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
      break;
    }

    case "cloud_service.updated": {
      const svc = event.cloudService;
      if (svc) {
        queryClient.setQueryData<CloudAdminOverview>(queryKeys.cloud.admin(), (prev) =>
          prev
            ? {
                ...prev,
                providers: prev.providers.map((p) => ({
                  ...p,
                  services: p.services.map((item) => (item.id === svc.id ? svc : item)),
                })),
              }
            : prev,
        );
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.admin() });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
      break;
    }

    case "cloud_snapshot.updated": {
      // Snapshots are shared by every project on the repo: patch each project's list.
      const snap = event.cloudSnapshot;
      for (const projectId of event.projectIds ?? []) {
        queryClient.setQueryData<CloudProjectSnapshots>(queryKeys.cloud.snapshots(projectId), (prev) => {
          if (!prev || !snap) return prev;
          const rest = prev.snapshots.filter((item) => item.id !== snap.id);
          if (event.deleted) return { ...prev, snapshots: rest };
          const idx = prev.snapshots.findIndex((item) => item.id === snap.id);
          const snapshots =
            idx >= 0 ? prev.snapshots.map((item) => (item.id === snap.id ? snap : item)) : [...rest, snap];
          snapshots.sort((a, b) => Number(b.isDefaultBranch) - Number(a.isDefaultBranch) || a.branch.localeCompare(b.branch));
          return { ...prev, snapshots };
        });
        if (snap) void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.snapshotLog(projectId, snap.id) });
      }
      break;
    }

    case "outcome.created":
    case "outcome.updated":
    case "outcome.deleted": {
      // Patch the cards in place (no flash), then refetch: lists filter by status and starter,
      // and details carry readings and the event timeline the event does not include.
      const outcome = event.outcome;
      if (outcome && event.type !== "outcome.deleted") {
        queryClient.setQueriesData<Outcome[]>({ queryKey: ["outcomes", "list"] }, (prev) =>
          Array.isArray(prev) ? prev.map((item) => (item.id === outcome.id ? outcome : item)) : prev,
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all });
      break;
    }
  }
}

function flowMatchesListParams(flow: Flow, params: ListFlowsParams | undefined): boolean {
  if (!params) return true;
  if (params.captainId && params.captainId !== flow.captainId) return false;
  switch (params.state) {
    case undefined:
    case "all":
      break;
    case "finished":
      if (flow.state === "active") return false;
      break;
    default:
      if (flow.state !== params.state) return false;
  }
  if (params.threadId && !flow.steps.some((st) => st.thread?.id === params.threadId)) return false;
  return true;
}

/**
 * A linked thread or issue moved: refetch the cached flows that show it, so derived step status
 * (crew running → idle, issue → in review) follows without a dedicated flow event. A thread shows
 * on a step as its crew thread or as its issue's assignee. Skips the refetch when the cached step
 * already shows the same thread status (streaming deltas).
 */
function invalidateFlowsShowing(
  queryClient: QueryClient,
  ref: { threadId?: string; threadStatus?: string; issueId?: string; issueStatus?: string },
): void {
  let stale = false;
  const check = (flow: Flow) => {
    for (const st of flow.steps) {
      if (ref.threadId) {
        for (const th of [st.thread, st.issue?.assignee]) {
          if (th?.id === ref.threadId && (!ref.threadStatus || th.status !== ref.threadStatus)) stale = true;
        }
      }
      if (ref.issueId && st.issue?.id === ref.issueId) {
        if (!ref.issueStatus || st.issue.status !== ref.issueStatus) stale = true;
      }
    }
  };
  for (const [, data] of queryClient.getQueriesData<Flow[]>({ queryKey: ["flows", "list"] })) {
    if (Array.isArray(data)) data.forEach(check);
  }
  for (const [, data] of queryClient.getQueriesData<FlowDetail>({ queryKey: ["flows", "detail"] })) {
    if (data?.flow) check(data.flow);
  }
  if (stale) void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
}
