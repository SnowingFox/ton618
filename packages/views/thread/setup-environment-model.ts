import type {
  CheckoutFix,
  FixButton,
  CheckoutWithout,
  CheckoutPhase,
  CheckoutPlace,
  CheckoutStep,
  CheckoutStepStatus,
  ThreadCheckoutStatus,
  TurnRecord,
} from "@ton618/core";
import { formatDuration } from "@ton618/ui";
import { CHECKOUT_STALE_MS } from "./checkout-status-model";

export type SetupEnvironmentPhase = "running" | "ready" | "error";

export interface SetupEnvironmentStep {
  id: string;
  label: string;
  status: CheckoutStepStatus;
  /** Muted monospace detail line ("Receiving objects", branch name, etc.). */
  detail?: string;
  /** Determinate progress 0-100 for this step; undefined when indeterminate/none. */
  percent?: number;
  /** Optional command snippet (e.g. from setup.json or project setup script). */
  command?: string;
  /** Optional streamed output lines for future sandbox / setup.json logs. */
  output?: string;
  durationMs?: number;
}

export interface SetupEnvironmentView {
  phase: SetupEnvironmentPhase;
  rawPhase: CheckoutPhase;
  /** Display repository name ("acme/web", else project name). */
  repo: string;
  /** Optional target label ("MacBook", "Cloud"). */
  targetName?: string;
  /**
   * Cloud threads (TON-204): how the sandbox started, said once after the title in the settled
   * line ("started from project snapshot", "setting up from scratch · project snapshot building",
   * "Project snapshot unavailable · setting up from scratch", "resumed sandbox").
   */
  sandboxNote?: string;
  /** It is about a sandbox: a failure is Cloud's quiet line (TON-425). */
  cloud?: boolean;
  /** Cloud threads: the sandbox request id (copyable on a failure). */
  requestId?: string;
  /**
   * Cloud threads (TON-209): the sandbox has no project code, and why ("ton618 has no git remote
   * (its folder is on MacBook)"). Said once, as the settled line's note.
   */
  noCodeReason?: string;
  /** The thread was started without its code (TON-545): it can still have it, or gets it with the next message. */
  code?: "missing" | "coming";
  /** The folder with files from before the code came. */
  earlierFiles?: string;
  /**
   * Cloud threads (TON-209): the snapshot build this start queued in the background, for the quiet
   * "Building a snapshot for main in the background · View" line.
   */
  snapshotBuild?: { id: string; branch: string; projectId?: string };
  /**
   * The line's lead words: "Starting environment" (running), "Set up environment" (ready) or the
   * error headline ("Couldn't clone acme/web").
   */
  title: string;
  /** The current step while running, said once ("Cloning acme/web", "Creating worktree"). */
  activeLabel?: string;
  /** The turn waits for a place in Cloud: its one line says so instead of the steps. */
  place?: CheckoutPlace;
  /** Active determinate percent 0-100 while running. */
  percent?: number;
  /** Compact checkout path once ready (e.g. "~/.ton618/workbench/acme/web"). */
  path?: string;
  /** Full one-line error when phase === "error" ("Couldn't clone acme/web: permission denied"). */
  error?: string;
  /** The reason part of `error` ("permission denied"), shown muted after the headline. */
  errorReason?: string;
  /** Single inline fix action when phase === "error". */
  fix?: { kind: CheckoutFix; label: string; page?: string; userId?: string };
  /** phase === "error" only: the person can start the thread without this (TON-372). */
  without?: CheckoutWithout;
  /** The only person who may decide that. */
  withoutUserId?: string;
  /** True when rendering a side thread whose harness & runtime are locked to its parent (TON-217). */
  isSideThread?: boolean;
  /**
   * phase === "error" only: the turn ran anyway without the checkout (a captain in its home,
   * TON-140), so the line is a quiet note on that turn and never stands in for its work.
   */
  continued?: boolean;
  /** ISO timestamp when setup began. */
  startedAt?: string;
  /** ISO timestamp of the last update (when setup finished, once ready or failed). */
  updatedAt?: string;
  /** Settled or last-reported elapsed duration in ms. */
  elapsedMs?: number;
  /** Ordered initialization step timeline (extensible for future sandbox init steps). */
  steps: SetupEnvironmentStep[];
}

