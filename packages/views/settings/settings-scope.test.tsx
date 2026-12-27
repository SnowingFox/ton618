import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import {
  CoreProvider, createDefaultQueryClient, queryKeys, workspaceKeys,
  type AuthMe, type Workspace,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { SettingsLayout } from "./settings-layout";
import {
  SETTINGS_PAGES, activeSettingsPage, legacySettingsRedirect, settingsIndex, settingsNavigation, settingsScope,
} from "./settings-registry";
import { settingsWorkspace } from "./settings-workspace";
import { monthlyBudgetKey } from "./usage/budget-store";

const personal: Workspace = {
  id: "a", name: "Personal", slug: "personal", role: "owner", kind: "personal",
  createdAt: "", updatedAt: "",
};
const team: Workspace = { ...personal, id: "b", name: "Acme Core", slug: "acme", role: "member", kind: "team" };
const me: AuthMe = {
  kind: "user", signedIn: true, userId: "alex", role: "owner",
  name: "Alex Kim", email: "alex@example.com", avatarUrl: "/alex.png",
  workspaceId: personal.id, activeWorkspaceId: personal.id, workspaces: [personal, team],
};

describe("Settings routes", () => {
  test("the two sidebars partition the full registry and agree with each deep link", () => {
    const account = ["account", "account-integrations", "general", "appearance", "shortcuts", "diagnostics", "updates"];
    const workspace = [
      "workspace", "integrations", "models", "harnesses", "mcp", "machines", "git",
      "api-keys", "usage", "billing",
    ];
    for (const scope of ["account", "workspace"] as const) {
      const pages = settingsNavigation(scope, "   ").groups.flatMap((group) => group.pages);
      expect(pages.map((page) => page.slug)).toEqual(scope === "account" ? account : workspace);
      for (const page of pages) expect(settingsScope(page.path)).toBe(scope);
    }
    expect(SETTINGS_PAGES).toHaveLength(account.length + workspace.length);
  });

  test("GitHub is the person's own, with every older link, also those of GitLab; Lark is the workspace's", () => {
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

  test("legacy links preserve the exact query and fragment and leave the callback alone", () => {
    const search = "?installed=1&next=a%20b&next=%2Fsetup";
    const hash = "#link%2Faccount";
    for (const [from, to] of [
      ["connectors", "integrations/lark"], ["devboxes", "machines"],
      ["github", "account/integrations/github"], ["github-app", "account/integrations/github"],
      ["integrations/github", "account/integrations/github"], ["integrations/git-hosts", "account/integrations"], ["account/integrations/gitlab", "account/integrations"],
    ]) {
      expect(legacySettingsRedirect({ pathname: `/settings/${from}/`, search, hash })).toEqual({
        pathname: `/settings/${to}`, search, hash,
      });
    }
    expect(legacySettingsRedirect({ pathname: "/settings/github-app/callback", search, hash })).toBeUndefined();
  });

  test("compact list keeps the originating scope without overriding a page's own scope", () => {
    for (const scope of ["workspace", "account"] as const) {
      const url = new URL(settingsIndex(scope), "https://example.com");
      expect(settingsScope(url.pathname, url.searchParams.get("scope"))).toBe(scope);
    }
    expect(settingsScope("/settings/account", "workspace")).toBe("account");
    expect(settingsScope("/settings/models", "account")).toBe("workspace");
  });
});

describe("Search across Settings", () => {
  test("matching options link into the other scope, including nested pages", () => {
    const hosts = settingsNavigation("workspace", "  reconnect  ");
    expect(hosts.groups.map((group) => group.label)).toEqual(["Account"]);
    expect(hosts.rows[0]?.path).toBe("/settings/account/integrations/github");
    expect(hosts.destination).toBe("/settings/account/integrations/github");
    expect(settingsNavigation("workspace", "change password").destination).toBe("/settings/account");
    expect(settingsNavigation("account", "devices").destination).toBe("/settings/machines");
    expect(settingsNavigation("account", "allow private threads").destination).toBe("/settings/workspace");
    expect(settingsScope(hosts.rows[0]!.path)).toBe("account");
    const theme = settingsNavigation("workspace", "dark");
    expect(theme.groups[0]?.pages[0]?.path).toBe("/settings/appearance");
    expect(settingsScope(theme.rows[0]!.path)).toBe("account");
    expect(settingsNavigation("account", "no such setting").groups).toEqual([]);
  });

  test("a shared term returns both scopes and clearing it restores scoped navigation", () => {
    const labels = settingsNavigation("workspace", "devices").groups.map((group) => group.label);
    expect(labels).toEqual(["Account", "Workspace"]);
    expect(settingsNavigation("workspace", "").rows).toEqual([]);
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

function renderSettings(path: string, workspace: Workspace): string {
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
            <Routes><Route path="/settings/*" element={<SettingsLayout />} /></Routes>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("Settings shell", () => {
  test("a single workspace still has a named menu and no kind toggle", () => {
    const html = renderSettings("/settings/workspace", personal);
    expect(html).toContain('aria-label="Switch workspace, Personal"');
    expect(html).not.toContain('aria-label="Workspace settings, Personal"');
    expect(html).toContain('aria-keyshortcuts="/"');
    expect(html).toContain('href="/settings/integrations"');
    expect(html).not.toContain('href="/settings/appearance"');
    expect(html).not.toContain("Workspace kind");
    expect(html).toContain("Edit workspace name");
  });

  test("an admin in a different workspace has no edit actions for a member workspace", () => {
    const html = renderSettings("/settings/workspace", team);
    expect(html).toContain("Member view");
    expect(html).not.toContain("Edit workspace name");
    expect(html).not.toContain("Create an invite link");
  });

  test("Account offers both a direct workspace link and a workspace menu", () => {
    const html = renderSettings("/settings/account", team);
    expect(html).toContain('aria-label="Workspace settings, Acme Core"');
    expect(html).toContain('href="/settings/workspace"');
    expect(html).toContain('aria-label="Switch workspace, Acme Core"');
    expect(html).toContain('src="/alex.png"');
    expect(html).toContain("Alex Kim");
    expect(html).toContain("alex@example.com");
  });

  test("Account shows user preferences only", () => {
    const html = renderSettings("/settings/account", team);
    expect(html).toContain('href="/settings/appearance"');
    expect(html).toContain('href="/settings/account/integrations"');
    expect(html).not.toContain('href="/settings/billing"');
    expect(html).not.toContain('href="/settings/integrations"');
  });
});
