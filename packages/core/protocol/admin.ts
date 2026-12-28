/** /admin observability — mirrors server/internal/telemetry + api handlers_admin.go. */
import type { MachineDisplayStatus, MachineMetricSample } from "./machines";

export interface TelemetryEvent {
  id: string;
  type: string;
  source: string;
  time: string;
  workspaceId?: string;
  machineId?: string;
  instanceId?: string;
  threadId?: string;
  turnId?: string;
  traceId?: string;
  severity?: "info" | "warn" | "error";
  data?: Record<string, unknown>;
}

export interface TraceSpan {
  traceId: string;
  spanId: string;
  parentSpanId?: string;
  name: string;
  kind?: string;
  start: string;
  end: string;
  status: "ok" | "error";
  statusMessage?: string;
  threadId?: string;
  turnId?: string;
  machineId?: string;
  attrs?: Record<string, unknown>;
}

export interface GatewayRequestLog {
  id: string;
  time: string;
  workspaceId: string;
  principalKind: string;
  apiKeyId?: string;
  threadId?: string;
  turnId?: string;
  route: string;
  endpoint: string;
  model: string;
  status: number;
  stream: boolean;
  latencyMs: number;
  ttfbMs: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  costMicros: number;
  error?: string;
}

export interface AuditLogEntry {
  id: number;
  time: string;
  workspaceId: string;
  actorKind: string;
  actorId: string;
  action: string;
  resource: string;
  outcome: "allowed" | "denied" | "error";
  detail?: Record<string, unknown>;
}

export interface Percentiles {
  p50: number;
  p95: number;
  p99: number;
  count: number;
}

/** GET /api/admin/overview?range=24h */
export interface AdminOverview {
  range: string;
  machines: {
    total: number;
    byStatus: Partial<Record<MachineDisplayStatus, number>>;
    awakeMemoryGb: number;
    memoryCapGb: number;
  };
  runs: {
    total: number;
    completed: number;
    failed: number;
    cancelled: number;
    successRate: number;
    durationMs: Percentiles;
  };
  coldStartMs: Percentiles;
  wakeMs: Percentiles;
  checkpoint: {
    count: number;
    failed: number;
    restoreSuccessRate: number;
    avgSizeBytes: number;
  };
  prebuild: { hitRate: number; ready: number; failed: number };
  gateway: {
    requests: number;
    errorRate: number;
    latencyMs: Percentiles;
    costMicros: number;
  };
  billing: { machineMinutes: number; machineMicros: number; modelMicros: number };
  errors: TelemetryEvent[];
  /** Time series for sparklines: per-hour (range ≤ 48h) or per-day buckets. */
  series: Array<{
    t: string;
    runs: number;
    failures: number;
    awakeMachines: number;
    gatewayRequests: number;
    costMicros: number;
  }>;
}

/** GET /api/admin/runs (executions). */
export interface AdminRun {
  turnId: string;
  threadId: string;
  threadTitle: string;
  machineId?: string;
  targetKind: string;
  harness: string;
  model: string;
  status: string;
  startedAt: string;
  durationMs?: number;
  wakeMs?: number;
  costMicros?: number;
  traceId?: string;
  errorCode?: string;
}

/** GET /api/admin/runs/{turnId}/trace */
export interface AdminTrace {
  traceId: string;
  turnId: string;
  spans: TraceSpan[];
  events: TelemetryEvent[];
}

/** GET /api/admin/stability?range=7d */
export interface AdminStability {
  range: string;
  machineErrors: Array<{ machineId: string; name: string; errors: number; lastError?: string }>;
  failureCodes: Array<{ code: string; count: number }>;
  lifecycle: Array<{ type: string; count: number; failed: number; p95Ms: number }>;
  oomKills: number;
  daemonDisconnects: number;
  reconcilerRepairs: number;
  series: Array<{ t: string; errors: number; wakes: number; sleeps: number; oom: number }>;
}

export interface MachineMetricsSeries {
  machineId: string;
  samples: MachineMetricSample[];
}

export type AdminUsageRange = "24h" | "7d" | "30d" | "all";
export type AdminUsageScope = "workspace" | "all";

export interface AdminUsageTotals {
  activeUsers: number;
  totalUsers: number;
  activeWorkspaces: number;
  totalWorkspaces: number;
  turns: number;
  completedTurns: number;
  failedTurns: number;
  successRate: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  totalTokens: number;
  modelSpendUsd: number;
  runningSandboxes: number;
  pausedSandboxes: number;
  liveMemoryMb: number;
  cloudMinutes: number;
  cloudCostUsd: number;
}

export interface AdminUsageDay {
  day: string;
  turns: number;
  failedTurns: number;
  tokens: number;
  modelSpendUsd: number;
  cloudMinutes: number;
  intensity: number;
}

export interface AdminUsagePerson {
  userId: string;
  name: string;
  avatarUrl?: string;
  workspaceName?: string;
  turns: number;
  failedTurns: number;
  tokens: number;
  modelSpendUsd: number;
  cloudMinutes: number;
  runningSandboxes: number;
  pausedSandboxes: number;
  lastActiveAt?: string;
}

export interface AdminUsageBreakdown {
  key: string;
  label: string;
  turns: number;
  sessions: number;
  tokens: number;
  spendUsd: number;
}

export interface AdminUsageError {
  code: string;
  count: number;
  lastSeenAt: string;
}

/** GET /api/admin/usage-overview?range=24h|7d|30d|all&scope=workspace|all&tz=<IANA> */
export interface AdminUsageOverview {
  range: AdminUsageRange;
  scope: AdminUsageScope;
  timeZone: string;
  from?: string;
  to: string;
  totals: AdminUsageTotals;
  daily: AdminUsageDay[];
  people: AdminUsagePerson[];
  totalPeople: number;
  byModel: AdminUsageBreakdown[];
  byHarness: AdminUsageBreakdown[];
  errors: AdminUsageError[];
}
