import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import { isRouteError, routeErrorCopy, RouteErrorNotice } from "./route-error-notice";
import { isLlmGatewayError } from "./llm-error-notice";

describe("routeErrorCopy", () => {
  test("subscription not connected links straight to that provider's connect sheet", () => {
    const codex = routeErrorCopy(
      "subscription_not_connected",
      "Codex subscription not connected. Connect it in Settings > Models to run this model.",
    );
    expect(codex?.title).toBe("Codex subscription not connected");
    expect(codex?.body).toBe("Connect it in Settings > Models to run this model.");
    expect(codex?.action).toEqual({ label: "Connect Codex", href: "/settings/models?connect=codex" });
    const claude = routeErrorCopy("subscription_not_connected", "Claude subscription not connected.");
    expect(claude?.action.href).toBe("/settings/models?connect=claude");
  });

  test("official unavailable and missing key point at Settings > Models", () => {
    expect(routeErrorCopy("official_unavailable", "Official models are unavailable.")?.action.href).toBe(
      "/settings/models",
    );
    expect(routeErrorCopy("missing_api_key", "No API key for DeepSeek.")?.action.label).toBe("Add API key");
  });

  test("auth failures keep the provider's first line as detail", () => {
    const c = routeErrorCopy(
      "upstream_auth_failed",
      "OpenRouter rejected the API key. Update the key in Settings > Models.\n\nDetails: API Error: 401 invalid x-api-key",
    );
    expect(c?.body).toBe("OpenRouter rejected the API key. Update the key in Settings > Models.");
    expect(c?.detail).toBe("API Error: 401 invalid x-api-key");
    expect(routeErrorCopy("upstream_auth_failed", "Codex rejected the sign-in.")?.action.label).toBe(
      "Reconnect Codex",
    );
  });

  test("other codes are not route errors and stay with the gateway notice", () => {
    expect(isRouteError("user_gateway_error")).toBe(false);
    expect(routeErrorCopy("gateway_connection_error", "x")).toBeUndefined();
    expect(isLlmGatewayError("subscription_not_connected", "Claude subscription not connected.")).toBe(false);
  });

  test("renders title, body and the fix action", () => {
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, {
        code: "subscription_not_connected",
        message: "Claude subscription not connected. Connect it in Settings > Models to run this model.",
      }),
    );
    expect(html).toContain("Claude subscription not connected");
    expect(html).toContain("Connect Claude");
    expect(html).toContain("/settings/models?connect=claude");
  });
});
