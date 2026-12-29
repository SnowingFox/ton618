// ---------------------------------------------------------------------------
// Cloud sandboxes (TON-201/203). Mirrors server/internal/protocol/cloud.go.
// Contract: docs/cloud/CONTRACT.md.
//
// A cloud sandbox is disposable compute for one thread (kind "thread") or one project's
// environment prebuild (kind "prebuild"). Records are history: they are never deleted.
// ---------------------------------------------------------------------------

import type { CloudRunning } from "./cloud-memory";
import type { CloudSharedThreads } from "./cloud-shared-threads";

/** Lifecycle state (design §4.2). `killed` and `failed` are terminal. */
export type CloudSandboxState =
  | "requested"
  | "creating"
  | "running"
  | "pausing"
  | "paused"
  | "resuming"
  | "killing"
  | "killed"
  | "failed";

/**
 * Wire grouping of states: starting = requested|creating|resuming, paused = pausing|paused,
 * ended = killing|killed. The UI splits running by `busy`. "unavailable" is a live
 * sandbox whose service is down right now (never shown as failed; `serviceProblem` says why).
 */
export type CloudSandboxDisplay = "starting" | "running" | "paused" | "ended" | "failed" | "unavailable";

/** List filter values: display groups, plus "live" (every non-terminal state). */
export type CloudSandboxStateFilter = CloudSandboxState | CloudSandboxDisplay | "working" | "live";

export type CloudSandboxKind = "thread" | "prebuild" | "test";

/** Why a sandbox ended (`endReason`). */
export type CloudSandboxEndReason =
  | "request"
  | "retention"
  | "idle"
  | "max_run"
  | "thread_deleted"
  | "moved"
  | "replaced"
  | "template_outdated"
  | "lost"
  | "orphan"
  | "create_failed"
  | "out_of_credits"
  | "limit_reached"
  | "provider_unavailable"
  | "admin"
  | "provider_error"
  | "prebuild_done"
  | "broken_snapshot";

/** Lifecycle event types (design §4.4). */
export type CloudSandboxEventType =
  | "requested"
  | "disk_copied"
  | "copy_failed"
  | "admission_refused"
  | "creating"
  | "created"
  | "create_failed"
  | "agent_connected"
  | "agent_disconnected"
  | "updated"
  | "pausing"
  | "paused"
  | "pause_refused"
  | "resuming"
  | "resumed"
  | "killing"
  | "killed"
  | "turn_started"
  | "turn_ended"
  | "extended"
  | "setup_started"
  | "setup_finished"
  | "snapshot_saved"
  | "snapshot_failed"
  | "snapshot_expired"
  /** One service refused or failed a create; the next one was tried (data: error, retryable). */
  | "create_attempt_failed"
  /** The service the sandbox lives on went down / came back. */
  | "service_unavailable"
  | "service_available"
  /** Interactive Shell / Desktop audit events (TON-224 / TON-225). */
  | "shell_opened"
  | "shell_closed"
  /** Somebody joined a shell that another person opened (data: pid, opened_by, opened_by_name). */
  | "shell_joined"
  | "desktop_opened"
  | "desktop_closed";

export type CloudActorKind = "user" | "system" | "policy" | "provider" | "turn";

/** One rung of the deployment's size ladder (TON618_CLOUD_SIZES). */
export interface CloudSize {
  id: string;
  label: string;
  vcpu: number;
  memoryMb: number;
  diskMb: number;
  template?: string;
  /** Running estimate at the deployment's rates (micro-USD per hour); absent = no rates set. */
  ratePerHourMicros?: number;
}

export type CloudIsolation = "microvm" | "gvisor" | "container" | "none";