export interface SetupEnvironmentOptions {
  /** Thread runs in the cloud (the "Continue in cloud" fix is replaced by "Retry"). */
  isCloud?: boolean;
  /** Thread is a side thread (runtime is locked to parent, so "Continue in cloud" becomes "Retry"). */
  isSideThread?: boolean;
  /** Thread branch name (used for worktree step detail when synthesizing fallback steps). */
  branch?: string;
  /** Project setup script (previews a pending "Run setup" step when applicable). */
  setupScript?: string;
  /** Current epoch ms for staleness checks (defaults to Date.now()). */
  now?: number;
}

export const CHECKOUT_FIX_LABELS: Record<CheckoutFix, string> = {
  retry: "Retry",
  connect_github: "Connect GitHub",
  connect_gitlab: "Retry", // from before TON-537, in threads that are there
  connect_host: "Connect account",
  install_github_app: "Install the GitHub App",
  add_repo_access: "Add repository access",
  use_cloud: "Continue in cloud",
  add_machine: "Add a machine",
  set_git_address: "Set Git address",
};

export const START_WITHOUT_LABELS: Record<CheckoutWithout, string> = {
  code: "Start without code",
  local_work: "Start without local work",
};

/** What the button shows: the Git host's own words, when it has some. */
export const fixLabel = (fix: CheckoutFix, button?: FixButton): string =>
  (fix !== "connect_gitlab" && button?.label) || CHECKOUT_FIX_LABELS[fix] || CHECKOUT_FIX_LABELS.retry;

/** The page of the app where people connect a host that isn't connected on GitHub itself. */
export function connectPage(fix: CheckoutFix, button?: FixButton): string | undefined {
  if (fix !== "connect_host") return undefined;
  const page = button?.page;
  if (page?.startsWith("/") && !page.startsWith("//")) return page;
  return "/settings/account/integrations";
}

/**
 * The fix as `viewerId` can do it: a Git account is its owner's to connect (TON-371). Everybody
 * else reads who has to do what in the message, and gets Retry for when that is done.
 */
export function checkoutFixFor(
  fix: NonNullable<SetupEnvironmentView["fix"]>,
  viewerId: string | undefined,
): { kind: CheckoutFix; label: string; page?: string } {
  if (fix.userId && viewerId && fix.userId !== viewerId) return { kind: "retry", label: CHECKOUT_FIX_LABELS.retry };
  return { kind: fix.kind, label: fix.label, ...(fix.page ? { page: fix.page } : {}) };
}

function clampPercent(value: unknown): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value)) return undefined;
  return Math.max(0, Math.min(100, Math.round(value)));
}

function firstCommandLine(script: string | undefined): string | undefined {
  if (!script) return undefined;
  for (const raw of script.split(/\r?\n/)) {
    const trimmed = raw.trim();
    if (trimmed && !trimmed.startsWith("#")) return trimmed;
  }
  return undefined;
}

/** Shorten absolute home paths ("/Users/alice/.ton618/…" → "~/.ton618/…") for display. */
export function compactCheckoutPath(rawPath?: string): string | undefined {
  const s = rawPath?.trim();
  if (!s) return undefined;
  return s.replace(/^\/(?:Users|home)\/[^/]+(?=\/|$)/, "~");
}

/**
 * Format a settled setup duration: crisp tenth-of-a-second under 10s ("3.4s", "0.6s")
 * and delegates to `formatDuration` at 10s+ ("14s", "1m 4s", "1h 0m 5s").
 */
export function formatSettledSetupDuration(ms?: number): string | undefined {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms <= 0) return undefined;
  if (ms < 10_000) {
    const tenths = Math.max(1, Math.round(ms / 100));
    if (tenths >= 100) return formatDuration(10_000);
    return `${(tenths / 10).toFixed(1)}s`;
  }
  return formatDuration(ms);
}

