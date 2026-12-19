import type {
  ModelCatalogEntry,
  ModelRouteKind,
  ProviderConfig,
  QuotaStatus,
  QuotaWindow,
} from "@galaxia/core";
import { resolveModelProviderLogo } from "../../common/format";

// ---------------------------------------------------------------------------
// Model catalog filtering / grouping
// ---------------------------------------------------------------------------

export const PROVIDER_LABELS: Record<string, string> = {
  anthropic: "Anthropic",
  openai: "OpenAI",
  google: "Google",
  deepseek: "DeepSeek",
  cursor: "Cursor",
  openrouter: "OpenRouter",
  zai: "Z.ai",
  xai: "xAI",
  qwen: "Qwen",
  kimi: "Moonshot AI",
  mistral: "Mistral",
  minimax: "MiniMax",
  magpie: "Magpie",
  custom: "Custom",
};

export function providerLabel(key: string): string {
  return PROVIDER_LABELS[key] ?? key.charAt(0).toUpperCase() + key.slice(1);
}

const KNOWN_PROVIDER_KEYS: readonly [string, string][] = [
  ["anthropic", "anthropic"],
  ["claude", "anthropic"],
  ["openai", "openai"],
  ["gpt", "openai"],
  ["google", "google"],
  ["gemini", "google"],
  ["deepseek", "deepseek"],
  ["cursor", "cursor"],
  ["openrouter", "openrouter"],
  ["zai", "zai"],
  ["glm", "zai"],
  ["xai", "xai"],
  ["grok", "xai"],
  ["qwen", "qwen"],
  ["kimi", "kimi"],
  ["moonshot", "kimi"],
  ["mistral", "mistral"],
  ["minimax", "minimax"],
];

/** The model's maker (not the route it is reached through). */
export function modelProviderKey(model: ModelCatalogEntry): string {
  const maker = model.maker?.trim().toLowerCase();
  if (maker) {
    for (const [needle, key] of KNOWN_PROVIDER_KEYS) {
      if (maker.includes(needle)) return key;
    }
    return maker;
  }
  const p = model.provider.toLowerCase();
  for (const [needle, key] of KNOWN_PROVIDER_KEYS) {
    if (p.includes(needle)) return key;
  }
  return resolveModelProviderLogo(model);
}

export interface ProviderCount {
  key: string;
  label: string;
  count: number;
}

/** Providers present in the catalog, most models first (ties alphabetical). */
export function countProviders(
  models: readonly ModelCatalogEntry[],
): ProviderCount[] {
  const counts = new Map<string, number>();
  for (const model of models) {
    const key = modelProviderKey(model);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return [...counts.entries()]
    .map(([key, count]) => ({ key, label: providerLabel(key), count }))
    .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
}

export interface ModelFilter {
  provider: string | null;
  query: string;
}

export function filterModels(
  models: readonly ModelCatalogEntry[],
  filter: ModelFilter,
): ModelCatalogEntry[] {
  const q = filter.query.trim().toLowerCase();
  return models.filter((model) => {
    if (filter.provider && modelProviderKey(model) !== filter.provider) {
      return false;
    }
    if (!q) return true;
    return (
      model.name.toLowerCase().includes(q) ||
      model.key.toLowerCase().includes(q) ||
      model.provider.toLowerCase().includes(q) ||
      model.routeLabel.toLowerCase().includes(q)
    );
  });
}

export interface RouteGroup {
  routeId: string;
  routeLabel: string;
  routeKind: ModelRouteKind;
  models: ModelCatalogEntry[];
}

const ROUTE_ORDER: Record<string, number> = {
  subscription: 0,
  magpie: 1,
  byok: 2,
  builtin: 3,
};

/** Group by route (subscriptions first), featured & newer models first inside a group. */
export function groupModelsByRoute(
  models: readonly ModelCatalogEntry[],
): RouteGroup[] {
  const groups = new Map<string, RouteGroup>();
  for (const model of models) {
    let group = groups.get(model.routeId);
    if (!group) {
      group = {
        routeId: model.routeId,
        routeLabel: model.routeLabel,
        routeKind: model.routeKind,
        models: [],
      };
      groups.set(model.routeId, group);
    }
    group.models.push(model);
  }
  for (const group of groups.values()) {
    group.models.sort(
      (a, b) =>
        Number(Boolean(b.featured)) - Number(Boolean(a.featured)) ||
        Number(Boolean(a.older)) - Number(Boolean(b.older)),
    );
  }
  return [...groups.values()].sort(
    (a, b) =>
      (ROUTE_ORDER[a.routeKind] ?? 9) - (ROUTE_ORDER[b.routeKind] ?? 9) ||
      a.routeLabel.localeCompare(b.routeLabel),
  );
}

// ---------------------------------------------------------------------------
// Subscriptions (merge CLI auth + Magpie live windows per provider)
// ---------------------------------------------------------------------------

export interface SubscriptionView {
  key: string;
  label: string;
  logo: string;
  authState: QuotaStatus["authState"] | "missing";
  disconnected?: boolean;
  planTier?: string;
  accountLabel?: string;
  balance?: string;
  windows: QuotaWindow[];
  sources: QuotaStatus["source"][];
  updatedAt?: string;
  /**
   * TON-146 R1: signed in on a device but not connected by this user yet ("Found on <device>",
   * one Connect click). Only set when the server reports `connected: false`.
   */
  found?: boolean;
  /** Nodes whose CLI reported a sign-in, for "Found on <device>". */
  foundNodeIds?: string[];
}

const SUBSCRIPTION_ALIASES: Record<string, string> = {
  claude: "claude",
  "claude-code": "claude",
  anthropic: "claude",
  codex: "codex",
  "codex-cli": "codex",
  openai: "codex",
  chatgpt: "codex",
  magpie: "magpie",
  "magpie-gateway": "magpie",
  opencode: "opencode",
  "open-code": "opencode",
};

export function normalizeDiscoveredProviderKey(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/^subscription:/, "")
    .replace(/^discovered:/, "");
  return SUBSCRIPTION_ALIASES[cleaned] ?? cleaned;
}