export interface CloudProviderInfo {
  /** "e2b" | "fake" */
  id: string;
  /** "E2B" | "Local test sandbox" */
  label: string;
  available: boolean;
  /** Why it is unavailable ("E2B endpoint unreachable", "API key rejected", "Public URL not set"). */
  problem?: string;
  isolation: CloudIsolation;
  pause: boolean;
  /** It says that no timer of its own deletes a paused sandbox. One that can pause but does not say so gets none. */
  keepsPaused?: boolean;
  memoryPause: boolean;
  snapshots: boolean;
  memorySnapshot: boolean;
  metrics: boolean;
  logs: boolean;
  /** A project can bring its own base image. */
  images?: boolean;
  /** Interactive PTY terminal via envd (gates the Shell tab, TON-224). */
  pty?: boolean;
  /** On-demand graphical desktop stack (XFCE + VNC/websockify; gates the Desktop tab, TON-225). */
  desktop?: boolean;
  /** HTTP/WebSocket port routing (<port>-<id>.<domain> or E2b-Sandbox-Port, TON-223/225). */
  ports?: boolean;
  /** WebSocket VNC port inside the sandbox when `desktop` is true (default 6080). */
  desktopPort?: number;
  /** Base template alias/id when known. */
  template?: string;
  /** Base template OS slug when reported (e.g. "ubuntu-24.04"). */
  os?: string;
}

/** POST /api/cloud/sandboxes/{id}/desktop/start (TON-225). */
export interface CloudDesktopSession {
  ready: boolean;
  port: number;
  wsPath: string;
  display?: string;
  width?: number;
  height?: number;
  viewOnly: boolean;
}

// ---------------------------------------------------------------------------
// Providers and services (owner, 2026-12-18): a provider is a type ("e2b"); a service is one
// configured endpoint of it. Creates try services in priority order and fail over. Services are
// operator-only (admin); members see only provider label + service name.
// ---------------------------------------------------------------------------

export type CloudServiceHealth = "healthy" | "unhealthy" | "unknown" | "disabled" | "misconfigured";

/** Endpoint config of an e2b service (same meaning as the official E2B SDK variables). */
export interface CloudServiceE2BConfig {
  /** Default https://api.<domain>. */
  apiUrl?: string;
  /** One endpoint for all sandbox traffic, routed by E2b-Sandbox-Id / E2b-Sandbox-Port headers. */
  sandboxUrl?: string;
  /** Default e2b.app; <port>-<id>.<domain> hosts when sandboxUrl is unset. */
  domain?: string;
  /** "auto" (detect) | "true" | "false" (filesystem-only endpoint). */
  memorySnapshots?: "auto" | "true" | "false";
  /** Extra PEM CA bundle (public). */
  caPem?: string;
  /** Base template override for this service. */
  template?: string;
  /** "auto" (detect from template metadata/alias) | "true" | "false" (TON-223/225). */
  desktop?: "auto" | "true" | "false";
  /** VNC WebSocket port inside sandboxes (default 6080). */
  desktopPort?: number;
}

/** Endpoint of a service that speaks the open provider protocol (docs/cloud/PROVIDER-PROTOCOL.md). */
export interface CloudServiceOpenConfig {
  /** The address up to /v1, without it. */
  url: string;
  /** Base image of new sandboxes; absent = the provider's own. */
  image?: string;
}

/** One configured provider endpoint (operator-only). */
export interface CloudService {
  /** svc_… */
  id: string;
  /** Admin label ("default", "us-east"). */
  name: string;
  /** Provider type: "e2b" | "open" | "agent37" | "fake". */
  provider: string;
  /** "E2B" */
  providerLabel: string;
  enabled: boolean;
  /** Lower is tried first. */
  priority: number;
  /** Cap on live sandboxes across all workspaces (0 = none). */
  maxRunning: number;
  /** "db" (added in admin) | "env" (seeded from E2B_* env; endpoint and key read-only). */
  source: "db" | "env";
  e2b?: CloudServiceE2BConfig;
  open?: CloudServiceOpenConfig;
  /** The key is write-only: only whether it is set and a 4-char hint ("…3f9a"). */
  apiKeySet: boolean;
  apiKeyHint?: string;
  /** Size ladder override (empty = deployment ladder). */
  sizes?: CloudSize[];
  capabilities?: CloudProviderInfo;
  health: CloudServiceHealth;
  healthError?: string;
  lastCheckedAt?: string;
  latencyMs?: number;
  consecutiveFailures?: number;
  /** Creates skip it until then (circuit breaker). */
  circuitOpenUntil?: string;
  running: number;
  createdAt?: string;
  updatedAt?: string;
}