/** Format a step's monospace detail + optional percent into one clean line. */
export function formatSetupStepDetail(
  step: Pick<SetupEnvironmentStep, "detail" | "percent" | "status">,
): string | undefined {
  const detail = step.detail?.trim();
  const pct = step.status === "running" ? step.percent : undefined;
  if (detail && pct !== undefined) {
    // Avoid doubling "%" if a custom sandbox step already embedded one.
    return detail.includes("%") ? detail : `${detail}: ${pct}%`;
  }
  if (detail) return detail;
  if (pct !== undefined) return `${pct}%`;
  return undefined;
}

/** Server steps as rows (the snapshot build list reuses this: TON-209, one step model). */
export function normalizeServerSteps(
  raw: readonly CheckoutStep[],
  phase: SetupEnvironmentPhase,
): SetupEnvironmentStep[] {
  const out: SetupEnvironmentStep[] = [];
  for (const s of raw) {
    if (!s || !s.label?.trim()) continue;
    let status: CheckoutStepStatus = s.status;
    if (phase === "ready") {
      if (status === "pending") continue;
      if (status === "running") status = "completed";
    } else if (phase === "error") {
      if (status === "pending") continue;
    }
    out.push({
      id: s.id || `step-${out.length}`,
      label: s.label.trim(),
      status,
      detail: s.detail?.trim() || undefined,
      percent: status === "running" ? clampPercent(s.percent) : undefined,
      command: s.command?.trim() || undefined,
      output: s.output?.trim() || undefined,
      durationMs:
        typeof s.durationMs === "number" && Number.isFinite(s.durationMs) && s.durationMs > 0
          ? s.durationMs
          : undefined,
    });
  }
  return out;
}

function synthesizeSteps(
  status: ThreadCheckoutStatus,
  repo: string,
  opts: SetupEnvironmentOptions,
): SetupEnvironmentStep[] {
  const branch = opts.branch?.trim() || undefined;
  const setupCmd = firstCommandLine(opts.setupScript);
  const pct = clampPercent(status.percent);

  if (status.phase === "cloning") {
    const steps: SetupEnvironmentStep[] = [
      {
        id: "clone",
        label: `Clone ${repo}`,
        status: "running",
        detail: status.step?.trim() || "Cloning repository",
        percent: pct,
      },
    ];
    if (branch) {
      steps.push({ id: "worktree", label: "Create worktree", status: "pending", detail: branch });
    }
    if (setupCmd) {
      steps.push({ id: "setup", label: "Run setup", status: "pending", command: setupCmd });
    }
    return steps;
  }

  if (status.phase === "preparing") {
    const low = (status.step ?? "").trim().toLowerCase();
    const steps: SetupEnvironmentStep[] = [];
    if (low === "fetching" || low.startsWith("fetch")) {
      steps.push({
        id: "fetch",
        label: `Fetch ${repo}`,
        status: "running",
        detail: "Updating origin refs",
      });
      // No worktree preview on a fetch: the existing checkout may already have the branch
      // (TON-346). Only a fresh clone (above) previews one.
      if (setupCmd) {
        steps.push({ id: "setup", label: "Run setup", status: "pending", command: setupCmd });
      }
      return steps;
    }
    if (low.includes("worktree")) {
      steps.push({ id: "clone", label: `Clone ${repo}`, status: "completed" });
      steps.push({
        id: "worktree",
        label: "Create worktree",
        status: "running",
        detail: branch,
      });
      if (setupCmd) {
        steps.push({ id: "setup", label: "Run setup", status: "pending", command: setupCmd });
      }
      return steps;
    }
    steps.push({ id: "clone", label: `Clone ${repo}`, status: "completed" });
    steps.push({
      id: "prepare",
      label: status.step?.trim() || "Prepare environment",
      status: "running",
      command: setupCmd,
    });
    return steps;
  }

  if (status.phase === "ready") {
    const steps: SetupEnvironmentStep[] = [
      { id: "clone", label: `Clone ${repo}`, status: "completed" },
    ];
    // No worktree row is guessed for a settled status without server steps: neither the branch
    // nor the path says one was created (TON-346: "Created worktree main" on every turn).
    if (setupCmd) {
      steps.push({ id: "setup", label: "Run setup", status: "completed", command: setupCmd });
    }
    return steps;
  }

  return [{ id: "clone", label: `Clone ${repo}`, status: "error" }];
}

