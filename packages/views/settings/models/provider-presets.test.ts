import { describe, expect, test } from "bun:test";
import type { ProviderConfig, QuotaStatus } from "@galaxia/core";
import {
  connectDeepLinkTarget,
  describeSubscription,
  extractDisconnectedProviderKeys,
  mergeSubscriptions,
  normalizeDiscoveredProviderKey,
  subscriptionSetupState,
} from "./model-catalog";
import { foundOnLabel } from "./connections-section";
import {
  PROVIDER_PRESETS,
  connectionCheckFingerprint,
  filterProviderPresets,
  formatHostFromUrl,
  groupProviderPresets,
  headersListToRecord,
  mergeModels,
  recordToHeadersList,
  type ConnectionCheckFields,
} from "./provider-presets";

describe("filterProviderPresets", () => {
  test("returns all presets when query is empty or whitespace", () => {
    expect(filterProviderPresets("")).toHaveLength(PROVIDER_PRESETS.length);
    expect(filterProviderPresets("   ")).toHaveLength(PROVIDER_PRESETS.length);
  });

  test("filters by name, subtitle domain, and keywords case-insensitively", () => {
    const byName = filterProviderPresets("OpenRouter");
    expect(byName.map((p) => p.id)).toEqual(["openrouter"]);

    const byHost = filterProviderPresets("127.0.0.1:11434");
    expect(byHost.map((p) => p.id)).toEqual(["ollama"]);

    const byKeyword = filterProviderPresets("moonshot");
    expect(byKeyword.map((p) => p.id)).toEqual(["kimi-code", "moonshot"]);

    const byMagpie = filterProviderPresets("magpie");
    expect(byMagpie.map((p) => p.id)).toEqual(["magpie"]);
  });

  test("groups filtered presets and omits empty groups", () => {
    const groups = groupProviderPresets(filterProviderPresets("deepseek"));
    expect(groups).toHaveLength(1);
    expect(groups[0]?.id).toBe("coding_plans");
    expect(groups[0]?.items.map((p) => p.id)).toEqual(["deepseek"]);

    const allGroups = groupProviderPresets(PROVIDER_PRESETS);
    expect(allGroups.map((g) => g.id)).toEqual([
      "subscriptions",
      "coding_plans",
      "api_keys",
    ]);
  });
});

describe("connectionCheckFingerprint", () => {
  const base: ConnectionCheckFields = {
    kind: "openrouter",
    baseUrl: "https://openrouter.ai/api/v1",
    wireApi: "chat_completions",
    apiKey: "sk-or-v1-test",
    clearApiKey: false,
    headers: [{ key: "HTTP-Referer", value: "https://galaxia.local" }],
  };

  test("invalidates when baseUrl, wireApi, apiKey, clearApiKey, or headers change", () => {
    const fp = connectionCheckFingerprint(base);

    expect(
      connectionCheckFingerprint({
        ...base,
        baseUrl: "https://api.openai.com/v1",
      }),
    ).not.toBe(fp);

    expect(
      connectionCheckFingerprint({
        ...base,
        wireApi: "responses",
      }),
    ).not.toBe(fp);

    expect(
      connectionCheckFingerprint({
        ...base,
        apiKey: "sk-or-v1-different",
      }),
    ).not.toBe(fp);

    expect(
      connectionCheckFingerprint({
        ...base,
        clearApiKey: true,
      }),
    ).not.toBe(fp);

    expect(
      connectionCheckFingerprint({
        ...base,
        headers: [{ key: "HTTP-Referer", value: "https://other.local" }],
      }),
    ).not.toBe(fp);

    expect(
      connectionCheckFingerprint({
        ...base,
        headers: [
          ...base.headers,
          { key: "X-Title", value: "galaxia" },
        ],
      }),
    ).not.toBe(fp);
  });

  test("stays stable across header reordering, trailing slashes, and empty header rows", () => {
    const fp1 = connectionCheckFingerprint({
      ...base,
      baseUrl: "https://openrouter.ai/api/v1/",
      headers: [
        { key: "X-Title", value: "galaxia" },
        { key: "HTTP-Referer", value: "https://galaxia.local" },
        { key: "  ", value: "ignored" },
      ],
    });
    const fp2 = connectionCheckFingerprint({
      ...base,
      baseUrl: "https://openrouter.ai/api/v1",
      headers: [
        { key: "HTTP-Referer", value: "https://galaxia.local" },
        { key: "X-Title", value: "galaxia" },
      ],
    });
    expect(fp1).toBe(fp2);
  });

  test("changing display name or selected models does not alter the credential fingerprint", () => {
    // Only credential/endpoint inputs participate in connectionCheckFingerprint;
    // renaming or toggling models leaves the verified fingerprint untouched.
    const before = {
      name: "Work OpenRouter",
      models: ["openai/gpt-5.4"],
      creds: base,
    };
    const after = {
      name: "Personal OpenRouter",
      models: ["openai/gpt-5.4", "anthropic/claude-sonnet-4.6"],
      creds: { ...base },
    };
    expect(connectionCheckFingerprint(before.creds)).toBe(
      connectionCheckFingerprint(after.creds),
    );
  });
});

