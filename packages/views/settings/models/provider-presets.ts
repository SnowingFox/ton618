import {
  isMaskedSecret,
  type ProviderConfig,
  type ProviderKind,
  type ProviderWireApi,
} from "@ton618/core";

export type ProviderPresetGroup =
  | "subscriptions"
  | "coding_plans"
  | "api_keys";

export type ProviderPresetMode = "subscription" | "endpoint";

export interface ProviderPreset {
  id: string;
  group: ProviderPresetGroup;
  mode: ProviderPresetMode;
  name: string;
  subtitle: string;
  logo: string;
  kind: ProviderKind | string;
  defaultName: string;
  defaultBaseUrl: string;
  defaultWireApi: ProviderWireApi;
  apiKeyPlaceholder?: string;
  apiKeyOptional?: boolean;
  cliLoginCommand?: string;
  subscriptionKey?: string;
  keywords: readonly string[];
}

export interface ProviderPresetGroupMeta {
  id: ProviderPresetGroup;
  label: string;
}

export const PROVIDER_PRESET_GROUPS: readonly ProviderPresetGroupMeta[] = [
  { id: "subscriptions", label: "Subscriptions & Local" },
  { id: "coding_plans", label: "Coding plans" },
  { id: "api_keys", label: "API keys & Custom endpoints" },
];