function resolveActiveHeaderLabel(
  status: ThreadCheckoutStatus,
  repo: string,
  steps: readonly SetupEnvironmentStep[],
): string {
  const runningSandbox = steps.find((s) => s.status === "running" && sandboxActiveLabel(s.id));
  if (runningSandbox) return sandboxActiveLabel(runningSandbox.id)!;
  if (status.phase === "cloning") {
    return `Cloning ${repo}`;
  }
  const running = steps.find((s) => s.status === "running");
  if (running) {
    const sandboxLabel = sandboxActiveLabel(running.id);
    if (sandboxLabel) return sandboxLabel;
    if (running.id === "clone") return `Cloning ${repo}`;
    if (running.id === "fetch") return `Fetching ${repo}`;
    if (running.id === "worktree") return "Creating worktree";
    if (running.id === "setup") return running.detail || "Running setup";
    const { action, object } = setupStepPhrase(running);
    return object ? `${action} ${object}` : action;
  }
  const step = status.step?.trim();
  if (step) {
    if (step.toLowerCase() === "fetching") return `Fetching ${repo}`;
    return step;
  }
  return "Preparing environment";
}

function resolveElapsedMs(status: ThreadCheckoutStatus): number | undefined {
  if (typeof status.elapsedMs === "number" && Number.isFinite(status.elapsedMs) && status.elapsedMs > 0) {
    return status.elapsedMs;
  }
  if (status.startedAt && status.updatedAt) {
    const delta = Date.parse(status.updatedAt) - Date.parse(status.startedAt);
    if (Number.isFinite(delta) && delta > 0) return delta;
  }
  return undefined;
}

/**
 * The settled line's sandbox phrase for a cloud thread (TON-204, design §8.4). Nothing for
 * device threads.
 */
export function sandboxSetupNote(sandbox: ThreadCheckoutStatus["sandbox"]): string | undefined {
  if (!sandbox) return undefined;
  if (sandbox.sharedAttached) return "attached";
  if (sandbox.noCode) return "no project code in the sandbox";
  if (sandbox.snapshotUnavailable) return "Project snapshot unavailable · setting up from scratch";
  if (sandbox.resumed) return "resumed sandbox";
  if (sandbox.startedFrom === "snapshot") {
    const at = [sandbox.snapshotBranch, sandbox.snapshotCommit ? sandbox.snapshotCommit.slice(0, 7) : ""]
      .filter(Boolean)
      .join(" @ ");
    return at ? `started from snapshot · ${at}` : "started from snapshot";
  }
  if (sandbox.startedFrom === "template") {
    return sandbox.snapshotBuilding ? "setting up from scratch · project snapshot building" : "setting up from scratch";
  }
  return undefined;
}

/** Live header wording for a running sandbox step ("Starting sandbox", "Resuming sandbox"). */
function sandboxActiveLabel(stepId: string): string | undefined {
  switch (stepId) {
    case "sandbox_request":
      return "Requesting sandbox";
    case "sandbox_start":
      return "Starting sandbox";
    case "sandbox_resume":
      return "Resuming sandbox";
    case "agent_restart":
      return "Restarting agent";
    case "folder_sync":
      return "Uploading folder";
    case "local_changes":
      return "Applying local changes";
  }
  return undefined;
}

/**
 * Pure view model for the setup line (`SetupEnvironmentLine`).
 * Returns null for threads without a setup/checkout phase or stale abandoned live phases.
 * Accepts server-supplied `status.steps` directly (so future sandbox steps plug straight in)
 * and synthesizes a clean step list from `phase`/`step`/`percent` when `steps` is absent.
 */
