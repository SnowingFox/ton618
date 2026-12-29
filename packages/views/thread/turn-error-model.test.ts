import { describe, expect, test } from "bun:test";
import type { TurnErrorKind } from "@ton618/core";
import {
  formatGenericErrorTitle,
  isLlmGatewayError,
  parseLlmGatewayError,
  turnErrorCopy,
} from "./turn-error-model";

describe("isLlmGatewayError", () => {
  test("matches user_gateway_error and gateway_connection_error", () => {
    expect(isLlmGatewayError("user_gateway_error", "API Error: 401")).toBe(true);
    expect(
      isLlmGatewayError(
        "gateway_connection_error",
        "Couldn't connect to the AI gateway. Please try again.",
      ),
    ).toBe(true);
    expect(isLlmGatewayError("gateway_auth_error", "401 unauthorized")).toBe(true);
    expect(isLlmGatewayError("provider_error", "502 Bad Gateway")).toBe(true);
    expect(isLlmGatewayError("llm_error", "Upstream failed")).toBe(true);
  });

  test("catches legacy persisted internal token leaks even if code was success", () => {
    expect(
      isLlmGatewayError(
        "success",
        "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
      ),
    ).toBe(true);
  });

  test("does not match special non-gateway error codes or unrelated errors", () => {
    expect(
      isLlmGatewayError("bypass_permissions_disabled", "bypassPermissions mode is disabled"),
    ).toBe(false);
    expect(isLlmGatewayError("machine_unavailable", "Machine unreachable")).toBe(false);
    expect(isLlmGatewayError("machine_error", "Container exited")).toBe(false);
    expect(isLlmGatewayError("out_of_credits", "Out of credits")).toBe(false);
    expect(isLlmGatewayError("member_cap", "A personal spending cap is reached")).toBe(false);
    expect(isLlmGatewayError("organization_cap", "The spending cap of this workspace is reached")).toBe(false);
    expect(isLlmGatewayError("model_out_of_credits", "Out of model credits")).toBe(false);
    expect(isLlmGatewayError("context_length_exceeded", "Prompt is too long")).toBe(false);
    expect(isLlmGatewayError("error_max_turns", "Reached maximum turns")).toBe(false);
    expect(isLlmGatewayError("start_turn_failed", "executable not found")).toBe(false);
    expect(isLlmGatewayError("turn_failed", "Tool execution failed")).toBe(false);
    expect(isLlmGatewayError("error_during_execution", "Unexpected tool failure")).toBe(false);
    expect(isLlmGatewayError(undefined, undefined)).toBe(false);
  });
});

describe("formatGenericErrorTitle", () => {
  test("never returns success and converts raw harness codes to clean titles", () => {
    expect(formatGenericErrorTitle("success")).toBe("Turn failed");
    expect(formatGenericErrorTitle("SUCCESS")).toBe("Turn failed");
    expect(formatGenericErrorTitle("")).toBe("Turn failed");
    expect(formatGenericErrorTitle(undefined)).toBe("Turn failed");
    expect(formatGenericErrorTitle("error_during_execution")).toBe("Turn failed");
    expect(formatGenericErrorTitle("turn_failed")).toBe("Turn failed");
    expect(formatGenericErrorTitle("claude_error")).toBe("Turn failed");
    expect(formatGenericErrorTitle("start_turn_failed")).toBe("Couldn't start turn");
    expect(formatGenericErrorTitle("process_exit_error")).toBe("Agent process exited unexpectedly");
    expect(formatGenericErrorTitle("context_length_exceeded")).toBe("Context limit reached");
    expect(formatGenericErrorTitle("error_max_turns")).toBe("Turn limit reached");
    expect(formatGenericErrorTitle("custom_tool_timeout")).toBe("Custom tool timeout");
  });
});