export const PROVIDER_PRESETS: readonly ProviderPreset[] = [
  // Subscriptions & Local
  {
    id: "codex",
    group: "subscriptions",
    mode: "subscription",
    name: "ChatGPT",
    subtitle: "Codex on your computer",
    logo: "codex",
    kind: "openai",
    defaultName: "OpenAI",
    defaultBaseUrl: "https://api.openai.com/v1",
    defaultWireApi: "responses",
    apiKeyPlaceholder: "sk-…",
    cliLoginCommand: "codex login",
    subscriptionKey: "codex",
    keywords: ["codex", "chatgpt", "openai", "subscription", "plus", "pro", "device", "code"],
  },
  {
    id: "claude",
    group: "subscriptions",
    mode: "subscription",
    name: "Claude",
    subtitle: "Use Claude Code on your computer",
    logo: "claude",
    kind: "anthropic",
    defaultName: "Anthropic",
    defaultBaseUrl: "https://api.anthropic.com",
    defaultWireApi: "anthropic_messages",
    apiKeyPlaceholder: "sk-ant-…",
    cliLoginCommand: "claude auth login",
    subscriptionKey: "claude",
    keywords: ["claude", "anthropic", "subscription", "max", "pro", "cli"],
  },
  {
    id: "grok",
    group: "subscriptions",
    mode: "subscription",
    name: "Grok",
    subtitle: "SuperGrok or X Premium · OpenCode",
    logo: "xai",
    kind: "xai",
    defaultName: "Grok",
    defaultBaseUrl: "https://api.x.ai/v1",
    defaultWireApi: "chat_completions",
    subscriptionKey: "grok",
    keywords: ["grok", "supergrok", "x premium", "opencode", "xai"],
  },
  {
    id: "opencode",
    group: "subscriptions",
    mode: "subscription",
    name: "OpenCode",
    subtitle: "Local CLI",
    logo: "opencode",
    kind: "opencode",
    defaultName: "OpenCode Go",
    defaultBaseUrl: "https://opencode.ai/zen/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    cliLoginCommand: "opencode auth login",
    subscriptionKey: "opencode",
    keywords: ["opencode", "local", "cli", "acp", "subscription"],
  },
  {
    id: "magpie",
    group: "subscriptions",
    mode: "endpoint",
    name: "Magpie",
    subtitle: "127.0.0.1:3425",
    logo: "magpie",
    kind: "magpie",
    defaultName: "Magpie",
    defaultBaseUrl: "http://127.0.0.1:3425/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "Optional local gateway token",
    apiKeyOptional: true,
    keywords: ["magpie", "local", "gateway", "relay", "127.0.0.1"],
  },

  // Coding plans
  {
    id: "opencode-go",
    group: "coding_plans",
    mode: "endpoint",
    name: "OpenCode Go",
    subtitle: "opencode.ai",
    logo: "opencode",
    kind: "openai_compatible",
    defaultName: "OpenCode Go",
    defaultBaseUrl: "https://opencode.ai/zen/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    keywords: ["opencode", "go", "zen", "coding", "plan"],
  },
  {
    id: "glm-coding",
    group: "coding_plans",
    mode: "endpoint",
    name: "GLM Coding Plan",
    subtitle: "api.z.ai",
    logo: "zai",
    kind: "zai",
    defaultName: "GLM Coding Plan",
    defaultBaseUrl: "https://api.z.ai/api/coding/paas/v4",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "Enter Z.ai API key",
    keywords: ["glm", "zai", "z.ai", "zhipu", "coding", "plan"],
  },
  {
    id: "kimi-code",
    group: "coding_plans",
    mode: "endpoint",
    name: "Kimi Code",
    subtitle: "api.kimi.ai",
    logo: "kimi",
    kind: "kimi",
    defaultName: "Kimi Code",
    defaultBaseUrl: "https://api.kimi.ai/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-kimi-…",
    keywords: ["kimi", "moonshot", "coding", "plan"],
  },
  {
    id: "deepseek",
    group: "coding_plans",
    mode: "endpoint",
    name: "DeepSeek",
    subtitle: "api.deepseek.com",
    logo: "deepseek",
    kind: "deepseek",
    defaultName: "DeepSeek",
    defaultBaseUrl: "https://api.deepseek.com/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    keywords: ["deepseek", "coder", "reasoner"],
  },
  {
    id: "ollama",
    group: "coding_plans",
    mode: "endpoint",
    name: "Ollama",
    subtitle: "127.0.0.1:11434",
    logo: "custom",
    kind: "ollama",
    defaultName: "Ollama",
    defaultBaseUrl: "http://127.0.0.1:11434/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "Optional (local server)",
    apiKeyOptional: true,
    keywords: ["ollama", "local", "llama", "qwen", "11434"],
  },

  // API keys & Custom endpoints
  {
    id: "anthropic",
    group: "api_keys",
    mode: "endpoint",
    name: "Anthropic",
    subtitle: "api.anthropic.com",
    logo: "anthropic",
    kind: "anthropic",
    defaultName: "Anthropic",
    defaultBaseUrl: "https://api.anthropic.com",
    defaultWireApi: "anthropic_messages",
    apiKeyPlaceholder: "sk-ant-…",
    keywords: ["anthropic", "claude", "api", "key", "messages"],
  },
  {
    id: "openai",
    group: "api_keys",
    mode: "endpoint",
    name: "OpenAI",
    subtitle: "api.openai.com",
    logo: "openai",
    kind: "openai",
    defaultName: "OpenAI",
    defaultBaseUrl: "https://api.openai.com/v1",
    defaultWireApi: "responses",
    apiKeyPlaceholder: "sk-…",
    keywords: ["openai", "gpt", "responses", "api", "key"],
  },
  {
    id: "openrouter",
    group: "api_keys",
    mode: "endpoint",
    name: "OpenRouter",
    subtitle: "openrouter.ai",
    logo: "openrouter",
    kind: "openrouter",
    defaultName: "OpenRouter",
    defaultBaseUrl: "https://openrouter.ai/api/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-or-v1-…",
    keywords: ["openrouter", "router", "aggregator", "api", "key"],
  },
  {
    id: "google",
    group: "api_keys",
    mode: "endpoint",
    name: "Google",
    subtitle: "generativelanguage.googleapis.com",
    logo: "google",
    kind: "google",
    defaultName: "Google",
    defaultBaseUrl: "https://generativelanguage.googleapis.com/v1beta/openai",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "AIza…",
    keywords: ["google", "gemini", "vertex", "aistudio", "api", "key"],
  },
  {
    id: "xai",
    group: "api_keys",
    mode: "endpoint",
    name: "xAI",
    subtitle: "api.x.ai",
    logo: "xai",
    kind: "xai",
    defaultName: "xAI",
    defaultBaseUrl: "https://api.x.ai/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "xai-…",
    keywords: ["xai", "grok", "api", "key"],
  },
  {
    id: "moonshot",
    group: "api_keys",
    mode: "endpoint",
    name: "Moonshot AI (Kimi)",
    subtitle: "api.moonshot.ai",
    logo: "kimi",
    kind: "kimi",
    defaultName: "Moonshot AI",
    defaultBaseUrl: "https://api.moonshot.ai/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    keywords: ["moonshot", "kimi", "k3", "api", "key"],
  },
  {
    id: "zai",
    group: "api_keys",
    mode: "endpoint",
    name: "Z.ai (GLM)",
    subtitle: "api.z.ai",
    logo: "zai",
    kind: "zai",
    defaultName: "Z.ai",
    defaultBaseUrl: "https://api.z.ai/api/paas/v4",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "Enter Z.ai API key",
    keywords: ["zai", "z.ai", "glm", "zhipu", "api", "key"],
  },
  {
    id: "qwen",
    group: "api_keys",
    mode: "endpoint",
    name: "Qwen (Alibaba Cloud)",
    subtitle: "dashscope-intl.aliyuncs.com",
    logo: "qwen",
    kind: "openai_compatible",
    defaultName: "Qwen",
    defaultBaseUrl: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    keywords: ["qwen", "alibaba", "dashscope", "tongyi", "api", "key"],
  },
  {
    id: "minimax",
    group: "api_keys",
    mode: "endpoint",
    name: "MiniMax",
    subtitle: "api.minimax.io",
    logo: "minimax",
    kind: "openai_compatible",
    defaultName: "MiniMax",
    defaultBaseUrl: "https://api.minimax.io/v1",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "Enter MiniMax API key",
    keywords: ["minimax", "m4", "api", "key"],
  },
  {
    id: "custom",
    group: "api_keys",
    mode: "endpoint",
    name: "Custom endpoint",
    subtitle: "OpenAI / Anthropic compatible",
    logo: "custom",
    kind: "custom",
    defaultName: "Custom endpoint",
    defaultBaseUrl: "",
    defaultWireApi: "chat_completions",
    apiKeyPlaceholder: "sk-…",
    apiKeyOptional: true,
    keywords: ["custom", "byok", "proxy", "gateway", "compatible", "endpoint"],
  },
];

