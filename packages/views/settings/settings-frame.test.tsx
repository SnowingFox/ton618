import { describe, expect, test } from "bun:test";
import type * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import {
  CoreProvider, createDefaultQueryClient, queryKeys, workspaceKeys,
  type AuthMe, type Workspace,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { keepsOrganization } from "./delete-organization";
import { ORGANIZATION_REPORTS } from "./organization-reports";
import { middleSquare } from "./picture-model";
import { SettingsLayout } from "./settings-layout";
import { SettingsNavigation } from "./settings-navigation";
import {
  SETTINGS_PAGES, activeSettingsPage, legacySettingsRedirect, settingsNavigation, settingsPageName, settingsScope,
} from "./settings-registry";
import { settingsWorkspace } from "./settings-workspace";
import { signInMethods } from "./sign-in-methods-model";
import { monthlyBudgetKey } from "./usage/budget-store";

const personal: Workspace = {
  id: "a", name: "Personal", slug: "personal", role: "owner", kind: "personal",
  createdAt: "", updatedAt: "",
};
const team: Workspace = { ...personal, id: "b", name: "Acme Core", slug: "acme", role: "member", kind: "team" };
const me: AuthMe = {
  kind: "user", signedIn: true, userId: "alex", role: "owner",
  name: "Alex Kim", email: "alex@example.com", avatarUrl: "/alex.png", githubLogin: "alex", identities: ["github", "email"],
  workspaceId: personal.id, activeWorkspaceId: personal.id, workspaces: [personal, team],
};

describe("the one list of Settings", () => {
  test("every entry is one word, in its group, and has a page of its own", () => {
    const { groups } = settingsNavigation("   ");
    expect(groups.map((group) => [group.label, group.pages.map((page) => page.title)])).toEqual([
      ["", ["General", "Appearance", "Profile", "Shortcuts", "Models", "Harnesses", "Instructions", "MCP", "Integrations", "API", "Devices", "Git"]],
      ["Organization", ["General", "Members", "Integrations", "Billing", "Usage"]],
      ["System", ["Diagnostics", "Updates"]],
    ]);
    for (const page of SETTINGS_PAGES) {
      expect(page.title).toMatch(/^[A-Za-z]+$/);
      expect(activeSettingsPage(page.path)).toBe(page);
    }
    expect(new Set(SETTINGS_PAGES.map((page) => page.path)).size).toBe(SETTINGS_PAGES.length);
  });

  test("a page keeps its name where the list is not beside it", () => {
    expect(settingsPageName("/settings/organization")).toBe("Organization");
    expect(settingsPageName("/settings/workspace")).toBe("Organization");
    expect(settingsPageName("/settings/integrations/lark")).toBe("Integrations");
    expect(settingsPageName("/settings/unknown")).toBeUndefined();
  });

  test("GitHub is the person's own, with every older link, also those of GitLab; Lark is the organization's", () => {
    for (const path of [
      "account/integrations", "account/integrations/github", "account/integrations/gitlab/",
      "integrations/git-hosts/", "integrations/github", "github", "github-app", "github-app/callback",
    ]) {
      expect(activeSettingsPage(`/settings/${path}`)?.slug).toBe("account-integrations");
      expect(settingsScope(`/settings/${path}`)).toBe("account");
    }
    for (const path of ["integrations", "integrations/lark", "connectors"]) {
      expect(activeSettingsPage(`/settings/${path}`)?.slug).toBe("integrations");
      expect(settingsScope(`/settings/${path}`)).toBe("workspace");
    }
    expect(settingsScope("/settings/devboxes")).toBe("workspace");
    expect(activeSettingsPage("/settings/models-other")).toBeUndefined();
  });

  test("older links preserve the exact query and fragment and leave the callback alone", () => {
    const search = "?installed=1&next=a%20b&next=%2Fsetup";
    const hash = "#link%2Faccount";
    for (const [from, to] of [
      ["connectors", "integrations/lark"], ["devboxes", "devices"], ["machines", "devices"], ["account", "profile"],
      ["workspace", "organization"], ["api-keys", "api"],
      ["github", "account/integrations/github"], ["github-app", "account/integrations/github"],
      ["integrations/github", "account/integrations/github"], ["integrations/git-hosts", "account/integrations"], ["account/integrations/gitlab", "account/integrations"],
    ]) {
      expect(legacySettingsRedirect({ pathname: `/settings/${from}/`, search, hash })).toEqual({
        pathname: `/settings/${to}`, search, hash,
      });
      // One step, never a chain.
      expect(legacySettingsRedirect({ pathname: `/settings/${to}`, search, hash })).toBeUndefined();
    }
    expect(legacySettingsRedirect({ pathname: "/settings/github-app/callback", search, hash })).toBeUndefined();
  });
});

describe("Search across Settings", () => {
  test("single settings lead to their page, including nested pages", () => {
    const hosts = settingsNavigation("  reconnect  ");
    expect(hosts.rows[0]?.path).toBe("/settings/account/integrations/github");
    expect(hosts.destination).toBe("/settings/account/integrations/github");
    expect(settingsNavigation("change password").destination).toBe("/settings/profile");
    expect(settingsNavigation("devices").destination).toBe("/settings/devices");
    expect(settingsNavigation("organization").destination).toBe("/settings/organization");
    expect(settingsNavigation("allow private threads").destination).toBe("/settings/organization");
    expect(settingsNavigation("dark").destination).toBe("/settings/appearance");
    expect(settingsNavigation("no such setting").groups).toEqual([]);
    expect(settingsNavigation("").rows).toEqual([]);
    // A server without limits (TON-630): nothing about plans is found, and without any use there is no Billing at all.
    const found = (query: string, billing?: "limits" | "use" | "none") => settingsNavigation(query, { billing, admin: true }).rows.map((row) => row.title);
    for (const query of ["enterprise", "add credits", "per person"]) {
      expect(found(query, "limits")).toEqual(found(query));
      expect(found(query, "limits").length).toBeGreaterThan(found(query, "use").length);
    }
    expect(found("ledger", "use")).toEqual(["Ledger"]);
    expect(found("ledger", "none")).toEqual(["Ledger"]);
    const slugs = (billing?: "limits" | "use" | "none") => settingsNavigation("", { billing }).groups.flatMap((g) => g.pages).map((p) => p.slug);
    expect([slugs().includes("billing"), slugs("use").includes("billing"), slugs("none").includes("billing")]).toEqual([true, true, true]);
  });

  test("what only owners and admins can open is found only by them", () => {
    for (const [query, path] of [
      ["per person", "/settings/usage/people"], ["daily spend", "/settings/billing/spending"], ["latency", "/settings/api/requests"],
      ["grants", "/settings/integrations/permissions"], ["denied", "/settings/organization/audit"],
      ["trace", "/settings/diagnostics/executions"], ["oom", "/settings/diagnostics/stability"],
    ] as const) {
      expect(settingsNavigation(query, { admin: true }).rows.map((row) => row.path)).toContain(path);
      expect(settingsNavigation(query).rows.map((row) => row.path)).not.toContain(path);
      expect(ORGANIZATION_REPORTS.some((report) => `/settings/${report.path}` === path)).toBe(true);
    }
  });
});

describe("Workspace selection", () => {
  test("store selection wins over stale auth and bootstrap, regardless of workspace kind", () => {
    const selection = settingsWorkspace(team.id, me, undefined, personal);
    expect(selection.current).toBe(team);
    expect(selection.workspaces).toEqual([personal, team]);
    expect(settingsWorkspace(null, me, undefined, team).current).toBe(personal);
    expect(settingsWorkspace(null, undefined, undefined, personal).workspaces).toEqual([personal]);
  });

  test("never borrow another workspace while a membership list is refreshing", () => {
    expect(settingsWorkspace("created", me, [personal], team).current).toBeUndefined();
    expect(settingsWorkspace(team.id, me, [personal], team).current).toBe(team);
    const renamed = { ...team, name: "New name" };
    expect(settingsWorkspace(team.id, me, [renamed], team).current).toBe(renamed);
  });

  test("budget storage keys isolate both workspace and account", () => {
    const key = monthlyBudgetKey("alex", personal.id);
    expect(key).not.toBe(monthlyBudgetKey("alex", team.id));
    expect(key).not.toBe(monthlyBudgetKey("sam", personal.id));
    expect(monthlyBudgetKey("alex")).toBeNull();
  });
});

const renderSettings = (path: string, workspace: Workspace) =>
  render(path, workspace, <Routes><Route path="/settings/*" element={<SettingsLayout />} /></Routes>);
const renderList = (path: string, workspace: Workspace, touch = false) => render(path, workspace, <SettingsNavigation backTo="/threads/t1" touch={touch} />);

function render(path: string, workspace: Workspace, content: React.ReactNode): string {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { ...me, workspaces: [workspace], activeWorkspaceId: workspace.id });
  queryClient.setQueryData(workspaceKeys.all, [workspace]);
  queryClient.setQueryData(workspaceKeys.members(workspace.id), []);
  queryClient.setQueryData(workspaceKeys.invitations(workspace.id), []);
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[path]}>
      <WebNavigationProvider>
        <CoreProvider
          platform={{
            isDesktop: false, os: "web", apiBaseUrl: "https://example.com",
            wsBaseUrl: "wss://example.com", openExternal: () => undefined,
          }}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>
            {content}
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("the pages", () => {
  test("Organization: an admin changes it, a member reads it, only an owner sees Delete", () => {
    const owner = renderSettings("/settings/organization", { ...personal, issuePrefix: "ACME" });
    expect(owner).toContain('aria-label="Change the logo"');
    expect(owner).toContain('value="ACME"');
    expect(owner).toContain("Delete organization");
    expect(owner).toContain('href="/settings/organization/audit"');
    const member = renderSettings("/settings/organization", team);
    expect(member).not.toContain('aria-label="Change the logo"');
    expect(member).not.toContain("Delete organization");
    expect(member).not.toContain('href="/settings/organization/audit"');
    expect(member).toMatch(/<input[^>]*disabled=""[^>]*aria-label="Name of the organization"|<input[^>]*aria-label="Name of the organization"[^>]*disabled=""/);
  });

  test("the only organization, and the one a server starts with, can't be deleted", () => {
    expect(keepsOrganization(personal, [personal])).toBeDefined();
    expect(keepsOrganization({ id: "default" }, [{ id: "default" }, team])).toBeDefined();
    expect(keepsOrganization(personal, [personal, team])).toBeUndefined();
  });

  test("Members: a member has no way to invite", () => {
    expect(renderSettings("/settings/members", personal)).toContain("Create an invite link");
    const html = renderSettings("/settings/members", team);
    expect(html).not.toContain("Create an invite link");
    expect(html).not.toContain("teammate@company.com");
  });

  test("Profile: picture, name, email and how somebody signs in", () => {
    const html = renderSettings("/settings/profile", team);
    expect(html).toContain('src="/alex.png"');
    expect(html).toContain('value="Alex Kim"');
    expect(html).toContain("alex@example.com");
    expect(html).toContain('aria-label="Remove the picture"');
    expect(html).toContain("Email code");
    expect(html).toContain("@alex");
  });

  test("a member who opens a report of the organization leaves it", () => {
    for (const report of ORGANIZATION_REPORTS) {
      expect(renderSettings(`/settings/${report.path.replace(":turnId", "t1")}`, team)).not.toContain("<table");
    }
  });
});

