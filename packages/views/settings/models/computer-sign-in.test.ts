import { describe, expect, test } from "bun:test";
import { computerRows } from "./computer-sign-in";
import { routeErrorCopy } from "../../thread/route-error-notice";
import { PROVIDER_PRESETS } from "./provider-presets";

describe("computer subscriptions", () => {
  test("only the connected providers get management rows", () => {
    const device = {
      id: "node", name: "Work Mac", embedded: true, online: true, local: false,
      connected: { grok: true, chatgpt: false }, background: false,
    };
    expect(computerRows([device])).toEqual([{ device, provider: "grok" }]);
    const grok = PROVIDER_PRESETS.find((p) => p.id === "grok");
    expect(grok?.mode).toBe("subscription");
    expect(grok?.group).toBe("subscriptions");
    expect(PROVIDER_PRESETS.some((p) => p.kind === "xai" && p.mode === "endpoint")).toBe(true);
  });

  test("a shared computer refusal explains which login is unavailable", () => {
    const copy = routeErrorCopy("personal_route_not_yours", "Only this computer’s owner can use its model login.");
    expect(copy?.title).toContain("computer’s owner");
    expect(copy?.action?.pickModel).toBe(true);
  });

  test("background refusal links to the ChatGPT settings", () => {
    const copy = routeErrorCopy("subscription_not_connected", "ChatGPT background use is off. Turn it on in Settings.");
    expect(copy?.action).toEqual({ label: "Manage ChatGPT", href: "/settings/models?connect=codex" });
    expect(copy?.hint).toBe("Captains, crew and scheduled tasks need it.");
  });
});
