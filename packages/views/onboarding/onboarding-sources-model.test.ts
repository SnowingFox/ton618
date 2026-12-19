import { describe, expect, test } from "bun:test";
import type { LocalAuthProbeResult } from "@galaxia/core";
import { resolveOnboardingSources } from "./onboarding-sources-model";

const PROBE: LocalAuthProbeResult = {
  magpie: { reachable: true, modelCount: 42 },
  claudeCode: { login: "subscription", plan: "max" },
  codex: { login: "signed-out" },
};

describe("onboarding sources (TON-146 R1)", () => {
  test("only Magpie is automatic; a signed-in CLI is found and needs Connect", () => {
    const rows = resolveOnboardingSources(PROBE, { computerAdded: true, connected: new Set() });
    expect(rows.map((r) => r.id)).toEqual(["magpie", "claude", "codex"]);
    expect(rows[0]).toMatchObject({ state: "connected", detail: "42 models", action: null });
    expect(rows[1]).toMatchObject({ state: "found", label: "Found on this computer", action: "connect" });
    expect(rows[2]).toMatchObject({ state: "signed_out", detail: "run codex login", action: null });
  });

  test("Magpie waits for this computer to be added", () => {
    const rows = resolveOnboardingSources(PROBE, { computerAdded: false, connected: new Set() });
    expect(rows[0]).toMatchObject({ state: "found", action: "add_computer" });
  });

  test("a connected CLI reads Connected; one in flight reads Connecting", () => {
    expect(
      resolveOnboardingSources(PROBE, { computerAdded: true, connected: new Set(["claude"]) })[1],
    ).toMatchObject({ state: "connected", detail: "max plan" });
    expect(
      resolveOnboardingSources(PROBE, {
        computerAdded: true,
        connected: new Set(),
        connecting: new Set(["claude"]),
      })[1]?.state,
    ).toBe("working");
  });

  test("nothing found: muted states, no actions, same order", () => {
    const rows = resolveOnboardingSources(null, { computerAdded: false, connected: new Set() });
    expect(rows.map((r) => [r.id, r.state, r.action])).toEqual([
      ["magpie", "missing", null],
      ["claude", "missing", null],
      ["codex", "missing", null],
    ]);
  });
});