export function setupEnvironmentView(
  status: ThreadCheckoutStatus | undefined | null,
  opts: SetupEnvironmentOptions = {},
): SetupEnvironmentView | null {
  if (!status) return null;

  const repo = status.repo?.trim() || "the repository";
  const targetName = status.targetName?.trim() || undefined;
  const elapsedMs = resolveElapsedMs(status);
  const sandboxNote = sandboxSetupNote(status.sandbox);
  const requestId = status.sandbox?.requestId || undefined;
  const noCodeReason = status.sandbox?.noCode ? status.sandbox.noCodeReason?.trim() || undefined : undefined;
  const build = status.sandbox?.snapshotBuildId
    ? {
        id: status.sandbox.snapshotBuildId,
        branch: status.sandbox.snapshotBuildBranch?.trim() || "the default branch",
        ...(status.sandbox.projectId ? { projectId: status.sandbox.projectId } : {}),
      }
    : undefined;
  const cloudExtras = {
    ...(opts.isCloud ? { cloud: true } : {}),
    ...(sandboxNote ? { sandboxNote } : {}),
    ...(requestId ? { requestId } : {}),
    ...(noCodeReason ? { noCodeReason } : {}),
    ...(status.sandbox?.getCode ? { code: status.sandbox.codeWanted ? ("coming" as const) : ("missing" as const) } : {}),
    ...(status.sandbox?.earlierFiles ? { earlierFiles: status.sandbox.earlierFiles } : {}),
    ...(build ? { snapshotBuild: build } : {}),
  };

  if (status.phase === "ready") {
    const hasMetadata = Boolean(
      status.repo?.trim() ||
        status.path?.trim() ||
        (status.steps && status.steps.length > 0) ||
        (elapsedMs !== undefined && elapsedMs > 0),
    );
    if (!hasMetadata) return null;
    const steps =
      status.steps && status.steps.length > 0
        ? normalizeServerSteps(status.steps, "ready")
        : synthesizeSteps(status, repo, opts);
    const resolvedSteps = steps.length > 0 ? steps : synthesizeSteps(status, repo, opts);
    // Return-to-device change apply (TON-213): render as one restrained Setup line
    // ("Cloud changes applied · 5 files · 1 conflict (README.md.cloud)").
    const soleApply =
      resolvedSteps.length === 1 && resolvedSteps[0]?.id === "cloud_changes_applied" ? resolvedSteps[0] : undefined;
    const sharedCode = status.sandbox?.sharedWithCode?.trim();
    const readyTitle = soleApply
      ? soleApply.label
      : sharedCode
        ? `Shared sandbox with ${sharedCode}`
        : status.sandbox?.sharedAttached
          ? "Shared sandbox"
          : "Set up environment";
    return {
      phase: "ready",
      rawPhase: "ready",
      repo,
      targetName,
      title: readyTitle,
      ...cloudExtras,
      ...(soleApply?.detail ? { sandboxNote: soleApply.detail } : {}),
      path: compactCheckoutPath(status.path),
      startedAt: status.startedAt,
      updatedAt: status.updatedAt,
      elapsedMs,
      steps: resolvedSteps,
    };
  }

  if (status.phase === "error") {
    let fix = status.fix;
    if (fix === "use_cloud" && (opts.isCloud || opts.isSideThread)) fix = "retry";
    const kind = fix ?? "retry";
    const serverSteps =
      status.steps && status.steps.length > 0 ? normalizeServerSteps(status.steps, "error") : [];
    const steps = serverSteps.length > 0 ? serverSteps : synthesizeSteps(status, repo, opts);
    if (!steps.some((s) => s.status === "error")) {
      const last = steps[steps.length - 1];
      if (last) last.status = "error";
    }
    const rawError = status.error?.trim() || `Couldn't clone ${repo}`;
    const { message: noReqError, embeddedRequestId } = stripEmbeddedRequestId(rawError);
    const cleanedError = noReqError.replace(INTERNAL_STEP_PREFIX_RE, "");
    const resolvedRequestId = requestId ?? embeddedRequestId;
    const { title, reason } = splitSetupError(cleanedError);
    return {
      phase: "error",
      rawPhase: "error",
      repo,
      targetName,
      title,
      error: cleanedError,
      errorReason: reason,
      fix: {
        kind,
        label: fixLabel(kind, kind === status.fix ? status.fixButton : undefined),
        ...(connectPage(kind, kind === status.fix ? status.fixButton : undefined) ? { page: connectPage(kind, status.fixButton) } : {}),
        ...(status.fixUserId ? { userId: status.fixUserId } : {}),
      },
      ...(status.without && !opts.isSideThread ? { without: status.without, ...(status.withoutUserId ? { withoutUserId: status.withoutUserId } : {}) } : {}),
      ...(opts.isSideThread ? { isSideThread: true } : {}),
      ...cloudExtras,
      ...(resolvedRequestId ? { requestId: resolvedRequestId } : {}),
      ...(status.continued ? { continued: true } : {}),
      startedAt: status.startedAt,
      updatedAt: status.updatedAt,
      elapsedMs,
      steps,
    };
  }

  // Live phase (cloning / preparing): hide if stale (e.g. server restarted mid-clone).
  const updated = status.updatedAt ? Date.parse(status.updatedAt) : NaN;
  // One that waits for a machine has no end of its own (TON-621), and changes only when the line moves.
  if (!status.place && Number.isFinite(updated) && (opts.now ?? Date.now()) - updated > CHECKOUT_STALE_MS) {
    return null;
  }

  const serverSteps =
    status.steps && status.steps.length > 0 ? normalizeServerSteps(status.steps, "running") : [];
  const steps = serverSteps.length > 0 ? serverSteps : synthesizeSteps(status, repo, opts);
  const runningStep = steps.find((s) => s.status === "running");
  const percent = runningStep?.percent ?? clampPercent(status.percent);

  return {
    phase: "running",
    rawPhase: status.phase,
    repo,
    targetName,
    title: "Starting environment",
    ...cloudExtras,
    activeLabel: resolveActiveHeaderLabel(status, repo, steps),
    place: status.place,
    percent,
    startedAt: status.startedAt,
    updatedAt: status.updatedAt,
    elapsedMs,
    steps,
  };
}