/** POST / PATCH /api/admin/cloud/services. `apiKey` is write-only; omit to keep the stored key. */
export interface CloudServiceInput {
  name?: string;
  provider?: string;
  enabled?: boolean;
  priority?: number;
  maxRunning?: number;
  e2b?: CloudServiceE2BConfig;
  open?: CloudServiceOpenConfig;
  apiKey?: string;
  sizes?: CloudSize[];
}

export interface CloudServiceTestStep {
  /** "health" | "auth" | "list" */
  name: string;
  ok: boolean;
  error?: string;
  ms: number;
}

/** POST /api/admin/cloud/services/{id}/test */
export interface CloudServiceTestResult {
  ok: boolean;
  health: CloudServiceHealth;
  error?: string;
  latencyMs: number;
  steps: CloudServiceTestStep[];
  capabilities?: CloudProviderInfo;
  requestId?: string;
}

/** GET /api/admin/cloud */
export interface CloudAdminOverview {
  providers: { id: string; label: string; services: CloudService[] }[];
  /** E2B_* env is set: its service is the read-only "default" (source "env"). */
  envSeeded: boolean;
  /** Deployment default template (TON618_E2B_TEMPLATE). */
  defaultTemplate?: string;
  /** Deployment default size id (TON618_CLOUD_DEFAULT_SIZE). */
  defaultSize?: string;
  /** Deployment size ladder (TON618_CLOUD_SIZES, else Large / XL). */
  sizes?: CloudSize[];
}

/**
 * A disk as a person saw it: the sandbox, how often it was used by then, and which failed save they saw. A request to delete it
 * carries that back, so it never deletes another disk or later work.
 */
export interface CloudDiskUse {
  id: string;
  use: number;
  failure?: number;
}

/** What a person saw when they chose to end a sandbox. `noSave`: they were told that its work is not saved first. */
export interface CloudEndSeen extends CloudDiskUse {
  noSave?: boolean;
}

/** GET /api/admin/cloud/kept: what an operator should look at. */
export interface CloudKept {
  /** Running sandboxes whose last pause the provider refused. */
  cantPause: CloudSandbox[];
  /** Past their date, but their last save has no result yet. */
  cantSave: CloudSandbox[];
  /** How many are past their date and wait for their person: no warning yet, or nothing proves that all is saved. */
  waiting?: number;
  /** How many wait until their person pushes the work or lets it go, before their date too. */
  forPerson?: number;
  /** Services that keep almost as many sandboxes as they may. */
  nearLimit?: { serviceName: string; kept: number; limit: number }[];
  /** Disks that no thread uses any more and that may have work. Only an operator ends them. */
  leftovers: CloudSandbox[];
  /** Why disks that wait for a copy of their files get none now. */
  copies?: CloudCopyLimit[];
}

/** A limit for copies of files that a service has reached. Only an operator reads it. */
export interface CloudCopyLimit {
  serviceName: string;
  reason: "service_day" | "sandbox_day" | "balance" | (string & {});
  /** Of `service_day`. */
  usedSeconds?: number;
  limitSeconds?: number;
  /** Of `sandbox_day`: how many sandboxes have used up their number or their time. */
  sandboxes?: number;
}

/** What members see of a service (GET /api/cloud). */
export interface CloudServiceSummary {
  id: string;
  name: string;
  provider: string;
  providerLabel: string;
  available: boolean;
}

/** GET /api/admin/cloud/sandboxes: cross-workspace, operator-only. */
export interface ListAdminCloudSandboxesParams extends ListCloudSandboxesParams {
  /** Request id, sandbox id, provider sandbox id, thread code/id or workspace id/name. */
  q?: string;
  workspaceId?: string;
  serviceId?: string;
}

export interface CloudLimits {
  maxRunning: number;
  idleAction: "pause" | "kill";
  idleAfterSeconds: number;
  pausedRetentionSeconds: number;
  maxRunSeconds: number;
  /** A snapshot unused this long expires (7 days by default). */
  snapshotExpireAfterSeconds: number;
}