describe("parseLlmGatewayError", () => {
  test("parses user gateway prefixes and preserves full passthrough detail", () => {
    expect(
      parseLlmGatewayError(
        "user_gateway_error",
        "Your gateway (Magpie): Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
      ),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your Magpie gateway",
      badge: "Your gateway",
      gatewayLabel: "Magpie",
      detail: "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
    });

    expect(
      parseLlmGatewayError(
        "user_gateway_error",
        "Your Claude subscription: Invalid API key · Please run /login",
      ),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your Claude subscription",
      badge: "Your gateway",
      gatewayLabel: "Claude subscription",
      detail: "Invalid API key · Please run /login",
    });

    expect(
      parseLlmGatewayError("user_gateway_error", "Your subscription: OAuth token has expired"),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your subscription",
      badge: "Your gateway",
      gatewayLabel: "subscription",
      detail: "OAuth token has expired",
    });

    expect(
      parseLlmGatewayError(
        "user_gateway_error",
        "Your gateway (My Proxy Gateway): 502 Bad Gateway\nupstream timeout",
      ),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your My Proxy Gateway",
      badge: "Your gateway",
      gatewayLabel: "My Proxy Gateway",
      detail: "502 Bad Gateway\nupstream timeout",
    });

    expect(
      parseLlmGatewayError(
        "user_gateway_error",
        "Your custom gateway: dial tcp 10.0.0.5:8080: connect: connection refused",
      ),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your custom gateway",
      badge: "Your gateway",
      gatewayLabel: "custom gateway",
      detail: "dial tcp 10.0.0.5:8080: connect: connection refused",
    });

    expect(
      parseLlmGatewayError("user_gateway_error", "API Error: 429 rate limit exceeded"),
    ).toEqual({
      kind: "user_gateway",
      title: "Error from your gateway",
      badge: "Your gateway",
      gatewayLabel: undefined,
      detail: "API Error: 429 rate limit exceeded",
    });
  });

  test("returns sanitized managed gateway copy without leaking raw message", () => {
    expect(
      parseLlmGatewayError(
        "gateway_connection_error",
        "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
      ),
    ).toEqual({
      kind: "managed_gateway",
      title: "Gateway connection issue",
      body: "There was a problem connecting to the AI gateway. Please try again in a moment.",
    });

    expect(
      parseLlmGatewayError(
        "success",
        "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
      ),
    ).toEqual({
      kind: "managed_gateway",
      title: "Gateway connection issue",
      body: "There was a problem connecting to the AI gateway. Please try again in a moment.",
    });
  });
});

