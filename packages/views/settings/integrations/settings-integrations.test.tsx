import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, integrationKeys, queryKeys, workspaceKeys, type AuthMe } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { SettingsLayout } from "../settings-layout";
import { activeSettingsPage, legacySettingsRedirect, settingsNavigation, settingsScope } from "../settings-registry";
import { integrationPath, integrationsWhere, settingsIntegrations, type SettingsIntegration } from "./settings-integrations";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const add = (entry: SettingsIntegration) => undo.push(settingsIntegrations.add(entry));

const forge: SettingsIntegration = {
  id: "forge", scope: "account", title: "Forge", description: "Your own forge", icon: <i>forge</i>, slug: "forge",
  Page: () => <p>The page of the forge</p>, keywords: ["anvil"], options: [{ title: "Forge hooks", keywords: ["bellows"] }], oldPaths: ["/settings/smithy"],
};

function settings(path: string): string {
  const workspace = { id: "w", name: "Acme", slug: "acme", role: "owner" as const, kind: "team" as const, createdAt: "", updatedAt: "" };
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { kind: "user", signedIn: true, userId: "ada", role: "owner", workspaceId: "w", activeWorkspaceId: "w", workspaces: [workspace] } as AuthMe);
  queryClient.setQueryData(workspaceKeys.all, [workspace]);
  queryClient.setQueryData(integrationKeys.list(), [{ id: "forge", status: "connected", summary: "@ada" }]);
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[path]}>
      <WebNavigationProvider>
        <CoreProvider
          platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider><Routes><Route path="/settings/*" element={<SettingsLayout />} /></Routes></TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}
const rowsOn = (path: string) => [...settings(path).matchAll(/href="([^"]+)" data-slot="integration-row"|data-slot="integration-row"[^>]*href="([^"]+)"/g)].map((m) => m[1] ?? m[2]);
const moved = (pathname: string) => legacySettingsRedirect({ pathname, search: "", hash: "" })?.pathname;
const found = (query: string) => settingsNavigation("workspace", query).rows.map((row) => `${row.title} ${row.path}`);

