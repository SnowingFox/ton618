import type {
  EffortLevel,
  HarnessId,
  ModelCatalogEntry,
  ThreadStatus,
} from "@ton618/core";
import { formatDuration } from "@ton618/ui";

export const HARNESS_META: Record<
  HarnessId,
  { label: string; shortLabel: string; description: string }
> = {
  "claude-code": {
    label: "Claude Code",
    shortLabel: "Claude",
    description: "Anthropic CLI agent with streaming tools & plans",
  },
  codex: {
    label: "Codex",
    shortLabel: "Codex",
    description: "OpenAI Codex CLI with sandboxed execution",
  },
  opencode: {
    label: "OpenCode",
    shortLabel: "OpenCode",
    description: "Multi-provider open-source coding agent",
  },
};

export const HARNESS_ORDER: readonly HarnessId[] = [
  "claude-code",
  "codex",
  "opencode",
];

export function getHarnessLabel(harness: HarnessId | string): string {
  if (harness in HARNESS_META) {
    return HARNESS_META[harness as HarnessId].label;
  }
  return harness;
}

export function getEffortLabel(effort?: EffortLevel | string): string {
  switch (effort) {
    case "low":
      return "Low";
    case "medium":
      return "Medium";
    case "high":
      return "High";
    case "xhigh":
      return "Extra High";
    case "max":
      return "Max";
    default:
      return "High";
  }
}

export function getEffortShortLabel(effort?: EffortLevel | string): string {
  switch (effort) {
    case "low":
      return "Low";
    case "medium":
      return "Med";
    case "high":
      return "High";
    case "xhigh":
      return "XHigh";
    case "max":
      return "Max";
    default:
      return "High";
  }
}

export function formatContextWindow(tokens?: number): string {
  if (!tokens || tokens <= 0) return "—";
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000;
    return Number.isInteger(m) ? `${m}M` : `${m.toFixed(1)}M`;
  }
  if (tokens >= 1_000) {
    return `${Math.round(tokens / 1_000)}K`;
  }
  return String(tokens);
}

export function formatTokens(count?: number): string {
  if (count === undefined || count === null) return "0";
  if (count >= 1_000_000) return `${(count / 1_000_000).toFixed(1)}M`;
  if (count >= 1_000) return `${(count / 1_000).toFixed(1)}k`;
  return String(count);
}

export function formatPricePer1M(
  inputPer1M?: number,
  outputPer1M?: number,
): string | null {
  if (inputPer1M === undefined && outputPer1M === undefined) return null;
  const fmt = (n?: number) => {
    if (n === undefined) return "—";
    if (n === 0) return "$0";
    return n < 1 ? `$${n.toFixed(2)}` : `$${Number(n.toFixed(2))}`;
  };
  return `${fmt(inputPer1M)} / ${fmt(outputPer1M)}`;
}

export function formatCostUsd(cost?: number): string {
  if (cost === undefined || cost === null) return "$0.00";
  if (cost < 0.01 && cost > 0) return `<$0.01`;
  return `$${cost.toFixed(2)}`;
}

/** Static duration label; delegates to the shared `formatDuration` ("1m 0s", "1h 0m"). */
export function formatDurationMs(ms?: number): string {
  if (ms === undefined || ms < 0) return "";
  return formatDuration(ms);
}

export function formatElapsedClock(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return `${mins}:${secs.toString().padStart(2, "0")}`;
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 60) return "now";
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}d`;
  return new Date(ts).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
  });
}

export function formatRelativeTimeAgo(iso?: string): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 60) return "just now";
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}d ago`;
  return new Date(ts).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
  });
}

export function resolveModelProviderLogo(
  model: Pick<ModelCatalogEntry, "provider" | "routeId" | "routeKind" | "routeLabel">,
): string {
  const p = model.provider.toLowerCase();
  if (p.includes("anthropic") || p.includes("claude")) return "anthropic";
  if (p.includes("openai") || p.includes("gpt") || p.includes("codex")) return "openai";
  if (p.includes("deepseek")) return "deepseek";
  if (p.includes("google") || p.includes("gemini")) return "google";
  if (p.includes("zai") || p.includes("z.ai") || p.includes("glm")) return "zai";
  if (p.includes("openrouter")) return "openrouter";
  if (p.includes("magpie") || model.routeKind === "magpie") return "magpie";
  if (p.includes("cursor")) return "cursor";
  return p || "custom";
}

export function resolveRouteLogo(
  routeKind: string,
  routeId?: string,
  provider?: string,
): string {
  const id = (routeId ?? "").toLowerCase();
  if (routeKind === "magpie" || id.includes("magpie")) return "magpie";
  if (id.includes("openrouter")) return "openrouter";
  if (id.includes("codex")) return "codex";
  if (id.includes("claude")) return "claude-code";
  if (id.includes("opencode")) return "opencode";
  if (provider) return provider.toLowerCase();
  return "custom";
}

/**
 * Thread status presentation. The default theme is monochrome, so status dots
 * only use neutral ink, green (done/online) or red (error): running is a soft
 * pulsing graphite dot, anything that needs the user is solid ink.
 */