/** GET /api/cloud */
export interface CloudConfig {
  enabled: boolean;
  provider?: CloudProviderInfo;
  sizes: CloudSize[];
  /** What new sandboxes get without a project override: the workspace default, else the deployment's. */
  defaultSize: string;
  /** The deployment's default (TON618_CLOUD_DEFAULT_SIZE). */
  deploymentDefaultSize?: string;
  /** The workspace's own default (TON-209, Settings › Usage › Sandboxes); absent = the deployment's. */
  workspaceDefaultSize?: string;
  /** The caller is a workspace owner or admin (may change the workspace default). */
  canSetDefaultSize?: boolean;
  /** How many crew threads may work in one sandbox, 1 = never share (TON-430). Absent on older servers. */
  crewPerSandbox?: number;
  /** An owner or admin has set it. */
  crewPerSandboxSet?: boolean;
  /** The most a workspace can allow. */
  maxCrewPerSandbox?: number;
  /** The caller's sandboxes over all workspaces. Absent without such a limit, and for agents that are no captain. */
  ownRunning?: CloudRunning;
  /** The operator set rates: sizes may show a price. */
  ratesSet?: boolean;
  limits: CloudLimits;
  /** Sandboxes of the caller's workspace in creating|running|pausing|resuming. */
  running: number;
  /** Estimate for the default size (micro-USD per running hour). */
  ratePerHourMicros: number;
  /** Services in priority order (names and up/down only). */
  services?: CloudServiceSummary[];
  /** A project can bring its own base image, because a service here can start one. */
  images?: boolean;
  /** The server keeps copies of the files of sleeping sandboxes, so people have to read about it (TON-362). */
  copies?: boolean;
}

/** Where a new crew thread works, in the answer to a create with `sandbox` (TON-430). */
export interface CrewSandbox {
  shared: boolean;
  /** The crew thread whose sandbox it shares (TH-n). */
  with?: string;
  /** Not shared: it gets a sandbox of its own, because of this. */
  why?: string;
}

export interface CloudThreadRef {
  id: string;
  /** TH-123 */
  code?: string;
  title?: string;
}

/** One sandbox record. */
export interface CloudSandbox extends CloudSharedThreads {
  /** sbx_<ulid> */
  id: string;
  workspaceId?: string;
  ownerUserId?: string;
  ownerName?: string;
  kind: CloudSandboxKind;
  threadId?: string;
  thread?: CloudThreadRef;
  projectId?: string;
  projectName?: string;
  provider: string;
  /** "E2B" */
  providerLabel?: string;
  /** The service it lives on (pinned for life): show "E2B · default". */
  serviceId?: string;
  serviceName?: string;
  /** ton618 request id (req_…): sent as X-Request-Id on every provider call; quote it when debugging. */
  requestId: string;
  /** Provider sandbox id (copyable). */
  providerRef?: string;
  /** Its service is down right now: display is "unavailable", never failed. */
  unavailable?: boolean;
  serviceProblem?: string;
  /** Services a create tried (1 = first choice; >1 = failed over). */
  attempts?: number;
  region?: string;
  template?: string;
  startedFrom?: "snapshot" | "template";
  size?: string;
  vcpu?: number;
  memoryMb?: number;
  diskMb?: number;
  state: CloudSandboxState;
  display: CloudSandboxDisplay;
  stateReason?: string;
  /** A turn (or a prebuild) holds it now. */
  busy?: boolean;
  pauseMode?: "full" | "filesystem";
  /** The ton618 daemon inside is connected. */
  agentConnected?: boolean;
  requestedAt: string;
  startedAt?: string;
  lastRunningAt?: string;
  lastActiveAt?: string;
  /** Running: when the idle action fires. Paused: when retention deletes it. */
  expiresAt?: string;
  pausedAt?: string;
  endedAt?: string;
  endReason?: CloudSandboxEndReason | string;
  /** Metered running seconds over all runs (paused time excluded), as of `meteredAt`. */
  runSeconds: number;
  /** While running, show runSeconds + (now - meteredAt) live. */
  meteredAt?: string;
  /** Estimate in micro-USD. */
  costMicros: number;
  /** Executions: create + every resume. */
  runs: number;
  error?: string;
  /** A turn, a shell, a desktop or an edit in the browser ran in it: it is deleted only by a person or at `keepUntil`. */
  used?: boolean;
  /** With `id` and `failure`, what a person decides about when they end it (CloudDiskUse). */
  useCount?: number;
  /** The number of the failed save that nothing has settled (none = 0). */
  failure?: number;
  /** When a person ends it now, its work is saved first. */
  savesFirst?: boolean;
  /** No thread uses it any more, but its service still has it. */
  spare?: boolean;
  /** Its person was warned that work in it is not saved, since the last use. */
  warned?: boolean;
  /** Its work waits for its person, and its service keeps almost as many sandboxes as it may. */
  roomRunsOut?: boolean;
  keepUntil?: string;
  /** The provider lost it, with all work that was not pushed. */
  workLost?: boolean;
  /** The last push, or copy to the server, of its work. */
  savedAt?: string;
  /** The pull requests on GitHub that have its work, where no branch has it any more. */
  savedPulls?: number[];
  /** The newest checked copy of its files on the server, and until when it is kept once the sandbox has ended. */
  copiedAt?: string;
  copyUntil?: string;
  /** Why it can't be paused now: it runs on until `keepUntil`. */
  pauseError?: string;
  /** Prebuild sandboxes: the build's steps (TON-209), the same rows as the project's snapshot list. */
  setupSteps?: import("./targets").CheckoutStep[];
}