const EMBEDDED_REQUEST_ID_RE = /\s*(?:·\s*)?Request ID\s+([A-Za-z0-9._-]+)\s*$/i;
const INTERNAL_STEP_PREFIX_RE = /^(?:git_fetch|git_checkout|local_changes|harness_config|env_inject|refresh|startup):\s*/i;

/**
 * Strip a trailing "· Request ID req_…" from an error string so Request ID never renders twice
 * alongside the copyable Request ID chip (TON-323).
 */
export function stripEmbeddedRequestId(message: string): {
  message: string;
  embeddedRequestId?: string;
} {
  const m = EMBEDDED_REQUEST_ID_RE.exec(message);
  if (!m) return { message };
  const stripped = message.slice(0, m.index).replace(/\s*·\s*$/, "").trim();
  return { message: stripped || message, embeddedRequestId: m[1] };
}

/**
 * Split a checkout error into its headline and reason:
 * "Couldn't clone acme/web: permission denied" → "Couldn't clone acme/web" + "permission denied".
 * Strips internal cloud step slugs ("git_fetch: Couldn't clone…") so the headline stays human.
 */
export function splitSetupError(message: string): { title: string; reason?: string } {
  const text = message.trim().replace(INTERNAL_STEP_PREFIX_RE, "");
  const at = text.indexOf(": ");
  if (at <= 0 || at >= text.length - 2) return { title: text };
  return { title: text.slice(0, at), reason: text.slice(at + 2).trim() || undefined };
}

/**
 * Steps shown inside the expanded "Starting environment" list while running: if the server only
 * reported completed steps so far (e.g. right after reusing a running sandbox), appends one live
 * active step row so the user always sees what is running right now (TON-323).
 */