export function extractDisconnectedProviderKeys(
  providers: readonly ProviderConfig[],
): Set<string> {
  const out = new Set<string>();
  for (const prov of providers) {
    if (prov.discovered && !prov.enabled) {
      const key = normalizeDiscoveredProviderKey(prov.kind || prov.id);
      if (key) out.add(key);
    }
  }
  return out;
}

const SUBSCRIPTION_META: Record<string, { label: string; logo: string }> = {
  claude: { label: "Claude", logo: "claude" },
  codex: { label: "Codex", logo: "codex" },
  cursor: { label: "Cursor", logo: "cursor" },
  openrouter: { label: "OpenRouter", logo: "openrouter" },
  opencode: { label: "OpenCode", logo: "opencode" },
};

/** CLI probes report the binary name as account label; never show that as an account. */
const NON_ACCOUNT_LABELS = new Set(["claude-code", "codex-cli", "codex", "opencode"]);

const AUTH_RANK: Record<string, number> = {
  subscription: 3,
  api_key: 2,
  signed_out: 1,
  unknown: 0,
  missing: 0,
};

export function mergeSubscriptions(
  quotas: readonly QuotaStatus[],
  disconnectedKeys?: ReadonlySet<string>,
): SubscriptionView[] {
  const byKey = new Map<string, SubscriptionView>();
  // undefined = the server didn't say (older build), so a signed-in CLI reads as Connected.
  const connectedByKey = new Map<string, boolean | undefined>();
  for (const quota of quotas) {
    const raw = quota.provider.toLowerCase();
    const key = SUBSCRIPTION_ALIASES[raw] ?? raw;
    // A server that reports `connected` already decided (TON-144: Disconnect = back to Found);
    // only older servers need the opt-out record to hide the quota.
    if (disconnectedKeys?.has(key) && quota.connected === undefined) {
      continue;
    }
    const meta = SUBSCRIPTION_META[key] ?? {
      label: providerLabel(key),
      logo: key,
    };
    const view =
      byKey.get(key) ??
      ({
        key,
        label: meta.label,
        logo: meta.logo,
        authState: quota.authState,
        windows: [],
        sources: [],
      } satisfies SubscriptionView);

    if ((AUTH_RANK[quota.authState] ?? 0) > (AUTH_RANK[view.authState] ?? 0)) {
      view.authState = quota.authState;
    }
    // Magpie knows the precise plan ("plus") while the CLI only says "ChatGPT".
    if (quota.planTier && (!view.planTier || quota.source === "magpie")) {
      view.planTier = quota.planTier;
    }
    if (
      quota.accountLabel &&
      !NON_ACCOUNT_LABELS.has(quota.accountLabel.toLowerCase())
    ) {
      view.accountLabel = quota.accountLabel;
    }
    if (quota.balance) view.balance = quota.balance;
    if (quota.windows.length > view.windows.length) view.windows = quota.windows;
    if (!view.sources.includes(quota.source)) view.sources.push(quota.source);
    if (!view.updatedAt || quota.updatedAt > view.updatedAt) {
      view.updatedAt = quota.updatedAt;
    }
    connectedByKey.set(key, mergeConnected(connectedByKey.get(key), quota.connected));
    if (
      quota.connected === false &&
      (quota.authState === "subscription" || quota.authState === "api_key") &&
      quota.nodeId
    ) {
      const ids = view.foundNodeIds ?? [];
      if (!ids.includes(quota.nodeId)) view.foundNodeIds = [...ids, quota.nodeId];
    }
    byKey.set(key, view);
  }

  // Signed in somewhere, but no quota says this user connected it: Found, not Connected.
  for (const [key, view] of byKey) {
    const signedIn = view.authState === "subscription" || view.authState === "api_key";
    if (signedIn && connectedByKey.get(key) === false) view.found = true;
    if (!view.found) delete view.foundNodeIds;
  }

  // Ensure explicitly disconnected subscriptions remain visible so users can reconnect in one click.
  if (disconnectedKeys) {
    for (const key of disconnectedKeys) {
      if (key === "magpie" || key === "official") continue;
      if (!byKey.has(key) && !connectedByKey.has(key)) {
        const meta = SUBSCRIPTION_META[key] ?? {
          label: providerLabel(key),
          logo: key,
        };
        byKey.set(key, {
          key,
          label: meta.label,
          logo: meta.logo,
          authState: "missing",
          disconnected: true,
          windows: [],
          sources: [],
        });
      }
    }
  }

  for (const key of ["claude", "codex"]) {
    if (!byKey.has(key)) {
      const meta = SUBSCRIPTION_META[key]!;
      byKey.set(key, {
        key,
        label: meta.label,
        logo: meta.logo,
        authState: "missing",
        disconnected: Boolean(disconnectedKeys?.has(key)),
        windows: [],
        sources: [],
      });
    }
  }

  const order = ["claude", "codex", "opencode"];
  return [...byKey.values()].sort((a, b) => {
    const ia = order.indexOf(a.key);
    const ib = order.indexOf(b.key);
    if (ia !== -1 || ib !== -1) {
      return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
    }
    return a.label.localeCompare(b.label);
  });
}