/**
 * GET /api/threads/{id}/cloud-usage: every sandbox the thread used and its newest one, live or
 * ended (TON-209). Cost fields are 0 when `showsCost` is false (viewers).
 */
export interface CloudThreadUsage {
  sandboxes: number;
  runs: number;
  runSeconds: number;
  costMicros: number;
  showsCost: boolean;
  latest?: CloudSandbox;
}

export interface CloudSandboxEvent {
  id: number;
  sandboxId: string;
  type: CloudSandboxEventType | string;
  fromState?: CloudSandboxState | string;
  toState?: CloudSandboxState | string;
  reason?: string;
  actorKind?: CloudActorKind | string;
  actorId?: string;
  actorName?: string;
  turnId?: string;
  /** Which turn of the sandbox it is, from 1. An older server leaves it out. */
  turnNo?: number;
  /** turn_started: whose turn it is. Left out when the reader can't open that thread. */
  thread?: CloudThreadRef;
  run?: number;
  /** ton618 request id of the call that caused the event. */
  requestId?: string;
  /** The provider's own request / trace id from its response, when it gave one. */
  providerRequestId?: string;
  serviceId?: string;
  serviceName?: string;
  /**
   * pause_mode, resume_mode, run_ms, vcpu, memory_mb, set_timeout, started_from, snapshot_ref,
   * size_bytes, ok, warnings, error, duration_ms.
   */
  data?: Record<string, unknown>;
  at: string;
}

/** GET /api/cloud/sandboxes/{id} */
export interface CloudSandboxDetail {
  sandbox: CloudSandbox;
  /** The newest ones, the oldest of them first. */
  events: CloudSandboxEvent[];
  /** The cursor for those before them (listOlderCloudSandboxEvents); left out when there are none. */
  older?: string;
  /** The caller may Pause / Extend / End it (owner or workspace admin). */
  canManage: boolean;
  provider?: CloudProviderInfo;
  /** Checked copies of its files, the newest first. Only for a reader who can open every thread in them. */
  copies?: CloudDiskCopy[];
}

/** One checked copy of a sandbox's /workspace on the server (TON-362). */
export interface CloudDiskCopy {
  id: string;
  at: string;
  bytes: number;
  complete: boolean;
  notSaved?: string[];
  notSavedCount?: number;
  /** Secret files in Git's history: every commit is there, but not what these had in it. */
  emptied?: string[];
  emptiedCount?: number;
  /** Why the list of the files itself may not be all. */
  doubts?: string[];
  /** Packages and caches, which are never copied. */
  installed?: string[];
  threads: CloudThreadRef[];
  /** Missing while the sandbox is there: then the copy has no date. */
  keptUntil?: string;
}