export function liveRunningSteps(view: SetupEnvironmentView): SetupEnvironmentStep[] {
  if (view.phase !== "running") return view.steps;
  if (view.steps.some((s) => s.status === "running")) return view.steps;
  return [
    ...view.steps,
    {
      id: "active_progress",
      label: view.activeLabel?.trim() || "Preparing environment",
      status: "running",
      percent: view.percent,
    },
  ];
}

/** Present and past tense of the verbs setup steps start with ("Clone", "Boot", "Run"). */
const STEP_VERBS: Record<string, readonly [running: string, done: string]> = {
  boot: ["Booting", "Booted"],
  request: ["Requesting", "Requested"],
  apply: ["Applying", "Applied"],
  bootstrap: ["Bootstrapping", "Bootstrapped"],
  configure: ["Configuring", "Configured"],
  connect: ["Connecting", "Connected"],
  inject: ["Injecting", "Injected"],
  load: ["Loading", "Loaded"],
  switch: ["Switching", "Switched"],
  write: ["Writing", "Wrote"],
  resume: ["Resuming", "Resumed"],
  restart: ["Restarting", "Restarted"],
  update: ["Updating", "Updated"],
  build: ["Building", "Built"],
  check: ["Checking", "Checked"],
  clone: ["Cloning", "Cloned"],
  copy: ["Copying", "Copied"],
  create: ["Creating", "Created"],
  download: ["Downloading", "Downloaded"],
  fetch: ["Fetching", "Fetched"],
  install: ["Installing", "Installed"],
  mount: ["Mounting", "Mounted"],
  prepare: ["Preparing", "Prepared"],
  pull: ["Pulling", "Pulled"],
  restore: ["Restoring", "Restored"],
  run: ["Running", "Ran"],
  start: ["Starting", "Started"],
  sync: ["Syncing", "Synced"],
  upload: ["Uploading", "Uploaded"],
  use: ["Using", "Used"],
  wake: ["Waking", "Woke"],
};

function lookupStepVerb(word: string): readonly [string, string] | undefined {
  const low = word.toLowerCase();
  const direct = STEP_VERBS[low];
  if (direct) return direct;
  for (const forms of Object.values(STEP_VERBS)) {
    if (forms[0].toLowerCase() === low || forms[1].toLowerCase() === low) return forms;
  }
  return undefined;
}

/**
 * A step as a transcript row reads it, in the tense of its state, like "Running" / "Ran":
 * running "Cloning" + "acme/web", completed "Cloned" + "acme/web", pending or failed "Clone" +
 * "acme/web". Labels that don't start with a known verb are kept as they are.
 */
export function setupStepPhrase(
  step: Pick<SetupEnvironmentStep, "label" | "status">,
): { action: string; object?: string } {
  const label = step.label.trim();
  const space = label.indexOf(" ");
  const first = space > 0 ? label.slice(0, space) : label;
  const object = space > 0 ? label.slice(space + 1).trim() || undefined : undefined;
  const forms = lookupStepVerb(first);
  if (!forms) return { action: label };
  if (step.status === "running") return { action: forms[0], object };
  if (step.status === "completed") return { action: forms[1], object };
  const base = Object.keys(STEP_VERBS).find((k) => STEP_VERBS[k] === forms) ?? first;
  return { action: base.charAt(0).toUpperCase() + base.slice(1), object };
}

/** Where the setup line goes: under the message of the turn it belongs to, or on its own. */
export type SetupAnchor = { kind: "turn"; turnId: string } | { kind: "standalone" } | null;

/**
 * Turn error codes whose failure is the setup itself: the failed setup line belongs to that turn
 * (one line, under its message), never a second one at the end of the thread (TON-209).
 */
const SETUP_FAILURE_CODES = new Set([
  "checkout_failed", "harness_missing", "sandbox_start_failed", "out_of_credits", "member_cap", "organization_cap", "limit_reached", "kept_limit_reached", "cloud_full", "cloud_unavailable", "project_device_only",
]);

/**
 * A cloud setup that has something to say (no code in the sandbox, a snapshot build started) shows
 * even when the turn did no tool work (TON-209: the owner's turn hid that /workspace was empty).
 * Otherwise it folds into the first "Worked for" group.
 */