describe("mergeModels", () => {
  test("merges discovered and manually added models without duplicates while preserving order", () => {
    const merged = mergeModels(
      ["claude-sonnet-4-6", "  custom/local-model  ", ""],
      ["claude-opus-4-6", "claude-sonnet-4-6", "custom/local-model", "gpt-5.4"],
    );
    expect(merged).toEqual([
      "claude-sonnet-4-6",
      "custom/local-model",
      "claude-opus-4-6",
      "gpt-5.4",
    ]);
  });
});

describe("headers and URL helpers", () => {
  test("converts header lists to records and back cleanly", () => {
    const rec = headersListToRecord([
      { key: " X-Org ", value: " acme " },
      { key: "   ", value: "skip" },
    ]);
    expect(rec).toEqual({ "X-Org": "acme" });

    const rows = recordToHeadersList(rec);
    expect(rows).toHaveLength(1);
    expect(rows[0]?.key).toBe("X-Org");
    expect(rows[0]?.value).toBe("acme");
  });

  test("extracts host from valid URLs and handles invalid input safely", () => {
    expect(formatHostFromUrl("https://openrouter.ai/api/v1")).toBe(
      "openrouter.ai",
    );
    expect(formatHostFromUrl("http://127.0.0.1:3425/v1")).toBe(
      "127.0.0.1:3425",
    );
    expect(formatHostFromUrl("")).toBe("");
  });
});

describe("disconnected discovered providers", () => {
  test("normalizes provider aliases consistently", () => {
    expect(normalizeDiscoveredProviderKey("subscription:codex")).toBe("codex");
    expect(normalizeDiscoveredProviderKey("claude-code")).toBe("claude");
    expect(normalizeDiscoveredProviderKey("discovered:magpie")).toBe("magpie");
    expect(normalizeDiscoveredProviderKey("OpenCode")).toBe("opencode");
  });

  test("extracts only discovered disabled provider configs", () => {
    const configs: ProviderConfig[] = [
      {
        id: "discovered:default:u1:magpie",
        name: "Magpie Gateway",
        kind: "magpie",
        routeKind: "magpie",
        enabled: false,
        discovered: true,
        createdAt: "2026-12-11T00:00:00Z",
        updatedAt: "2026-12-11T00:00:00Z",
      },
      {
        id: "discovered:default:u1:codex",
        name: "OpenAI Codex",
        kind: "codex",
        routeKind: "subscription",
        enabled: false,
        discovered: true,
        createdAt: "2026-12-11T00:00:00Z",
        updatedAt: "2026-12-11T00:00:00Z",
      },
      {
        id: "byok-openai-1",
        name: "OpenAI",
        kind: "openai",
        routeKind: "byok",
        enabled: false,
        discovered: false,
        createdAt: "2026-12-11T00:00:00Z",
        updatedAt: "2026-12-11T00:00:00Z",
      },
    ];
    const keys = extractDisconnectedProviderKeys(configs);
    expect([...keys].sort()).toEqual(["codex", "magpie"]);
  });

  test("mergeSubscriptions marks disconnected providers and suppresses stale quotas", () => {
    const quotas: QuotaStatus[] = [
      {
        targetId: "local",
        nodeId: "local-node",
        provider: "codex",
        source: "cli",
        authState: "subscription",
        planTier: "plus",
        windows: [],
        updatedAt: "2026-12-11T00:00:00Z",
      },
      {
        targetId: "local",
        nodeId: "local-node",
        provider: "claude",
        source: "cli",
        authState: "subscription",
        planTier: "max",
        windows: [],
        updatedAt: "2026-12-11T00:00:00Z",
      },
    ];

    const subs = mergeSubscriptions(quotas, new Set(["codex", "opencode"]));
    const codex = subs.find((s) => s.key === "codex");
    const claude = subs.find((s) => s.key === "claude");
    const opencode = subs.find((s) => s.key === "opencode");

    expect(codex?.disconnected).toBe(true);
    expect(codex?.authState).toBe("missing");
    expect(describeSubscription(codex!)).toBe("Disconnected");

    expect(claude?.disconnected).toBeFalsy();
    expect(claude?.authState).toBe("subscription");

    expect(opencode?.disconnected).toBe(true);
  });
});

