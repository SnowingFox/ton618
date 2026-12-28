import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import { isRouteError, routeErrorCopy, RouteErrorNotice } from "./route-error-notice";
import { NavigationProvider } from "../navigation";
import { isLlmGatewayError } from "./llm-error-notice";
import { ThreadReadOnlyContext } from "./thread-read-only";

const line = (code: string, message = "", props = {}) =>
  renderToStaticMarkup(React.createElement(NavigationProvider, { adapter: nav, children: React.createElement(RouteErrorNotice, { code, message, ...props }) }));
const noop = () => undefined;
const nav = { pathname: "/threads/th", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };

/** What the server writes (turn.RoutePreflight, turn.classifyRouteFailure, device_wait.go). */
const SAID: [code: string, message: string, title: string, action: object, hint?: string][] = [
  ["subscription_not_connected", "Codex subscription not connected. Connect it in Settings > Models to run this model.", "Codex isn't connected", { label: "Connect Codex", href: "/settings/models?connect=codex" }],
  ["subscription_not_connected", "Claude subscription not connected.", "Claude isn't connected", { label: "Connect Claude", href: "/settings/models?connect=claude" }],
  ["subscription_not_connected", "", "The subscription isn't connected", { label: "Open Settings > Models", href: "/settings/models" }],
  // The CLI on the turn's computer is signed out (TON-130).
  ["subscription_not_connected", "Codex is signed out on owner-mac. Run `codex login` on that computer, or sign in to Codex in Settings > Models.", "Codex is signed out on owner-mac",
    { label: "Sign in to Codex", href: "/settings/models?connect=codex" }, "Run codex login on that computer, or sign in to Codex in Settings > Models."],
  ["subscription_not_connected", "Claude is signed out on this computer. Run `claude auth login` on that computer, or sign in to Claude in Settings > Models.", "Claude is signed out on this computer",
    { label: "Sign in to Claude", href: "/settings/models?connect=claude" }, "Run claude auth login on that computer, or sign in to Claude in Settings > Models."],
  // Never the person's own key or Settings, also for a turn that was stored with the older words.
  ["official_unavailable", "The Official gateway isn't set up on this server yet. Pick another model or add your own key in Settings > Models.", "Official models are unavailable", { label: "Pick another model", pickModel: true }],
  ["missing_api_key", "No API key for DeepSeek. Add one in Settings > Models to run this model.", "No API key for DeepSeek", { label: "Add API key", href: "/settings/models" }],
  ["upstream_auth_failed", "Claude rejected the sign-in (expired or revoked). Reconnect it in Settings > Models.", "Claude rejected the sign-in", { label: "Reconnect", href: "/settings/models?connect=claude" }, "It has expired or was revoked."],
  ["route_mismatch", "GPT-6.3 Astra isn't available on Claude Code here. Pick a model to continue.", "GPT-6.3 Astra isn't available on Claude Code here", { label: "Pick model", pickModel: true }],
  // Another member's personal key (TON-107): whose it is stays unnamed, whatever the server sent.
  ["personal_route_not_yours", "anything the server sent", "This model uses somebody else's key", { label: "Pick a model", pickModel: true }, "The key only runs their own messages."],
  ["free_models_too_little", "", "This costs more than is left this month", { label: "Pick a cheaper model", pickModel: true }, "A cheaper model may still fit. The picker shows the prices."],
  ["cloud_subscription", "Subscription sign-ins don't run in cloud sandboxes yet", "Claude and Codex sign-ins don't work in Cloud", { label: "Add an API key", href: "/settings/models" }, "They work on your own computer."],
  ["cloud_no_route", "", "This thread has no model that runs in Cloud", { label: "Add an API key", href: "/settings/models" }],
  ["device_offline", "demo-mac went offline during this turn, so the agent stopped. Send again once it's back online.", "demo-mac went offline", { label: "Retry", retry: true }, "The agent stopped. Try again once it's back online."],
  ["device_offline", "this computer went offline before the agent started. Send again once it's back online.", "This computer went offline", { label: "Retry", retry: true }, "The agent had not started. Try again once it's back online."],
  ["device_offline", "", "The computer went offline", { label: "Retry", retry: true }, "Try again once it's back online."],
];

describe("routeErrorCopy", () => {
  test("one line, one action, and only what asks for nothing in the tooltip", () => {
    for (const [code, message, title, action, hint] of SAID) {
      const copy = routeErrorCopy(code, message)!;
      expect([code, copy.title, copy.action, copy.hint]).toEqual([code, title, action, hint] as never);
      expect(isLlmGatewayError(code, message)).toBe(false);
      const html = line(code, message, { onRetry: noop });
      expect(html.match(/data-slot="notice-action"/g)).toHaveLength(1);
      expect(html).not.toContain("bg-destructive-soft");
    }
  });

  test("a computer that went away while the agent was starting: to look first is in the line, not in its tooltip", () => {
    const copy = routeErrorCopy("device_offline", "demo-mac lost its connection just as the agent was starting, so it may or may not have begun. Check the result, then send a message to continue.");
    expect(copy?.title).toBe("demo-mac lost its connection. The agent may have begun, so check the result first.");
    expect(copy?.hint).toBeUndefined();
  });

  test("auth failures keep the provider's first line as detail", () => {
    const c = routeErrorCopy(
      "upstream_auth_failed",
      "OpenRouter rejected the API key. Update the key in Settings > Models.\n\nDetails: API Error: 401 invalid x-api-key",
    );
    expect([c?.title, c?.detail, c?.action.href]).toEqual(["OpenRouter rejected the API key", "API Error: 401 invalid x-api-key", "/settings/models"]);
  });

  test("other codes are not route errors and stay with the gateway notice", () => {
    expect(isRouteError("user_gateway_error")).toBe(false);
    expect(routeErrorCopy("gateway_connection_error", "x")).toBeUndefined();
  });
});

describe("RouteErrorNotice", () => {
  test("a choice is quiet, a failure has the error dot", () => {
    expect(line("personal_route_not_yours")).toContain('data-tone="neutral"');
    expect(line("missing_api_key", "No API key for xAI.")).toContain('data-tone="error"');
  });
  test("Retry only when the turn can be sent again; a viewer gets no action at all", () => {
    expect(line("device_offline")).not.toContain("notice-action");
    const viewer = React.createElement(ThreadReadOnlyContext.Provider, { value: true }, React.createElement(RouteErrorNotice, { code: "official_unavailable" }));
    expect(renderToStaticMarkup(viewer)).not.toContain("notice-action");
  });
});