export const WIRE_API_OPTIONS: readonly {
  value: ProviderWireApi;
  label: string;
}[] = [
  { value: "chat_completions", label: "Chat completions" },
  { value: "responses", label: "Responses" },
  { value: "anthropic_messages", label: "Anthropic messages" },
];

export function wireApiLabel(wire?: string): string {
  switch (wire) {
    case "chat_completions":
      return "Chat completions";
    case "responses":
      return "Responses";
    case "anthropic_messages":
      return "Anthropic messages";
    default:
      return wire || "Chat completions";
  }
}

// Magpie also has a URL form, but it belongs to the personal relay flow.
export const WORKSPACE_PRESETS = PROVIDER_PRESETS.filter(
  (preset) => preset.mode === "endpoint" && preset.group !== "subscriptions",
).sort((a, b) => Number(b.id === "custom") - Number(a.id === "custom"));

export function filterProviderPresets(
  query: string,
  presets: readonly ProviderPreset[] = PROVIDER_PRESETS,
): ProviderPreset[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...presets];
  return presets.filter((preset) => {
    if (preset.name.toLowerCase().includes(q)) return true;
    if (preset.subtitle.toLowerCase().includes(q)) return true;
    if (preset.kind.toLowerCase().includes(q)) return true;
    if (preset.id.toLowerCase().includes(q)) return true;
    return preset.keywords.some((kw) => kw.toLowerCase().includes(q));
  });
}

export interface GroupedProviderPresets {
  id: ProviderPresetGroup;
  label: string;
  items: ProviderPreset[];
}

export function groupProviderPresets(
  presets: readonly ProviderPreset[],
): GroupedProviderPresets[] {
  return PROVIDER_PRESET_GROUPS.map((group) => ({
    ...group,
    items: presets.filter((p) => p.group === group.id),
  })).filter((g) => g.items.length > 0);
}

export interface HeaderRow {
  id: string;
  key: string;
  value: string;
  /**
   * The row holds a saved value the server only returns masked ("••••wxyz"). It is sent
   * back unchanged (the server keeps the stored value) until the user replaces it.
   */
  saved?: boolean;
}

export function headersListToRecord(
  entries: readonly { key: string; value: string }[],
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const entry of entries) {
    const k = entry.key.trim();
    if (!k) continue;
    out[k] = entry.value.trim();
  }
  return out;
}

export function recordToHeadersList(
  headers?: Record<string, string>,
): HeaderRow[] {
  if (!headers) return [];
  return Object.entries(headers).map(([key, value], idx) => ({
    id: `hdr-${idx}-${key}`,
    key,
    value,
    ...(isMaskedSecret(value) ? { saved: true } : {}),
  }));
}

export interface ConnectionCheckFields {
  kind: string;
  baseUrl: string;
  wireApi: ProviderWireApi;
  apiKey: string;
  clearApiKey?: boolean;
  headers: readonly { key: string; value: string }[];
}

/**
 * Canonical credential fingerprint used to gate Connect / Save.
 * Changing display name or toggling selected models does not alter the fingerprint;
 * editing endpoint URL, API format, API key, clearApiKey, or headers does.
 */
export function connectionCheckFingerprint(
  fields: ConnectionCheckFields,
): string {
  const normalizedHeaders = fields.headers
    .map((h) => [h.key.trim(), h.value.trim()] as const)
    .filter(([k]) => k.length > 0)
    .sort(([a], [b]) => a.toLowerCase().localeCompare(b.toLowerCase()));

  return JSON.stringify({
    kind: fields.kind.trim().toLowerCase(),
    baseUrl: fields.baseUrl.trim().replace(/\/+$/, ""),
    wireApi: fields.wireApi,
    apiKey: fields.apiKey.trim(),
    clearApiKey: Boolean(fields.clearApiKey),
    headers: normalizedHeaders,
  });
}

/**
 * Merges discovered and manually entered model IDs while preserving order and deduplicating.
 */
export function mergeModels(
  existing: readonly string[],
  incoming: readonly string[],
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of [...existing, ...incoming]) {
    const id = raw.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

export function formatHostFromUrl(rawUrl?: string): string {
  const trimmed = rawUrl?.trim();
  if (!trimmed) return "";
  try {
    return new URL(trimmed).host;
  } catch {
    return trimmed.replace(/^https?:\/\//i, "").split("/")[0] ?? trimmed;
  }
}

export function findPresetForProvider(
  prov: Pick<ProviderConfig, "kind" | "baseUrl" | "name">,
): ProviderPreset | undefined {
  const host = formatHostFromUrl(prov.baseUrl).toLowerCase();
  if (host.includes("opencode.ai")) {
    return PROVIDER_PRESETS.find((p) => p.id === "opencode-go");
  }
  const byKind = PROVIDER_PRESETS.find(
    (p) => p.mode === "endpoint" && p.kind === prov.kind,
  );
  return byKind ?? PROVIDER_PRESETS.find((p) => p.id === "custom");
}