export function getThreadStatusMeta(status: ThreadStatus): {
  label: string;
  dotClass: string;
  pulse: boolean;
  /** "working" → shimmer/pulse; "needs-you" → solid ink; "error" → red. */
  tone: "working" | "needs-you" | "error" | "idle";
} {
  switch (status) {
    case "running":
      return {
        label: "Working",
        dotClass: "bg-muted-foreground-1",
        pulse: true,
        tone: "working",
      };
    case "awaiting_approval":
      return {
        label: "Needs approval",
        dotClass: "bg-foreground",
        pulse: false,
        tone: "needs-you",
      };
    case "awaiting_plan":
      return {
        label: "Plan review",
        dotClass: "bg-foreground",
        pulse: false,
        tone: "needs-you",
      };
    case "awaiting_question":
      return {
        label: "Question",
        dotClass: "bg-foreground",
        pulse: false,
        tone: "needs-you",
      };
    case "error":
      return {
        label: "Error",
        dotClass: "bg-destructive",
        pulse: false,
        tone: "error",
      };
    case "archived":
      return {
        label: "Archived",
        dotClass: "bg-muted-foreground-3",
        pulse: false,
        tone: "idle",
      };
    case "idle":
    default:
      return {
        label: "Idle",
        dotClass: "bg-muted-foreground-3",
        pulse: false,
        tone: "idle",
      };
  }
}

export function compactPath(path?: string): string {
  if (!path) return "";
  return path.replace(/^\/Users\/[^/]+/, "~").replace(/^\/home\/[^/]+/, "~");
}

/**
 * Brand logo for a model row: looks at the model name/key first (Grok, MiniMax,
 * Gemini served via Cursor/OpenRouter still get their own logo), then the provider.
 */
/** Catalog `maker` ids (Official route, Capy-style `maker/model`) → logo / brand keys. */
const MAKER_BRANDS: Record<string, string> = {
  anthropic: "anthropic",
  openai: "openai",
  google: "google",
  deepseek: "deepseek",
  xai: "grok",
  moonshotai: "kimi",
  moonshot: "kimi",
  zai: "zai",
  qwen: "qwen",
  minimax: "minimax",
  mistral: "mistral",
};

export function resolveModelBrandLogo(
  model: Pick<
    ModelCatalogEntry,
    "key" | "name" | "provider" | "routeId" | "routeKind" | "routeLabel"
  > & { maker?: string },
): string {
  const maker = model.maker?.trim().toLowerCase();
  if (maker) return MAKER_BRANDS[maker] ?? maker;
  const hay = `${model.name} ${model.key.split("/").pop() ?? ""}`.toLowerCase();
  if (hay.includes("claude")) return "anthropic";
  if (/\bgpt|\bo\d|codex/.test(hay)) return "openai";
  if (hay.includes("gemini")) return "google";
  if (hay.includes("deepseek")) return "deepseek";
  if (hay.includes("grok")) return "grok";
  if (hay.includes("minimax")) return "minimax";
  if (hay.includes("qwen")) return "qwen";
  if (hay.includes("kimi")) return "kimi";
  if (hay.includes("glm")) return "zai";
  if (hay.includes("mistral")) return "mistral";
  if (hay.includes("composer") || hay.includes("muse")) return "cursor";
  const provider = model.provider.toLowerCase();
  const known = [
    "anthropic",
    "openai",
    "google",
    "deepseek",
    "cursor",
    "openrouter",
    "qwen",
    "kimi",
    "mistral",
    "minimax",
    "zai",
  ];
  if (known.includes(provider)) return provider;
  return resolveModelProviderLogo(model);
}

/** Compact context size ("1M", "272K"). */
export function formatContextCompact(tokens?: number): string {
  if (!tokens || tokens <= 0) return "—";
  if (tokens >= 1_000_000) return `${Number((tokens / 1_000_000).toFixed(1))}M`;
  return `${Math.round(tokens / 1_000)}K`;
}

/**
 * Short muted meta that tells routes apart in the model picker: the upstream
 * channel for Magpie keys (`openrouter/claude-opus-5-5` → "openrouter"), "Subscription" for
 * subscription routes, otherwise the route label.
 */
export function getModelRouteMeta(
  model: Pick<ModelCatalogEntry, "key" | "routeKind" | "routeLabel">,
): string {
  if (model.routeKind === "subscription") return "Subscription";
  const slash = model.key.indexOf("/");
  if (model.routeKind === "magpie") {
    return slash > 0 ? model.key.slice(0, slash) : "Magpie";
  }
  return model.routeLabel;
}

/** Compact effort label for the composer trigger ("High", "XHigh", "Max"). */
export function getEffortTriggerLabel(effort?: EffortLevel | string): string {
  return effort === "xhigh" ? "XHigh" : getEffortLabel(effort);
}

/** Compact USD per-1M price ("$4", "$0.10", "$1.25"). */
export function formatUsdPer1M(value?: number): string {
  if (value === undefined || value === null || Number.isNaN(value)) return "—";
  if (value === 0) return "Free";
  // A price under a cent keeps its digits: "$0.003" is not "$0".
  return `$${Number.isInteger(value) ? value : Number(value < 0.01 ? value.toPrecision(2) : value.toFixed(2))}`;
}