describe("found subscriptions (TON-146 R1)", () => {
  const base = {
    targetId: "tgt-device-1",
    nodeId: "device-1",
    source: "cli" as const,
    windows: [],
    updatedAt: "2026-12-15T00:00:00Z",
  };

  test("a CLI login the caller didn't connect is Found, not Connected", () => {
    const subs = mergeSubscriptions([
      { ...base, provider: "claude", authState: "subscription", accountLabel: "ana@acme.dev", connected: false },
    ]);
    const claude = subs.find((s) => s.key === "claude")!;
    expect(claude.found).toBe(true);
    expect(claude.foundNodeIds).toEqual(["device-1"]);
    expect(subscriptionSetupState(claude)).toBe("found");
    expect(describeSubscription(claude)).toBe("Found · ana@acme.dev");
  });

  test("connected on any source wins (web sign-in or an earlier Connect)", () => {
    const subs = mergeSubscriptions([
      { ...base, provider: "codex", authState: "subscription", connected: false },
      { ...base, nodeId: "device-2", provider: "codex", source: "magpie", authState: "subscription", connected: true },
    ]);
    const codex = subs.find((s) => s.key === "codex")!;
    expect(codex.found).toBeFalsy();
    expect(codex.foundNodeIds).toBeUndefined();
    expect(subscriptionSetupState(codex)).toBe("connected");
  });

  test("an older server (no connected flag) keeps today's meaning", () => {
    const subs = mergeSubscriptions([{ ...base, provider: "claude", authState: "subscription" }]);
    expect(subscriptionSetupState(subs.find((s) => s.key === "claude")!)).toBe("connected");
  });

  test("a signed-out CLI stays Signed out even when not connected", () => {
    const subs = mergeSubscriptions([
      { ...base, provider: "codex", authState: "signed_out", connected: false },
    ]);
    expect(subscriptionSetupState(subs.find((s) => s.key === "codex")!)).toBe("signed_out");
  });

  test("Disconnect on a new server returns to Found instead of hiding the row", () => {
    const subs = mergeSubscriptions(
      [{ ...base, provider: "claude", authState: "subscription", connected: false }],
      new Set(["claude"]),
    );
    const claude = subs.find((s) => s.key === "claude")!;
    expect(claude.disconnected).toBeFalsy();
    expect(subscriptionSetupState(claude)).toBe("found");
  });

  test("a Connect deep link lands on the Found row, else on the sign-in sheet", () => {
    const subs = [
      { key: "claude", found: true },
      { key: "codex", found: false },
      { key: "opencode", found: true, disconnected: true },
    ];
    expect(connectDeepLinkTarget(subs, "claude")).toBe("found_row");
    expect(connectDeepLinkTarget(subs, "codex")).toBe("sheet");
    expect(connectDeepLinkTarget(subs, "opencode")).toBe("sheet");
    expect(connectDeepLinkTarget([], "claude")).toBe("sheet");
  });

  test("Found on names the device, or this computer for the server's own node", () => {
    const nodes = new Map([
      ["device-1", { name: "MacBook Pro", embedded: false }],
      ["local-node", { name: "server", embedded: true }],
    ]);
    expect(foundOnLabel({ found: true, foundNodeIds: ["device-1"] }, nodes)).toBe("MacBook Pro");
    expect(foundOnLabel({ found: true, foundNodeIds: ["local-node"] }, nodes)).toBe("this computer");
    expect(foundOnLabel({ found: true, foundNodeIds: ["device-1", "local-node"] }, nodes)).toBe(
      "MacBook Pro +1",
    );
    expect(foundOnLabel({ found: false }, nodes)).toBeUndefined();
  });
});

describe("saved (write-only) header values", () => {
  test("masked values from the server become saved rows and round-trip unchanged", () => {
    const rows = recordToHeadersList({ Authorization: "••••wxyz", "X-Plain": "••••" });
    expect(rows.every((r) => r.saved)).toBe(true);
    // Sent back as-is, the server keeps the stored values.
    expect(headersListToRecord(rows)).toEqual({ Authorization: "••••wxyz", "X-Plain": "••••" });
  });

  test("plain values (a new connection) are not saved rows", () => {
    const rows = recordToHeadersList({ "X-Org": "acme" });
    expect(rows[0]?.saved).toBeUndefined();
  });
});
