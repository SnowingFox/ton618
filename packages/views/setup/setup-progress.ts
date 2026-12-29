/**
 * "Finish setting up" (TON-196): the steps a new person still has, derived from real state, never
 * from a stored checklist. Pure so the card, the avatar menu and tests read the same answer.
 *
 *  1. Connect GitHub: their own account is connected and reaches a GitHub App installation (only on
 *     servers that have the app configured; otherwise the step is not offered).
 *  2. Set up a device: a computer or SSH host the person can use is paired (theirs or shared).
 *  3. Use your subscription: a Magpie route answers, or the person connected a subscription
 *     (Connect, web sign-in or an API key of their own). Magpie stays the only automatic route.
 *  4. Start your first thread: the person created a thread.
 */
import type {
  GitHubIntegration,
  GatewayRelayStatus,
  ModelCatalogEntry,
  PairedDevice,
  QuotaStatus,
  Thread,
} from "@ton618/core";

export type SetupStepId = "github" | "device" | "subscription" | "thread";

export interface SetupStep {
  /** A SetupStepId, or the id of an added item (setupItems). */
  id: string;
  /** Its place on the card, the smallest first; left out, it is the last. */
  order?: number;
  /** An added item that keeps the card open until it is done. */
  required?: boolean;
  label: string;
  /** The outline action for this step when it is the next one. */
  action: string;
  done: boolean;
}

export interface SetupProgress {
  /** Every input has answered; until then the card stays hidden (never pops a wrong state). */
  ready: boolean;
  steps: SetupStep[];
  done: number;
  total: number;
  next: SetupStep | null;
  /** All offered steps are done. */
  complete: boolean;
}

export interface SetupInputs {
  github?: Pick<GitHubIntegration, "appConfigured" | "installations"> | null;
  /** The GitHub query failed or isn't available (local mode without the app): skip the step. */
  githubUnavailable?: boolean;
  devices?: ReadonlyArray<Pick<PairedDevice, "kind" | "revokedAt" | "ownerUserId" | "access">>;
  userId?: string;
  subscription?: SubscriptionInputs;
  /** Threads this person created (the sidebar's own list). */
  myThreads?: ReadonlyArray<Pick<Thread, "id">>;
  /** The local single-user mode: its own computer is already the device. */
  localMode?: boolean;
}

export interface SubscriptionInputs {
  gateway?: Pick<GatewayRelayStatus, "magpieReachable"> | null;
  quotas?: ReadonlyArray<Pick<QuotaStatus, "source" | "provider" | "authState" | "connected">>;
  models?: ReadonlyArray<Pick<ModelCatalogEntry, "routeKind" | "unavailable" | "signedOut">>;
}

/** A usable device: not revoked; a personal one must be mine (the server already hides others'). */
export function hasUsableDevice(
  devices: SetupInputs["devices"],
  userId?: string,
): boolean {
  return (devices ?? []).some(
    (d) => !d.revokedAt && d.kind !== "pool" && (d.access === "selected" || d.access === "shared" || !d.ownerUserId || !userId || d.ownerUserId === userId),
  );
}

/** Magpie answers for this person (the relay found it on one of their devices). */
export function magpieAvailable(sub: SubscriptionInputs | undefined): boolean {
  if (!sub) return false;
  if (sub.gateway?.magpieReachable) return true;
  return (sub.quotas ?? []).some((q) => q.source === "magpie" || q.provider === "magpie");
}

/**
 * The person can run on a plan they pay for: Magpie, or a subscription they connected (Connect on
 * a found CLI login, or a web sign-in). Official credits and API keys don't count: this step is
 * about their plans.
 */
export function subscriptionReady(sub: SubscriptionInputs | undefined): boolean {
  if (!sub) return false;
  if (magpieAvailable(sub)) return true;
  const connectedQuota = (sub.quotas ?? []).some(
    (q) => q.source !== "magpie" && q.connected !== false && q.authState === "subscription",
  );
  if (connectedQuota) return true;
  return (sub.models ?? []).some(
    (m) => (m.routeKind === "subscription" || m.routeKind === "magpie") && !m.unavailable && !m.signedOut,
  );
}

export function resolveSetupProgress(input: SetupInputs, loaded: { github: boolean; devices: boolean; subscription: boolean; threads: boolean }): SetupProgress {
  const githubOffered = !input.githubUnavailable && Boolean(input.github?.appConfigured);
  const steps: SetupStep[] = [];
  if (githubOffered) {
    steps.push({
      id: "github",
      order: 10,
      label: "Connect GitHub",
      action: "Connect GitHub",
      done: (input.github?.installations?.length ?? 0) > 0,
    });
  }
  steps.push({
    id: "device",
    order: 20,
    label: "Set up a device",
    action: "Add a device",
    done: Boolean(input.localMode) || hasUsableDevice(input.devices, input.userId),
  });
  steps.push({
    id: "subscription",
    order: 30,
    label: "Use your subscription",
    action: "Set up Magpie",
    done: subscriptionReady(input.subscription),
  });
  steps.push({
    id: "thread",
    order: 40,
    label: "Start your first thread",
    action: "Start a thread",
    done: (input.myThreads?.length ?? 0) > 0,
  });
  return {
    ...tallySteps(steps),
    ready: (loaded.github || input.githubUnavailable === true) && loaded.devices && loaded.subscription && loaded.threads,
  };
}

export function tallySteps(steps: SetupStep[]): SetupProgress {
  const next = steps.find((s) => !s.done) ?? null;
  return { ready: true, steps, done: steps.filter((s) => s.done).length, total: steps.length, next, complete: next === null };
}

/**
 * The workspace used one shared GitHub connection before access became personal (TON-371), and this
 * person hasn't connected their own yet: they get that one step instead of the whole checklist.
 */
export function needsOwnGitHub(
  github: Pick<GitHubIntegration, "appConfigured" | "workspaceUsedApp" | "needsUserAuth"> | null | undefined,
): boolean {
  return Boolean(github?.appConfigured && github.workspaceUsedApp && github.needsUserAuth);
}

/** The Magpie guide's first step (brief §5): no device yet → Desktop/CLI first; else install Magpie. */
export type MagpieGuideStage = "device" | "install" | "found";

export function magpieGuideStage(input: { hasDevice: boolean; magpieFound: boolean }): MagpieGuideStage {
  if (input.magpieFound) return "found";
  return input.hasDevice ? "install" : "device";
}

/** Official Magpie links and install lines (from its README, brief §5). */
export const MAGPIE_LINKS = {
  website: "https://usemagpie.ai",
  docs: "https://usemagpie.ai/docs/start",
  docker: "https://usemagpie.ai/docs/docker",
  repository: "https://github.com/yetone/magpie",
  releases: "https://github.com/yetone/magpie-releases/releases/latest",
} as const;

export const MAGPIE_INSTALL_COMMAND = "curl -fsSL https://usemagpie.ai/install.sh | sh";
export const MAGPIE_GO_INSTALL_COMMAND = "go install github.com/yetone/magpie@latest";
