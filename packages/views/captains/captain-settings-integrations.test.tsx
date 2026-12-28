import { describe, expect, test } from "bun:test";
import {
  captainHasIntegrationsPane,
  captainSettingsNavItems,
  resolveCaptainSettingsPane,
} from "./captain-settings";

describe("CaptainSettings Integrations gating (TON-606)", () => {
  test("hides Integrations nav item and falls back from integrations pane on regular captains", () => {
    const regular = { captainKind: "" };
    expect(captainHasIntegrationsPane(regular)).toBe(false);
    expect(captainHasIntegrationsPane({})).toBe(false);
    expect(captainHasIntegrationsPane(undefined)).toBe(false);
    expect(captainSettingsNavItems(regular).map((i) => i.id)).not.toContain("integrations");
    expect(resolveCaptainSettingsPane(regular, "integrations")).toBe("general");
    expect(resolveCaptainSettingsPane(regular, "environment")).toBe("environment");
  });

  test("keeps Integrations nav item and pane on managed connector agents and workstreams", () => {
    const connectorAgent = { captainKind: "connector" };
    expect(captainHasIntegrationsPane(connectorAgent)).toBe(true);
    expect(captainSettingsNavItems(connectorAgent).map((i) => i.id)).toContain("integrations");
    expect(resolveCaptainSettingsPane(connectorAgent, "integrations")).toBe("integrations");

    const workstream = { captainKind: "workstream" };
    expect(captainHasIntegrationsPane(workstream)).toBe(true);
    expect(captainSettingsNavItems(workstream).map((i) => i.id)).toContain("integrations");
    expect(resolveCaptainSettingsPane(workstream, "integrations")).toBe("integrations");
  });
});
