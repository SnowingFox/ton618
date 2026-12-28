import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import publicProfile from "../profiles/public.json";
import { isValidDesktopProtocol, profileProblems, type DesktopProfile } from "../src/shared/profile";
import { buildElectronBuilderConfig } from "./electron-builder-config";

const desktopDir = resolve(import.meta.dirname, "..");
const baseConfig = Bun.YAML.parse(readFileSync(resolve(desktopDir, "electron-builder.yml"), "utf8")) as Record<string, any>;

describe("buildElectronBuilderConfig protocols", () => {
  it("registers the public profile protocol in electron-builder protocols", () => {
    const profile = publicProfile as DesktopProfile;
    assert.deepEqual(profileProblems(profile), []);
    const cfg = buildElectronBuilderConfig(baseConfig, profile, { desktopDir, version: "0.2.5" });
    assert.deepEqual(cfg.protocols, [{ name: "TON 618", schemes: ["ton618"] }]);
  });

  it("overrides protocols for a custom profile so CFBundleURLSchemes and Linux .desktop register it", () => {
    const custom: DesktopProfile = {
      ...(publicProfile as DesktopProfile),
      id: "acme",
      productName: "Acme Desktop",
      appId: "com.acme.desktop",
      artifactPrefix: "acme-desktop",
      protocol: "ton618-custom",
    };
    assert.deepEqual(profileProblems(custom), []);
    const cfg = buildElectronBuilderConfig(baseConfig, custom, { desktopDir, version: "0.2.5" });
    assert.deepEqual(cfg.protocols, [{ name: "Acme Desktop", schemes: ["ton618-custom"] }]);
  });

  it("emits empty protocols when a profile sets protocol to null", () => {
    const noScheme: DesktopProfile = {
      ...(publicProfile as DesktopProfile),
      id: "noscheme",
      protocol: null,
    };
    assert.deepEqual(profileProblems(noScheme), []);
    const cfg = buildElectronBuilderConfig(baseConfig, noScheme, { desktopDir });
    assert.deepEqual(cfg.protocols, []);
  });

  it("rejects unsafe or invalid protocols in profileProblems", () => {
    for (const bad of ["http", "https", "javascript", "file", "data", "ws", "wss", "TON618", "bad scheme", `a${"b".repeat(64)}`]) {
      assert.equal(isValidDesktopProtocol(bad), false, bad);
      const probs = profileProblems({ ...(publicProfile as DesktopProfile), protocol: bad });
      assert.ok(probs.some((p) => p.includes("protocol")), `expected protocol problem for ${bad}`);
    }
  });
});
