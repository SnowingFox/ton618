import type { ApiKeyScope } from "@ton618/core";

export const API_KEY_SCOPE_OPTIONS: readonly {
  id: ApiKeyScope;
  label: string;
  description: string;
}[] = [
  { id: "gateway", label: "Model gateway", description: "Call models through /gateway/official." },
  { id: "threads", label: "Threads", description: "Start threads and send messages." },
  { id: "machines", label: "Devices", description: "Create, wake and sleep cloud devices." },
  { id: "read", label: "Read only", description: "Read projects, threads and usage." },
  { id: "admin", label: "Admin", description: "Billing, members and audit logs." },
  { id: "*", label: "Full access", description: "Everything this workspace allows." },
];

export const API_KEY_EXPIRY_OPTIONS: readonly { label: string; days: number | null }[] = [
  { label: "30 days", days: 30 },
  { label: "90 days", days: 90 },
  { label: "1 year", days: 365 },
  { label: "Never", days: null },
];

const SCOPE_LABEL: Record<string, string> = Object.fromEntries(
  API_KEY_SCOPE_OPTIONS.map((o) => [o.id, o.label]),
);

/** "*" covers every scope, so it stands alone; otherwise keep the canonical order. */
export function normalizeScopes(scopes: readonly ApiKeyScope[]): ApiKeyScope[] {
  if (scopes.includes("*")) return ["*"];
  const order = API_KEY_SCOPE_OPTIONS.map((o) => o.id);
  return [...new Set(scopes)].sort((a, b) => order.indexOf(a) - order.indexOf(b));
}

export function formatScopes(scopes: readonly ApiKeyScope[] | undefined): string {
  if (!scopes || scopes.length === 0) return "No scopes";
  return normalizeScopes(scopes)
    .map((s) => SCOPE_LABEL[s] ?? s)
    .join(", ");
}

export function gatewayBaseUrls(serverUrl: string): { label: string; url: string }[] {
  const base = `${serverUrl.replace(/\/+$/, "")}/gateway/official`;
  return [
    { label: "Anthropic base URL", url: base },
    { label: "OpenAI base URL", url: `${base}/v1` },
  ];
}

export function gatewayCurlSnippet(serverUrl: string): string {
  const base = serverUrl.replace(/\/+$/, "");
  return [
    `curl ${base}/gateway/official/v1/messages \\`,
    `  -H "Authorization: Bearer ton_sk_…" \\`,
    `  -H "content-type: application/json" \\`,
    `  -d '{"model":"deepseek/deepseek-v4.1-flash-1214","max_tokens":256,"messages":[{"role":"user","content":"Hello"}]}'`,
  ].join("\n");
}