describe("the list", () => {
  test("one list with the open page marked, the organization at the bottom, and no second bar", () => {
    const html = renderList("/settings/integrations/lark", team);
    expect(html.match(/aria-current="page"/g)).toHaveLength(1);
    expect(html).toMatch(/<a[^>]*href="\/settings\/integrations"[^>]*aria-current="page"|<a[^>]*aria-current="page"[^>]*href="\/settings\/integrations"/);
    for (const page of SETTINGS_PAGES) expect(html).toContain(`href="${page.path}"`);
    expect(html).toContain('aria-label="Switch organization, Acme Core"');
    expect(html).toContain('aria-keyshortcuts="/"');
    expect(html).toContain('href="/threads/t1"');
    expect(html).not.toContain('role="tablist"');
  });

  test("on a phone nothing in it is marked", () => {
    expect(renderList("/settings", team, true)).not.toContain('aria-current="page"');
  });
});

test("ways to sign in have names, in a fixed order, also one this version doesn't know", () => {
  expect(signInMethods(["github", "password", "email", "github"]).map((m) => m.label)).toEqual(["Email code", "Password", "GitHub"]);
  expect(signInMethods(["mock_google", "passkey"]).map((m) => m.label)).toEqual(["Google", "passkey"]);
});

test("a picture is cut to the square in its middle", () => {
  expect(middleSquare(400, 300)).toEqual({ x: 50, y: 0, edge: 300 });
  expect(middleSquare(300, 401)).toEqual({ x: 0, y: 51, edge: 300 });
});