/** GET /api/cloud/sandboxes */
export interface CloudSandboxPage {
  sandboxes: CloudSandbox[];
  /** Opaque cursor for the next page. */
  next?: string;
}

export interface ListCloudSandboxesParams {
  /** Display groups or "live"; several allowed. */
  state?: CloudSandboxStateFilter[];
  threadId?: string;
  projectId?: string;
  /** Admins only; members always see their own. */
  ownerId?: string;
  kind?: CloudSandboxKind;
  /** RFC3339 bounds on requestedAt. */
  from?: string;
  to?: string;
  cursor?: string;
  /** Default 50, max 200. */
  limit?: number;
}

export interface CloudSandboxMetric {
  at: string;
  cpuCount: number;
  cpuUsedPct: number;
  memUsed: number;
  memTotal: number;
  diskUsed: number;
  diskTotal: number;
}

export type CloudMetricsRange = "15m" | "1h" | "6h" | "24h";

export interface CloudSandboxLogLine {
  at: string;
  level?: "debug" | "info" | "warn" | "error" | string;
  message: string;
}

export interface CloudSandboxLogPage {
  lines: CloudSandboxLogLine[];
  next?: string;
}

// ---------------------------------------------------------------------------
// Snapshots, keyed by git (owner, 2026-12-18): (workspace, normalized repo remote, branch).
// One latest snapshot per key, no history. Projects on the same repo share them. A snapshot
// that started no sandbox for 7 days (TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER) expires. They are E2B
// named snapshots: one template per build, tag from the branch.
// Lookup when a sandbox starts: the thread's branch, then the default branch, then from scratch.
// ---------------------------------------------------------------------------

/** "missing": the service evicted it on its own; lookups fall back. */
export type CloudSnapshotStatus = "none" | "queued" | "building" | "ready" | "failed" | "missing";

export type CloudSnapshotTrigger = "first_use" | "config" | "lockfile" | "manual" | "broken" | "moved" | "branch";

export interface CloudSnapshot {
  /** snp_… */
  id: string;
  /** Normalized remote, "github.com/acme/web". */
  repo: string;
  branch: string;
  isDefaultBranch: boolean;
  status: CloudSnapshotStatus;
  sourceCommit?: string;
  /** Multi-repo projects: the other repos' commits (url → sha). */
  otherRepoCommits?: Record<string, string>;
  sizeBytes?: number;
  snapshotAt?: string;
  lastUsedAt?: string;
  /** (lastUsedAt ?? snapshotAt) + expire-after: show "expires in 5d". */
  expiresAt?: string;
  provider?: string;
  serviceId?: string;
  serviceName?: string;
  size?: string;
  trigger?: CloudSnapshotTrigger | string;
  buildSandboxId?: string;
  buildStartedAt?: string;
  buildFinishedAt?: string;
  error?: string;
  /** A usable snapshot exists (it may predate a failed or running build). */
  hasSnapshot: boolean;
  /** Stable snapshot display name ("ton618-<repo>-<hash>:<branch>"). */
  name?: string;
  /**
   * The last (or running) build's steps (TON-209): start_sandbox, clone, initialize, scrub,
   * snapshot, saved. A failed step carries the last lines of its log in `output`.
   */
  buildSteps?: import("./targets").CheckoutStep[];
  /** The request id of the last build's sandbox. */
  buildRequestId?: string;
}

/** GET /api/projects/{id}/cloud-snapshots: the primary repo's snapshots, default branch first. */
export interface CloudProjectSnapshots {
  projectId: string;
  /** A service supports snapshots. */
  supported: boolean;
  /** The project's Git host wants none of its code in a snapshot; `supported` is false then. */
  hostAllowsNone?: boolean;
  /** "Use cloud snapshots" (on by default). */
  enabled: boolean;
  repo?: string;
  defaultBranch?: string;
  snapshots: CloudSnapshot[];
  /** Unused-expiry window in seconds (7 days by default). */
  expireAfterSeconds: number;
}