export function setupSaysSomething(view: SetupEnvironmentView | null | undefined): boolean {
  return (
    view?.phase === "ready" &&
    Boolean(
      (view.noCodeReason && !view.code) || // else ThreadCodeLine says it
        view.snapshotBuild ||
        view.steps.some((s) => s.id === "folder_sync" || s.id === "local_changes" || s.id === "cloud_changes_applied"),
    )
  );
}

/** The live turn waits for a place in Cloud. */
export function waitsForPlace(status: ThreadCheckoutStatus | undefined): boolean {
  return Boolean(status?.place && status.phase !== "ready" && status.phase !== "error");
}

/** This turn never started: its line says why, and nothing else has to (TON-425). */
export function failedToStart(turn: Pick<TurnRecord, "status" | "errorCode"> | undefined): boolean {
  return turn?.status === "failed" && SETUP_FAILURE_CODES.has(turn.errorCode ?? "");
}

/** Slack for comparing the server's setup and turn timestamps. */
const SETUP_ANCHOR_SLACK_MS = 2_000;

function parseMs(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : undefined;
}

/**
 * Place the setup line in the transcript (never above the conversation):
 * - running: the live turn waiting on it (the newest one), else on its own at the end;
 * - error: the newest turn when that turn failed on its checkout (or is still live), else on its own;
 * - ready: the turn whose run included the setup, so it folds into that turn's activity; null when
 *   setup finished outside any turn (a new thread got ready before its first message), since a
 *   setup that went fine has nothing to say there.
 */
export function resolveSetupAnchor(
  view:
    | Pick<SetupEnvironmentView, "phase" | "startedAt" | "updatedAt" | "elapsedMs" | "continued">
    & { steps?: readonly Pick<SetupEnvironmentStep, "id">[] }
    | null
    | undefined,
  turns: readonly Pick<TurnRecord, "id" | "status" | "errorCode" | "startedAt" | "completedAt">[],
  activeTurnId?: string | null,
): SetupAnchor {
  if (!view) return null;
  const latest = turns[turns.length - 1];
  const latestLive =
    Boolean(latest) &&
    (latest!.id === activeTurnId || latest!.status === "running" || latest!.status === "queued");

  if (view.phase === "running") {
    return latest && latestLive ? { kind: "turn", turnId: latest.id } : { kind: "standalone" };
  }
  if (view.phase === "error" && !view.continued) {
    if (latest && (latestLive || failedToStart(latest))) {
      return { kind: "turn", turnId: latest.id };
    }
    return { kind: "standalone" };
  }

  // Ready (and a failure the turn ran on without, TON-140): the turn that was running while
  // setup ran.
  const elapsed = view.elapsedMs ?? 0;
  const finishedMs =
    parseMs(view.updatedAt) ??
    (parseMs(view.startedAt) !== undefined ? parseMs(view.startedAt)! + elapsed : undefined);
  const startedMs = parseMs(view.startedAt) ?? (finishedMs !== undefined ? finishedMs - elapsed : undefined);
  if (finishedMs === undefined || startedMs === undefined) return null;
  for (let i = turns.length - 1; i >= 0; i -= 1) {
    const turn = turns[i]!;
    const turnStart = parseMs(turn.startedAt);
    if (turnStart === undefined || turnStart > finishedMs + SETUP_ANCHOR_SLACK_MS) continue;
    const live = turn.id === activeTurnId || turn.status === "running" || turn.status === "queued";
    const turnEnd = live ? Number.POSITIVE_INFINITY : (parseMs(turn.completedAt) ?? turnStart);
    if (turnEnd + SETUP_ANCHOR_SLACK_MS >= startedMs) return { kind: "turn", turnId: turn.id };
    break;
  }
  // Return-to-device change apply happens between turns: keep it visible standalone.
  if (view.steps?.some((s) => s.id === "cloud_changes_applied")) {
    return { kind: "standalone" };
  }
  return null;
}
