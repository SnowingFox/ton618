import type { EffortLevel, HarnessId } from "./blocks";

export type ModelRouteKind =
  | "subscription"
  | "magpie"
  | "byok"
  | "builtin"
  | "official";

export interface ModelPricing {
  inputPer1M?: number;
  outputPer1M?: number;
  cacheReadPer1M?: number;
  cacheWritePer1M?: number;
}

export interface ModelCatalogEntry {
  id: string;
  key: string;
  name: string;
  provider: string;
  routeId: string;
  routeKind: ModelRouteKind;
  routeLabel: string;
  routeScope?: "personal" | "workspace";
  harnesses: HarnessId[];
  contextWindow: number;
  maxOutputTokens?: number;
  efforts: EffortLevel[];
  supportsFast?: boolean;
  pricing?: ModelPricing;
  featured?: boolean;
  badge?: string;
  providerModelId?: string;
  older?: boolean;
  /** Company that makes the model (`anthropic`, `openai`, `xai`, `moonshotai`, `zai`, `deepseek`, `google`, `qwen`, `minimax`). */
  maker?: string;
  /** The model can also run on the user's own key from its maker. */
  byok?: boolean;
  /**
   * Hint that the route can't run right now (no connection, Official gateway unconfigured).
   * Never shown in pickers (every model is selectable; the turn fails at run time with an
   * actionable error). Only used to prefer a runnable default.
   */
  unavailable?: boolean;
  /** Why the route can't run ("Official gateway not configured"); settings only. */
  unavailableReason?: string;
  /**
   * Machine form of the reason (TON-144): "not_connected" (a CLI subscription found on a device
   * that this user hasn't connected), "signed_out", "official_unavailable". Pickers list these
   * entries muted with the reason and don't let them be picked.
   */
  unavailableCode?: "not_connected" | "signed_out" | "official_unavailable" | string;
  /** What fixes an unavailable route (Settings → Models deep link). */
  connect?: ModelConnectTarget;
  /**
   * A subscription whose CLI is installed but signed out on the caller's computer (and no web
   * sign-in). Pickers don't offer it; a thread already on it still resolves its model.
   */
  signedOut?: boolean;
  /** Tiered pricing detail ("Above 272K context: $16.00 in / $60.00 out"). */
  priceNote?: string;
}

/** Settings → Models deep link a disabled catalog entry points at. */
export type ModelConnectTarget = "official" | "codex" | "claude";

/** A user-level subscription signed in on the web, reused by every thread, bot and subagent. */
export type ModelConnectionProvider = "codex" | "claude";

export interface ModelConnection {
  id: string;
  provider: ModelConnectionProvider;
  label: string;
  accountLabel?: string;
  planType?: string;
  status: "connected" | "needs_reconnect";
  lastError?: string;
  expiresAt?: string;
  createdAt: string;
  updatedAt: string;
}

export type CodexDeviceStatus = "pending" | "connected" | "expired" | "denied" | "error";

/** An OpenAI device-code sign-in for a Codex (ChatGPT) subscription. */
export interface CodexDeviceSession {
  sessionId: string;
  status: CodexDeviceStatus;
  userCode: string;
  verificationUrl: string;
  /** Poll cadence in seconds. */
  interval: number;
  expiresAt: string;
  message?: string;
  connection?: ModelConnection;
}

export interface QuotaWindow {
  id: string;
  label: string;
  windowMinutes?: number;
  usedPercent: number;
  leftPercent: number;
  resetsAt?: string;
  status?: string;
  limitedModel?: string;
}

export type QuotaSource = "magpie" | "cli" | "live";

export type QuotaAuthState =
  | "subscription"
  | "api_key"
  | "signed_out"
  | "missing"
  | "unknown";

export interface QuotaStatus {
  targetId: string;
  nodeId: string;
  provider: string;
  source: QuotaSource;
  authState: QuotaAuthState;
  planTier?: string;
  accountLabel?: string;
  balance?: string;
  windows: QuotaWindow[];
  probedAt?: string;
  updatedAt: string;
  /**
   * TON-144/146: whether the caller connected this subscription (clicked Connect, or has a web
   * sign-in). A CLI login found on a device is `false` until then: shown as "Found on <device>",
   * never used. Absent on older servers (treated as connected when signed in).
   */
  connected?: boolean;
}

export interface FavoriteModelSlot {
  modelKey: string;
  routeId: string;
  effort?: EffortLevel;
  fastMode?: boolean;
}

export type ComputerProvider = "chatgpt" | "grok";

export interface SubscriptionComputer {
  id: string;
  name: string;
  local: boolean;
  embedded: boolean;
  online: boolean;
  background: boolean;
  connected: Partial<Record<ComputerProvider, boolean>>;
}

export interface ComputerSignIn {
  sessionId: string;
  status: "pending" | "connected" | "failed" | "done";
  url?: string;
  code?: string;
  message?: string;
}

export interface ComputerAction {
  action: "start" | "disconnect" | "background";
  provider: ComputerProvider;
  nodeId: string;
  background: boolean;
  remote: boolean;
}
