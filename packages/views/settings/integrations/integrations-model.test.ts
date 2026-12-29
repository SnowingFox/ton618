import { describe, expect, test } from "bun:test";
import type { GitHubIntegrationInstallation } from "@ton618/core";
import { activeSettingsPage, SETTINGS_PAGES } from "../settings-registry";
import {
  installationNote,
  integrationStatusLabel,
  openInstallRequests,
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

  test("what is wrong with an installation, and who has to act", () => {
    expect(installationNote(inst({}))).toBe("");
    expect(installationNote(inst({ suspended: true }))).toContain("until an owner unsuspends it");
    expect(installationNote(inst({ pendingPermissions: ["checks"] }))).toContain("An owner of acme has to accept them");
    expect(installationNote(inst({ accountType: "User", pendingPermissions: ["checks"] }))).toContain("Accept them on GitHub");
  });

  test("a request is over once its account has the app", () => {
    const ask = (account: string) => ({ account, accountType: "Organization", accountId: 1, requestedAt: "" });
    expect(openInstallRequests([ask("zeta"), ask("Acme"), ask("beta")], [inst({ account: "acme" })]).map((r) => r.account)).toEqual(["beta", "zeta"]);
    expect(openInstallRequests(undefined, [])).toEqual([]);
  });

  test("stable order", () => {
    const sorted = sortIntegrationInstallations([
      inst({ id: 3, account: "zeta" }),
      inst({ id: 2, account: "Acme" }),
      inst({ id: 1, account: "acme" }),
    ]);
    expect(sorted.map((i) => i.id)).toEqual([1, 2, 3]);
  });
});

describe("settings registry", () => {
  test("Integrations of the organization sits right after Members", () => {
    const organization = SETTINGS_PAGES.filter((p) => p.group === "organization").map((p) => p.slug);
    expect(organization.indexOf("integrations")).toBe(organization.indexOf("members") + 1);
    expect(SETTINGS_PAGES.some((p) => p.slug === "github")).toBe(false);
    // Lark / Feishu now lives under Integrations; there is no separate Connectors entry.
    expect(SETTINGS_PAGES.some((p) => p.slug === "connectors")).toBe(false);
  });

  test("sub-pages light up their parent entry", () => {
    expect(activeSettingsPage("/settings/account/integrations/github")?.slug).toBe("account-integrations");
    expect(activeSettingsPage("/settings/account")?.slug).toBe("profile");
    expect(activeSettingsPage("/settings/integrations/lark")?.slug).toBe("integrations");
    expect(activeSettingsPage("/settings/integrations")?.slug).toBe("integrations");
  });
});
