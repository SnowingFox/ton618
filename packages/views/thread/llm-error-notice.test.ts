import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  formatGenericErrorTitle,
  isLlmGatewayError,
  LlmErrorNotice,
  parseLlmGatewayError,
} from "./llm-error-notice";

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

describe("LlmErrorNotice", () => {
  test("renders restrained card for user gateway with badge and full passthrough message", () => {
    const rawDetail =
      "Failed to authenticate. API Error: 401 invalid x-api-key for sk-ant-***";
    const html = renderToStaticMarkup(
      React.createElement(LlmErrorNotice, {
        code: "user_gateway_error",
        message: `Your gateway (Magpie): ${rawDetail}`,
      }),
    );

    expect(html).toContain('data-slot="llm-error-notice"');
    expect(html).toContain('data-error-kind="user_gateway"');
    expect(html).toContain("Error from your Magpie gateway");
    expect(html).toContain("Your gateway");
    expect(html).toContain(rawDetail);
  });

  test("renders calm managed gateway notice without leaking internal token errors", () => {
    const html = renderToStaticMarkup(
      React.createElement(LlmErrorNotice, {
        code: "gateway_connection_error",
        message: "API Error: 401 unauthorized: invalid or unknown token http://127.0.0.1:8654/gateway/official",
      }),
    );

    expect(html).toContain('data-slot="llm-error-notice"');
    expect(html).toContain('data-error-kind="managed_gateway"');
    expect(html).toContain("Gateway connection issue");
    expect(html).toContain(
      "There was a problem connecting to the AI gateway. Please try again in a moment.",
    );
    expect(html).not.toContain("401");
    expect(html).not.toContain("invalid or unknown token");
    expect(html).not.toContain("127.0.0.1");
  });

  test("a turn that its cloud sandbox's longest run ended has its own title", () => {
    expect(isLlmGatewayError("run_limit_reached", "A cloud sandbox runs for at most 24 hours without a pause")).toBe(false);
    expect(formatGenericErrorTitle("run_limit_reached")).toBe("Cloud run limit reached");
  });

  test("returns null for non-gateway errors", () => {
    const html = renderToStaticMarkup(
      React.createElement(LlmErrorNotice, {
        code: "turn_failed",
        message: "Some generic failure",
      }),
    );
    expect(html).toBe("");
  });
});