// ---------------------------------------------------------------------------
// Transcript: sandbox_status stream event (stage of the turn's sandbox).
// ---------------------------------------------------------------------------

/** "unavailable": the sandbox's service is down; the turn starts a fresh one elsewhere. */
export type SandboxStatusStage =
  | "requesting"
  | "starting"
  | "resuming"
  | "connecting"
  | "ready"
  | "failed"
  | "unavailable";

/** Human wording for end reasons (detail pane, timeline). */
export const CLOUD_END_REASON_LABEL: Record<CloudSandboxEndReason, string> = {
  request: "Ended by you",
  retention: "Deleted after being paused 7 days",
  idle: "Ended when idle",
  max_run: "Reached the longest run",
  thread_deleted: "Thread deleted",
  moved: "Thread moved",
  replaced: "Replaced by a new sandbox",
  template_outdated: "Agent version outdated",
  lost: "Lost by the provider",
  orphan: "Cleaned up",
  create_failed: "Couldn't start",
  out_of_credits: "Out of credits",
  limit_reached: "Too many running sandboxes",
  provider_unavailable: "Cloud unavailable",
  admin: "Ended by an admin",
  provider_error: "Ended by the provider",
  prebuild_done: "Snapshot saved",
  broken_snapshot: "Project snapshot unavailable",
};

/** UI grouping of a state (same mapping as the server's SandboxDisplay()). */
export function cloudSandboxDisplay(state: CloudSandboxState, unavailable = false): CloudSandboxDisplay {
  if (unavailable && !isCloudSandboxTerminal(state)) return "unavailable";
  switch (state) {
    case "requested":
    case "creating":
    case "resuming":
      return "starting";
    case "running":
      return "running";
    case "pausing":
    case "paused":
      return "paused";
    case "failed":
      return "failed";
    default:
      return "ended";
  }
}

/** Terminal states keep the row as history only. */
export function isCloudSandboxTerminal(state: CloudSandboxState): boolean {
  return state === "killed" || state === "failed";
}

/** Cloud turn error codes (TurnRecord.errorCode; the request id is TurnRecord.sandboxRequestId). */
export type CloudTurnErrorCode =
  | "sandbox_start_failed"
  | "out_of_credits"
  | "limit_reached"
  /** Too many sandboxes keep unsaved work: a person has to end one. */
  | "kept_limit_reached"
  /** No place left for anybody. */
  | "cloud_full"
  | "cloud_unavailable"
  /** The project can't run where the thread is, now or later. The message says why. Also on a computer. */
  | "project_device_only"
  /** The thread's harness CLI isn't in the sandbox and couldn't be installed (TON-209). */
  | "harness_missing"
  /** The sandbox ran for as long as it may without a pause: the turn ended and the sandbox pauses. */
  | "run_limit_reached";

/** GET /api/usage/sandboxes (TON-431): what the caller's own sandboxes used in this workspace in a range. A unit is 1 vCPU / 4 GB. */
export interface CloudSandboxUsage {
  from: string;
  to: string;
  /** Of `days`: the one that was asked for, or UTC when the server doesn't know it. Older servers leave it out. */
  timeZone?: string;
  seconds: number;
  unitSeconds: number;
  freeUnitSeconds: number;
  planUnitSeconds: number;
  /** The plan's credits or the balance. */
  paidUnitSeconds: number;
  /** Created or woken in the range. */
  started: number;
  /** The most that ran at once. */
  peakMemoryMb: number;
  /** Estimated, at the provider's prices. */
  micros: number;
  /** Every day of the range, in the asked time zone. */
  days: { date: string; seconds: number; sandboxes: number }[];
  /** Most first, at most 50. One entry without threadId: their deleted threads, those they can't open any more, and the rest. */
  threads: { threadId?: string; threadCode?: string; threadTitle?: string; seconds: number; unitSeconds: number; sandboxes: number; micros: number; lastSandboxId?: string }[];
  sizes: { vcpu: number; memoryMb: number; seconds: number; sandboxes: number }[];
  /** The most at once from `at` to the next point. */
  memory?: { at: string; usedMb: number }[];
}

