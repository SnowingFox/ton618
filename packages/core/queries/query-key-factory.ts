import type {
  AdminEventsQuery,
  AdminRange,
  AdminRunsQuery,
  AdminUsageOverviewQuery,
  AuditLogQuery,
  BillingUsageQuery,
  GatewayRequestsQuery,
  ListThreadsParams,
  MachineMetricsRange,
  UsageSummaryQuery,
} from "../api/client";
import type { ListAutomationsParams } from "../protocol/automations";
import type {
  ListAdminCloudSandboxesParams,
  ListCloudSandboxesParams,
} from "../protocol/cloud";
import type { DriveListParams } from "../protocol/drive";
import type { UsageQuery } from "../protocol/fleet";
import type { ListFlowsParams } from "../protocol/flows";
import type { IssuePanelQuery, ListIssuesParams } from "../protocol/issues";
import type { ListOutcomesParams } from "../protocol/outcomes";

export const queryKeys = {
  health: () => ["health"] as const,
  bootstrap: () => ["bootstrap"] as const,
  nodes: {
    all: ["nodes"] as const,
  },
  targets: {
    all: ["targets"] as const,
    files: (id: string, cwd: string, query?: string, limit?: number, threadId?: string) =>
      ["targets", id, "files", cwd, query ?? "", limit ?? 0, threadId ?? ""] as const,
    file: (id: string, cwd: string, filePath: string, threadId?: string) =>
      ["targets", id, "file", cwd, filePath, threadId ?? ""] as const,
    skills: (id: string, cwd?: string, harness?: string) =>
      ["targets", id, "skills", cwd ?? "", harness ?? ""] as const,
    git: (id: string, cwd: string, threadId?: string) => ["targets", id, "git", cwd, ...(threadId ? [threadId] : [])] as const,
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
  /** Apart from `targets`: reading it asks the computer, so news about computers must not repeat it. */
  targetCheck: (id: string) => ["targetCheck", id] as const,
  /** Apart from `projects`: reading it asks the Git host, so project events must not repeat it. */
  projectFolderCheck: (targetId: string, folders: readonly string[]) => ["projectFolderCheck", targetId, ...folders] as const,
  projectGitAddress: (id: string, saved: string) => ["projectGitAddress", id, saved] as const,
  /** With everything that decides what would be sent: another folder, device or address is another question. */
  projectLocalWork: (id: string, ...source: string[]) => ["projectLocalWork", id, ...source] as const,
  projects: {
    all: ["projects"] as const,
    members: ["projects", "members"] as const,
    detail: (id: string) => ["projects", "detail", id] as const,
    deletion: (id: string) => ["projects", "deletion", id] as const,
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
    /** Per-status-group counts of a panel query (TON-338). */
    counts: (query: IssuePanelQuery) => ["issues", "counts", query] as const,
    /** The panel Issues tab: group counts + first rows (kept out of ["issues","list"]: not an array). */
    groups: (query: IssuePanelQuery) => ["issues", "groups", query] as const,
    /** The panel Issues tab without grouping: one server-paged list. */
    flat: (query: IssuePanelQuery) => ["issues", "flat", query] as const,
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
  outcomes: {
    all: ["outcomes"] as const,
    list: (params?: ListOutcomesParams) => ["outcomes", "list", params ?? {}] as const,
    detail: (idOrCode: string) => ["outcomes", "detail", idOrCode] as const,
    request: (idOrCode: string, requestId: string) => ["outcomes", "request", idOrCode, requestId] as const,
  },
  /** Apart from `threads`: the code is no thread id, and only the id is kept under it. */
  threadAddress: (code: string) => ["threadAddress", code] as const,
  threads: {
    all: ["threads"] as const,
    list: (params?: ListThreadsParams) =>
      ["threads", "list", params ?? {}] as const,
    detail: (id: string) => ["threads", "detail", id] as const,
    context: (id: string) => ["threads", "context", id] as const,
    git: (id: string) => ["threads", "git", id] as const,
    output: (id: string, blockId: string) => ["threads", "output", id, blockId] as const,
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
    computers: ["modelConnections", "computers"] as const,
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
        q.tz ?? "",
      ] as const,
  },
  workstreams: {
    all: ["workstreams"] as const,
    detail: (id: string) => ["workstreams", id] as const,
  },
  captains: {
    all: ["captains"] as const,
    connectors: ["captains", "connectors"] as const,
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
    memory: () => ["cloud", "memory"] as const,
    /** What a person is asked before a sandbox ends, for each place that asks. */
    endQuestion: (id: string, place: string) => ["cloud", "end-question", id, place] as const,
    /** What the server last hid of a sandbox (SandboxHidden). */
    hidden: (id: string) => ["cloud", "hidden", id] as const,
    /** When the usage by thread was read again because the sandbox's thread is hidden. */
    usageChecked: (id: string) => ["cloud", "usage-checked", id] as const,
    /** A deletion that was refused for work in a shared sandbox. */
    sharedWork: () => ["cloud", "shared-work"] as const,
    sandboxUsage: (query: { from?: string; to?: string; tz?: string }) => ["cloud", "sandbox-usage", query] as const,
    threadUsage: (threadId: string) => ["cloud", "thread-usage", threadId] as const,
    threadChanges: (threadId: string) => ["cloud", "thread-changes", threadId] as const,
    snapshots: (projectId: string) => ["cloud", "snapshots", projectId] as const,
    snapshotLog: (projectId: string, snapshotId: string) => ["cloud", "snapshot-log", projectId, snapshotId] as const,
    admin: () => ["cloud", "admin"] as const,
    adminSandboxes: (params?: ListAdminCloudSandboxesParams) => ["cloud", "admin-sandboxes", params ?? {}] as const,
    kept: () => ["cloud", "kept"] as const,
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
    setupKeys: () => ["devices", "setup-key"] as const,
    setupKey: (id: string) => ["devices", "setup-key", id] as const,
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
    limits: () => ["billing", "limits"] as const,
    caps: () => ["billing", "caps"] as const,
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
    enterpriseRequests: () => ["admin", "enterprise-requests"] as const,
    usageOverview: (q: AdminUsageOverviewQuery) =>
      ["admin", "usage-overview", q.range ?? "30d", q.scope ?? "workspace", q.tz ?? ""] as const,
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
    turnHold: () => ["admin", "turn-hold"] as const,
  },
  bots: {
    card: (botId: string) => ["bots", botId, "card"] as const,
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
