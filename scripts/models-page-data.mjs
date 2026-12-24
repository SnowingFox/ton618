const endpoint = (id, name, kind, scope, baseUrl, models) => ({
  id, name, kind, scope, baseUrl, models, routeKind: "byok", enabled: true, hasApiKey: true,
});

export function modelsData(role = "admin") {
  const workspace = { id: "ws", name: "Acme", kind: "team", role };
  const providers = [
    endpoint("mine", "OpenRouter", "openrouter", "personal", "https://openrouter.ai/api/v1", ["glm-5", "kimi-k2"]),
    endpoint("team", "OpenAI", "openai", "workspace", "https://api.openai.com/v1", ["gpt-6.3-astra", "gpt-6.2", "gpt-6.1"]),
    endpoint("research", "DeepSeek", "deepseek", "workspace", "https://api.deepseek.com", ["deepseek-chat", "deepseek-reasoner"]),
    endpoint("relay", "Magpie", "magpie", "workspace", "https://relay.acme.test/v1", ["gpt-6.3-astra", "claude-opus-5-5"]),
  ];
  return {
    "/api/auth/me": { userId: "u", name: "Lee Park", kind: "user", role, activeWorkspaceId: "ws", workspaces: [workspace] },
    "/api/billing/account": { plan: { name: "Team" }, balanceMicros: 17000000 },
    "/api/workspaces": [workspace],
    "/api/bootstrap": { workspace, user: { id: "u" } },
    "/api/providers": providers,
    "/api/quotas": ["claude", "codex"].map((provider, i) => ({
      provider, accountLabel: "lee@example.com", source: "cli", authState: "subscription", connected: true,
      planTier: i ? "Pro" : "Max", windows: ["5h", "7d"].map((id, j) => ({
        id, label: id, leftPercent: [[82, 64], [55, 91]][i][j], resetsAt: new Date(Date.now() + (j ? 50 : 2 + i) * 3600000).toISOString(),
      })),
    })),
    "/api/gateway/status": { magpieReachable: false, officialOff: true },
    "/api/models": providers.flatMap((p) => p.models.map((key) => ({
      id: p.id + key, name: key, key, routeKind: p.routeKind, routeId: p.id, routeScope: p.scope, routeLabel: p.name, provider: p.kind, harnesses: ["opencode"],
    }))),
  };
}