/**
 * Where a `?connect=<provider>` deep link lands (a thread's "Connect Claude", a picker row):
 * the Found row when this user's login was found on a device (one Connect click, TON-146 R1),
 * otherwise the sign-in sheet.
 */
export function connectDeepLinkTarget(
  subscriptions: readonly Pick<SubscriptionView, "key" | "found" | "disconnected">[],
  provider: string,
): "found_row" | "sheet" {
  return subscriptions.some((s) => s.key === provider && s.found && !s.disconnected)
    ? "found_row"
    : "sheet";
}

/** Any quota saying "connected" wins; otherwise any explicit false; otherwise unknown. */
function mergeConnected(prev: boolean | undefined, next: boolean | undefined): boolean | undefined {
  if (prev === true || next === true) return true;
  if (prev === false || next === false) return false;
  return undefined;
}

/** The one setup state of a subscription row (TON-146 R2). */
export function subscriptionSetupState(
  view: SubscriptionView,
): "connected" | "found" | "signed_out" | "off" | "missing" {
  if (view.disconnected) return "off";
  if (view.found) return "found";
  if (view.authState === "subscription" || view.authState === "api_key") return "connected";
  if (view.authState === "signed_out") return "signed_out";
  return "missing";
}

export function describeSubscription(view: SubscriptionView): string {
  if (view.disconnected) {
    return "Disconnected";
  }
  if (view.found) {
    return view.accountLabel ? `Found · ${view.accountLabel}` : "Found";
  }
  const parts: string[] = [];
  switch (view.authState) {
    case "subscription":
      parts.push(view.planTier ? `${view.planTier} plan` : "Subscription");
      break;
    case "api_key":
      parts.push("API key");
      break;
    case "signed_out":
      parts.push("Signed out");
      break;
    case "missing":
      parts.push("Not connected");
      break;
    default:
      parts.push(view.planTier ?? "Detected");
  }
  if (view.accountLabel) parts.push(view.accountLabel);
  if (view.balance) parts.push(view.balance);
  return parts.join(" · ");
}

/** Compact "used up until 9:19 AM"-style readout when a window is exhausted. */
export function exhaustedUntil(
  windows: readonly QuotaWindow[],
  now = Date.now(),
): string | null {
  const blocked = windows
    .filter((w) => w.leftPercent <= 0 && w.resetsAt)
    .map((w) => Date.parse(w.resetsAt!))
    .filter((ts) => !Number.isNaN(ts) && ts > now)
    .sort((a, b) => b - a)[0];
  if (blocked === undefined) return null;
  return new Date(blocked).toLocaleTimeString(undefined, {
    hour: "numeric",
    minute: "2-digit",
  });
}