describe("turnErrorCopy (TON-618)", () => {
  const modelKey = "auto/claude-opus-5-6";
  const said = "Your gateway (Magpie): API Error: something the provider said";
  const now = new Date(2026, 11, 29, 14, 0).getTime();
  const copy = (kind: TurnErrorKind | undefined, more: Partial<Parameters<typeof turnErrorCopy>[0]> = {}) =>
    turnErrorCopy({ code: "user_gateway_error", message: said, kind, modelKey, now, ...more });

  test("each kind has its own title and next step, and the provider's words in the details", () => {
    const rows: [TurnErrorKind, string, string, string][] = [
      ["usage_limit", "Usage limit reached", "Use a different model", "main"],
      ["rate_limit", "Too many requests", "Use a different model", "main"],
      ["provider_credits", "The provider account is out of credits", "Use a different model", "quiet"],
      ["provider_unavailable", "The model provider is busy or can't be reached", "Use a different model", "main"],
      ["model_access", "No access to Claude Opus 5.6", "Use a different model, Open model settings", "quiet"],
      ["access_denied", "The provider refused the request", "Use a different model, Open model settings", "quiet"],
      ["model_unavailable", "Claude Opus 5.6 isn't available", "Use a different model", "quiet"],
      ["auth", "Magpie rejected the sign-in or key", "Open model settings, Use a different model", "quiet"],
      ["context_too_long", "The conversation is too long for this model", "Use a different model", "otherModel"],
      ["declined", "The provider declined this request", "Use a different model", "quiet"],
    ];
    for (const [kind, title, fixes, retry] of rows) {
      const c = copy(kind);
      expect([kind, c.title, c.fixes.map((f) => f.label).join(", "), c.retry]).toEqual([kind, title, fixes, retry]);
      expect(c.details.at(-1)).toEqual({ label: "Message", value: "API Error: something the provider said" });
    }
  });

  test("a limit says when it ends only if that is known and still ahead", () => {
    const at = new Date(2026, 11, 29, 15, 20).toISOString();
    const ahead = copy("usage_limit", { resetsAt: at });
    expect(ahead.text).toMatch(/^Resets at (3:20|15:20)/);
    expect(ahead.retry).toBe("quiet");
    const passed = copy("usage_limit", { resetsAt: at, now: now + 2 * 3_600_000 });
    expect([passed.text, passed.retry]).toEqual(["It has reset since then.", "main"]);
    expect(copy("usage_limit").text).not.toContain("eset");
  });

  test("a plan of the person is named", () => {
    const message = "Your Claude subscription: You've hit your limit";
    expect(copy("usage_limit", { message }).title).toBe("Claude usage limit reached");
    expect(copy("model_access", { message }).text).toBe("Your Claude plan doesn't include it.");
  });

  test("Compact only where it works", () => {
    const c = copy("context_too_long", { code: "context_length_exceeded", canCompact: true });
    expect(c.fixes.map((f) => f.label)).toEqual(["Compact", "Use a different model"]);
  });

  test("unknown names no cause: the message, and Retry", () => {
    for (const kind of ["unknown", undefined] as const) {
      const c = copy(kind);
      expect([c.title, c.text, c.retry, c.details]).toEqual(["The model call failed", "API Error: something the provider said", "main", []]);
    }
    const long = copy("unknown", { message: `Your gateway (Magpie): ${"words ".repeat(80)}` });
    expect(long.clamp).toBe(true);
    expect(long.details.map((d) => d.label)).toEqual(["Model", "Message"]);
    expect(turnErrorCopy({ code: "error_during_execution", message: "boom" }).title).toBe("Turn failed");
  });

  test("a kind that only a newer server knows is unknown here, and the code still counts", () => {
    const newer = "billing_hold" as TurnErrorKind;
    expect(copy(newer)).toEqual(copy("unknown"));
    expect(copy(newer, { code: "context_length_exceeded" }).title).toBe("The conversation is too long for this model");
  });

  test("nothing of the managed gateway gets out, whatever a turn was stored with", () => {
    for (const code of ["gateway_connection_error", "success"]) {
      const text = JSON.stringify(turnErrorCopy({ code, kind: "usage_limit", modelKey, message: "API Error: 401 invalid or unknown token http://127.0.0.1:8654/gateway/official" }));
      expect(text).toContain("The AI gateway can't be reached");
      expect(text).not.toMatch(/401|token|127\.0/);
    }
  });

  test("codes with words of their own keep them, whatever the kind says", () => {
    expect(turnErrorCopy({ code: "upstream_auth_failed", kind: "auth", message: "Claude rejected the sign-in (expired or revoked). Reconnect it in Settings > Models." }).fixes)
      .toEqual([{ label: "Reconnect", href: "/settings/models?connect=claude" }]);
    expect(turnErrorCopy({ code: "upstream_auth_failed", message: "OpenRouter rejected the API key. Update the key in Settings > Models.\n\nDetails: API Error: 401 nope" }))
      .toMatchObject({ title: "OpenRouter rejected the API key", fixes: [{ label: "Update key" }], details: [{ label: "Message", value: "API Error: 401 nope" }] });
    expect(turnErrorCopy({ code: "model_out_of_credits" }).fixes).toEqual([{ label: "Add credits", addCredits: "llm" }]);
    expect(turnErrorCopy({ code: "machine_unavailable" }).fixes).toEqual([{ label: "Open devices", href: "/devices" }]);
    expect(turnErrorCopy({ code: "device_offline" })).toMatchObject({ tone: "neutral", retry: "main", fixes: [] });
  });

  test("a turn that its cloud sandbox's longest run ended has its own title", () => {
    expect(isLlmGatewayError("run_limit_reached", "A cloud sandbox runs for at most 24 hours without a pause")).toBe(false);
    expect(formatGenericErrorTitle("run_limit_reached")).toBe("Cloud run limit reached");
  });
});