describe("the integrations in Settings", () => {
  test("no two of ours share an address, and none has an address that is in use", () => {
    const paths = settingsIntegrations.all().flatMap((entry) => [integrationPath(entry), ...(entry.oldPaths ?? [])]);
    expect(new Set(paths).size).toBe(paths.length);
    expect(paths).toEqual(paths.map((path) => path.toLowerCase()));
  });

  test("another one: row and status, page, search, and its older address", () => {
    add(forge);
    expect(rowsOn("/settings/account/integrations")).toEqual(["github", "gitlab", "forge"].map((slug) => `/settings/account/integrations/${slug}`));
    expect(rowsOn("/settings/integrations")).toEqual(["/settings/integrations/lark"]);
    expect(settings("/settings/account/integrations")).toContain("@ada");
    expect(settings("/settings/integrations")).toContain("GitHub, GitLab, and Forge are personal:");
    expect(settings("/settings/account/integrations/forge")).toContain("The page of the forge");
    expect(found("anvil")).toEqual(["Forge /settings/account/integrations/forge"]);
    expect(found("bellows")).toEqual(["Forge hooks /settings/account/integrations/forge"]);
    expect(moved("/settings/Smithy/")).toBe("/settings/account/integrations/forge");
    expect(activeSettingsPage("/settings/smithy")?.slug).toBe("account-integrations");
  });

  test("one in the place of GitLab: every address of GitLab leads to it, and the search finds only it", () => {
    add({ ...forge, replaces: "git_hosts" });
    expect(rowsOn("/settings/account/integrations")).toEqual(["/settings/account/integrations/github", "/settings/account/integrations/forge"]);
    for (const old of ["account/integrations/gitlab", "integrations/git-hosts", "smithy"]) expect(moved(`/settings/${old}`)).toBe("/settings/account/integrations/forge");
    expect(moved("/settings/account/integrations/forge")).toBeUndefined();
    expect(found("gitlab")).toEqual([]);
    expect(settings("/settings/account/integrations")).not.toContain("GitLab");
  });

  test("one with the same address as the one it replaces: that address stays", () => {
    add({ ...forge, id: "git_hosts", slug: "gitlab" });
    expect(moved("/settings/account/integrations/gitlab")).toBeUndefined();
    expect(moved("/settings/integrations/git-hosts")).toBe("/settings/account/integrations/gitlab");
    expect(settings("/settings/account/integrations/gitlab")).toContain("The page of the forge");
  });

  test("one whose address differs only in capitals", () => {
    add({ ...forge, id: "git_hosts", slug: "GitLab", oldPaths: ["/settings/Smithy"] });
    for (const old of ["integrations/git-hosts", "smithy"]) expect(moved(`/settings/${old}`)).toBe("/settings/account/integrations/GitLab");
    for (const path of ["gitlab", "GitLab"]) {
      expect(moved(`/settings/account/integrations/${path}`)).toBeUndefined();
      expect(settings(`/settings/account/integrations/${path}`)).toContain("The page of the forge");
    }
  });

  test("one that the workspace shares", () => {
    add({ ...forge, scope: "workspace", order: 5 });
    expect(rowsOn("/settings/integrations")).toEqual(["/settings/integrations/forge", "/settings/integrations/lark"]);
    expect(settingsScope("/settings/integrations/forge")).toBe("workspace");
    expect(moved("/settings/smithy")).toBe("/settings/integrations/forge");
  });

  describe("one in the place of GitLab that says itself whether it is shown", () => {
    const page = "/settings/account/integrations";
    const inPlace = (shown: boolean | undefined) => {
      const entry = { ...forge, replaces: "git_hosts", useShown: () => shown };
      add(entry);
      return integrationsWhere((e) => (e === entry ? shown : true));
    };
    const movedWith = (pathname: string, shown: ReturnType<typeof inPlace>) => legacySettingsRedirect({ pathname, search: "", hash: "" }, shown)?.pathname;
    const foundWith = (query: string, shown: ReturnType<typeof inPlace>) => settingsNavigation("account", query, false, shown).rows.map((row) => row.path);

    test("yes: as without the question", () => {
      const shown = inPlace(true);
      expect(rowsOn(page)).toEqual([`${page}/github`, `${page}/forge`]);
      expect(movedWith(`${page}/gitlab`, shown)).toBe(`${page}/forge`);
      expect(foundWith("anvil", shown)).toEqual([`${page}/forge`]);
    });

    test("no: GitLab is back with its row, page, addresses and search", () => {
      const shown = inPlace(false);
      expect(rowsOn(page)).toEqual([`${page}/github`, `${page}/gitlab`]);
      expect(settings("/settings/integrations")).toContain("GitHub and GitLab are personal:");
      expect(movedWith(`${page}/gitlab`, shown)).toBeUndefined();
      expect(movedWith("/settings/integrations/git-hosts", shown)).toBe(`${page}/gitlab`);
      expect(foundWith("merge request", shown)).toEqual([`${page}/gitlab`]);
      expect(foundWith("anvil", shown)).toEqual([]);
      expect(settings(`${page}/gitlab`)).not.toContain("The page of the forge");
      expect(settings(`${page}/gitlab`)).not.toContain("integration-placeholder");
      expect(settings(`${page}/forge`)).not.toContain("The page of the forge");
    });

    test("not known yet: a placeholder in its place, no jump, and the search says nothing", () => {
      const shown = inPlace(undefined);
      const list = settings(page);
      expect(rowsOn(page)).toEqual([`${page}/github`]);
      expect(list.match(/min-h-16/g)).toHaveLength(2);
      expect(settings("/settings/integrations")).toContain("GitHub is personal:");
      for (const path of [`${page}/gitlab`, `${page}/forge`, "/settings/smithy", "/settings/integrations/git-hosts"]) {
        expect(movedWith(path, shown)).toBeUndefined();
        expect(activeSettingsPage(path, shown)?.slug).toBe("account-integrations");
        expect(settings(path)).toContain("integration-placeholder");
      }
      expect([...foundWith("anvil", shown), ...foundWith("merge request", shown)]).toEqual([]);
    });
  });
});