export interface CloudSandboxUsageQuery {
  from?: string;
  to?: string;
  tz?: string;
}

/** The billing period's Cloud time, for the Usage page's card. */
export interface CloudPeriodUsage {
  from: string;
  to: string;
  seconds: number;
  /** One unit is 1 vCPU / 4 GB. */
  unitSeconds: number;
  freeUnitSeconds: number;
  planUnitSeconds: number;
  /** The plan's credits or the balance. */
  paidUnitSeconds: number;
  /** Most first, at most 20. One entry without threadId stands for all others. */
  threads: { threadId?: string; threadCode?: string; threadTitle?: string; seconds: number; unitSeconds: number }[];
  /** Without a plan, or when the plan's minutes are used up. */
  free?: { usedMinutes: number; allowedMinutes: number; startsAgainAt: string };
}

/** GET /api/usage/summary → `cloud`: sandbox running time, count and cost over the range. */
export interface CloudUsage {
  seconds: number;
  /** Sandboxes created or resumed in the range. */
  sandboxes: number;
  micros: number;
  /** Aligned with UsageSummary.buckets. */
  secondsSeries: number[];
  microsSeries: number[];
  /** The plan's included machine minutes this period, in seconds (0 = none). */
  includedSeconds: number;
  includedRemaining: number;
}

/** TON-213: summary of a folder upload, git bundle overlay, or sandbox change set. */
export interface CloudSyncSummary {
  files: number;
  commits?: number;
  secrets?: number;
  bytes: number;
  skipped?: string[];
  over?: string;
}

/** TON-213: outcome of applying a cloud change set back to a device folder. */
export interface CloudApplyResult {
  files: number;
  conflicts?: string[];
  targetId?: string;
  targetName?: string;
  appliedAt?: string;
}

/** GET /api/threads/{id}/cloud-changes (TON-213). */
export interface ThreadCloudChanges {
  threadId: string;
  /** "empty": a person started the thread without its project's code. */
  mode?: "" | "folder" | "git_overlay" | "empty";
  hasChanges: boolean;
  downloadable: boolean;
  pendingApply?: boolean;
  pendingReturnTargetId?: string;
  folderName?: string;
  sourceDeviceName?: string;
  baseUploadedAt?: string;
  changesetAt?: string;
  changesetBytes?: number;
  summary?: CloudSyncSummary;
  lastApply?: CloudApplyResult;
  expiresAt?: string;
  /** Git work that a person brought along (TON-372): it goes back to the device with the thread. */
  carried?: boolean;
  /** When the server last stored that work. */
  savedAt?: string;
  /** Why newer work in the sandbox isn't in what is stored. */
  notSaved?: string;
}

/**
 * What a new cloud thread could bring along from the project's folder on the viewer's device (TON-372). Mirrors
 * ProjectLocalWork in cloud_sync.go. Nothing was sent for this answer.
 */
export interface ProjectLocalWork {
  /** Absent when there is no such folder that the viewer may read. */
  deviceId?: string;
  deviceName?: string;
  online: boolean;
  /** "folder": the project has no Git address, the whole folder is copied. */
  mode?: "git" | "folder";
  branch?: string;
  /** Absent when the device did not say it: offline, no answer in time, refused, or a folder. */
  changes?: CloudSyncSummary;
  /** Everything there is on the remote already. */
  empty?: boolean;
  /** Why the device can't hand it over now, in words. */
  refused?: string;
  /** ton618 there can't hand work over before an update, and `refused` says how to get it. */
  needsUpdate?: boolean;
  /** Names this person, project, device, folder and Git address. A create that asks for the work sends it back. */
  source?: string;
}

/** GET /api/projects/{id}/cloud-folder-copy (TON-213). */
export interface CloudFolderCopyInfo {
  id: string;
  projectId: string;
  folderKey: string;
  folderName: string;
  sourceDeviceName?: string;
  archiveBytes: number;
  summary?: CloudSyncSummary;
  createdAt: string;
  lastUsedAt: string;
  expiresAt: string;
}
