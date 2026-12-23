import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import { isRouteError, routeErrorCopy, RouteErrorNotice } from "./route-error-notice";
import { isLlmGatewayError } from "./llm-error-notice";

describe("routeErrorCopy", () => {
  test("without a model for Cloud: the picker, an API key or a computer, not a new login", () => {
    for (const code of ["cloud_subscription", "cloud_no_route"]) {
      const copy = routeErrorCopy(code, "Subscription sign-ins don't run in cloud sandboxes yet");
      expect(copy?.body.toLowerCase()).toContain("add an api key");
      expect(copy?.body).toContain("connect a computer");
      expect(copy?.action).toEqual({ label: "Pick a model", pickModel: true });
      expect(isLlmGatewayError(code, copy?.body)).toBe(false);
      const html = renderToStaticMarkup(React.createElement(RouteErrorNotice, { code }));
      expect(html).toContain('data-tone="calm"');
      expect(html).toContain("Pick a model");
      expect(html).toContain('href="/settings/models"');
      expect(html).toContain('href="/devices"');
      expect(html).not.toContain("?connect=");
    }
  });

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

  test("a CLI signed out on the turn's computer says so and offers Sign in (TON-130)", () => {
    const c = routeErrorCopy(
      "subscription_not_connected",
      "Codex is signed out on owner-mac. Run `codex login` on that computer, or sign in to Codex in Settings > Models.",
    );
    expect(c?.title).toBe("Codex is signed out on owner-mac");
    expect(c?.body).toBe("Run `codex login` on that computer, or sign in to Codex in Settings > Models.");
    expect(c?.action).toEqual({ label: "Sign in to Codex", href: "/settings/models?connect=codex" });
    const claude = routeErrorCopy(
      "subscription_not_connected",
      "Claude is signed out on this computer. Run `claude auth login` on that computer, or sign in to Claude in Settings > Models.",
    );
    expect(claude?.title).toBe("Claude is signed out on this computer");
    expect(claude?.action.label).toBe("Sign in to Claude");
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, {
        code: "subscription_not_connected",
        message: "Codex is signed out on owner-mac. Run `codex login` on that computer, or sign in to Codex in Settings > Models.",
      }),
    );
    expect(html).toContain("<code");
    expect(html).toContain("codex login");
    expect(html).not.toContain("api.openai.com");
  });

  test("official unavailable offers another model, never the user's own key or Settings", () => {
    for (const msg of [
      "Official models are temporarily unavailable. Pick another model.",
      // An older persisted turn with the pre-TON-66 copy still renders the new copy.
      "The Official gateway isn't set up on this server yet. Pick another model or add your own key in Settings > Models.",
    ]) {
      const c = routeErrorCopy("official_unavailable", msg);
      expect(c?.body).toBe("Official models are temporarily unavailable. Pick another model.");
      expect(c?.action).toEqual({ label: "Pick another model", pickModel: true });
      expect(c?.action.href).toBeUndefined();
      expect(c?.body).not.toContain("own key");
      expect(c?.body).not.toContain("Settings");
    }
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, { code: "official_unavailable", message: "x" }),
    );
    expect(html).toContain("Pick another model");
    expect(html).not.toContain("/settings/models");
  });

  test("missing key points at Settings > Models", () => {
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

describe("RouteErrorNotice model", () => {
  test("names the failed model with its maker logo in front", () => {
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, {
        code: "missing_api_key",
        message: "No API key for xAI. Add one in Settings > Models to run this model.",
        model: "xai/grok-4-7",
      }),
    );
    expect(html).toContain('data-slot="error-model"');
    expect(html).toContain('data-maker="xai"');
    expect(html.indexOf('data-maker="xai"')).toBeLessThan(html.indexOf("Grok 4.7"));
  });

  test("an unknown maker still gets the fallback logo", () => {
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, {
        code: "missing_api_key",
        message: "No API key.",
        model: "my-endpoint/llama-local",
      }),
    );
    expect(html).toContain('data-maker="unknown"');
  });
});

describe("personal route not yours (TON-107)", () => {
  test("calm copy, a model picker, never the owner's key or a red error", () => {
    const c = routeErrorCopy("personal_route_not_yours", "anything the server sent");
    expect(c?.title).toBe("Pick your own model");
    expect(c?.body).toContain("another member's personal API key");
    expect(c?.action).toEqual({ label: "Pick a model", pickModel: true });
    expect(c?.calm).toBe(true);
    expect(isLlmGatewayError("personal_route_not_yours", "x")).toBe(false);
    const html = renderToStaticMarkup(
      React.createElement(RouteErrorNotice, { code: "personal_route_not_yours", message: "x" }),
    );
    expect(html).toContain('data-tone="calm"');
    expect(html).toContain("Pick a model");
    expect(html).not.toContain("text-destructive");
    expect(html).not.toContain("bg-destructive");
    expect(html).not.toContain("/settings/models");
  });
});
