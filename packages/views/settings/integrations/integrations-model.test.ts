import { describe, expect, test } from "bun:test";
import type { GitHubIntegrationInstallation } from "@galaxia/core";
import { SETTINGS_PAGES } from "../settings-registry";
import { activeSettingsPage } from "../settings-layout";
import {
  installationReach,
  integrationStatusLabel,
  parseGitHubReturn,
  sortIntegrationInstallations,
  stripGitHubReturn,
} from "./integrations-model";

const inst = (over: Partial<GitHubIntegrationInstallation>): GitHubIntegrationInstallation => ({
  id: 1,
  account: "acme",
  accountType: "Organization",
  repositorySelection: "selected",
  repositoryCount: 0,
  suspended: false,
  manageUrl: "https://github.com/organizations/acme/settings/installations/1",
  linked: true,
  updatedAt: "2026-12-01T00:00:00Z",
  ...over,
});

describe("integrations model", () => {
  test("status labels", () => {
    expect(integrationStatusLabel("connected")).toBe("Connected");
    expect(integrationStatusLabel("needs_reconnect")).toBe("Reconnect needed");
    expect(integrationStatusLabel("not_connected")).toBe("Not connected");
    expect(integrationStatusLabel(undefined)).toBe("Not connected");
  });

  test("parses the return from GitHub", () => {
    expect(parseGitHubReturn("")).toBeNull();
    expect(parseGitHubReturn("?connected=1")).toEqual({ kind: "connected", installed: false });
    expect(parseGitHubReturn("?connected=1&installed=1")).toEqual({ kind: "connected", installed: true });
    expect(parseGitHubReturn("?installed=1")).toEqual({ kind: "installed" });
    expect(parseGitHubReturn("?requested=1")).toEqual({ kind: "requested" });
    const err = parseGitHubReturn("?error=installation_not_visible");
    expect(err?.kind).toBe("error");
    expect(err && "message" in err ? err.message : "").toContain("isn't visible");
    expect(stripGitHubReturn("?connected=1&installed=1&tab=x")).toBe("?tab=x");
    expect(stripGitHubReturn("?error=x")).toBe("");
  });

  test("installation reach and stable order", () => {
    expect(installationReach(inst({ repositorySelection: "all" }))).toBe("All repositories");
    expect(installationReach(inst({ repositoryCount: 1 }))).toBe("1 repository");
    expect(installationReach(inst({ repositoryCount: 3 }))).toBe("3 repositories");
    const sorted = sortIntegrationInstallations([
      inst({ id: 3, account: "zeta" }),
      inst({ id: 2, account: "Acme" }),
      inst({ id: 1, account: "acme" }),
    ]);
    expect(sorted.map((i) => i.id)).toEqual([1, 2, 3]);
  });
});

describe("settings registry", () => {
  test("Integrations sits in Personal right after Workspace & Members", () => {
    const personal = SETTINGS_PAGES.filter((p) => p.group === "personal").map((p) => p.slug);
    expect(personal.indexOf("integrations")).toBe(personal.indexOf("workspace") + 1);
    expect(SETTINGS_PAGES.some((p) => p.slug === "github")).toBe(false);
    // Lark / Feishu now lives under Integrations; there is no separate Connectors entry.
    expect(SETTINGS_PAGES.some((p) => p.slug === "connectors")).toBe(false);
  });

  test("sub-pages light up their parent entry", () => {
    expect(activeSettingsPage("/settings/integrations/github")?.slug).toBe("integrations");
    expect(activeSettingsPage("/settings/integrations/lark")?.slug).toBe("integrations");
    expect(activeSettingsPage("/settings/integrations")?.slug).toBe("integrations");
  });
});
