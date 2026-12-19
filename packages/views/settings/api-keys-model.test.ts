import { describe, expect, test } from "bun:test";
import { resolvePairCommand, resolveServerUrl } from "../devboxes/devbox-utils";
import {
  formatScopes,
  gatewayBaseUrls,
  gatewayCurlSnippet,
  normalizeScopes,
} from "./api-keys-model";

describe("api key scopes", () => {
  test("full access stands alone; other scopes keep the canonical order", () => {
    expect(normalizeScopes(["read", "*", "gateway"])).toEqual(["*"]);
    expect(normalizeScopes(["admin", "gateway", "threads", "gateway"])).toEqual([
      "gateway",
      "threads",
      "admin",
    ]);
  });

  test("scopes read as labels", () => {
    expect(formatScopes(["threads", "gateway"])).toBe("Model gateway, Threads");
    expect(formatScopes(["*"])).toBe("Full access");
    expect(formatScopes([])).toBe("No scopes");
  });
});

describe("official API snippet", () => {
  test("base URLs for Anthropic and OpenAI clients", () => {
    expect(gatewayBaseUrls("https://galaxia.example.com/")).toEqual([
      { label: "Anthropic base URL", url: "https://galaxia.example.com/gateway/official" },
      { label: "OpenAI base URL", url: "https://galaxia.example.com/gateway/official/v1" },
    ]);
  });

  test("curl snippet targets /gateway/official/v1/messages with a ton_sk_ bearer", () => {
    const snippet = gatewayCurlSnippet("http://127.0.0.1:8618");
    expect(snippet.split("\n")[0]).toBe("curl http://127.0.0.1:8618/gateway/official/v1/messages \\");
    expect(snippet).toContain('-H "Authorization: Bearer ton_sk_…"');
  });
});

describe("device pairing command", () => {
  test("uses the server's HTTP origin, with --pool for VPS pools", () => {
    expect(resolveServerUrl("http://127.0.0.1:8618/")).toBe("http://127.0.0.1:8618");
    expect(resolvePairCommand("https://galaxia.example.com")).toBe(
      "galaxia-daemon pair --server https://galaxia.example.com",
    );
    expect(resolvePairCommand("https://galaxia.example.com", true)).toBe(
      "galaxia-daemon pair --server https://galaxia.example.com --pool",
    );
  });

  test("carries the setup key before --pool", () => {
    expect(resolvePairCommand("https://galaxia.example.com/", false, "ton_dk_abc")).toBe(
      "galaxia-daemon pair --server https://galaxia.example.com --key ton_dk_abc",
    );
    expect(resolvePairCommand("https://galaxia.example.com", true, " ton_dk_abc ")).toBe(
      "galaxia-daemon pair --server https://galaxia.example.com --key ton_dk_abc --pool",
    );
  });
});
