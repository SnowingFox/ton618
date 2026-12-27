import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, integrationKeys, queryKeys, workspaceKeys, type AuthMe } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { SettingsLayout } from "../settings-layout";
import { activeSettingsPage, legacySettingsRedirect, settingsNavigation, settingsScope } from "../settings-registry";
import { integrationPath, integrationsWhere, settingsIntegrations, useIsCodeProvider, type SettingsIntegration } from "./settings-integrations";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const add = (entry: SettingsIntegration) => undo.push(settingsIntegrations.add(entry));

const forge: SettingsIntegration = {
  id: "forge", scope: "account", title: "Forge", description: "Your own forge", icon: <i>forge</i>, slug: "forge",
  Page: () => <p>The page of the forge</p>, keywords: ["anvil"], options: [{ title: "Forge hooks", keywords: ["bellows"] }], oldPaths: ["/settings/smithy"],
};

function settings(path: string, codeProvider?: { id: string; name: string } | null): string {
  const workspace = { id: "w", name: "Acme", slug: "acme", role: "owner" as const, kind: "team" as const, createdAt: "", updatedAt: "" };
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { kind: "user", signedIn: true, userId: "ada", role: "owner", workspaceId: "w", activeWorkspaceId: "w", workspaces: [workspace] } as AuthMe);
  queryClient.setQueryData(workspaceKeys.all, [workspace]);
  queryClient.setQueryData(queryKeys.bootstrap(), { workspace, ...(codeProvider === undefined ? {} : { codeProvider }) });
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
const rowsOn = (path: string, codeProvider?: { id: string; name: string } | null) => [...settings(path, codeProvider).matchAll(/href="([^"]+)" data-slot="integration-row"|data-slot="integration-row"[^>]*href="([^"]+)"/g)].map((m) => m[1] ?? m[2]);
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
    expect(rowsOn("/settings/account/integrations")).toEqual(["github", "forge"].map((slug) => `/settings/account/integrations/${slug}`));
    expect(rowsOn("/settings/integrations")).toEqual(["/settings/integrations/lark"]);
    expect(settings("/settings/account/integrations")).toContain("@ada");
    expect(settings("/settings/account/integrations/forge")).toContain("The page of the forge");
    expect(found("anvil")).toEqual(["Forge /settings/account/integrations/forge"]);
    expect(found("bellows")).toEqual(["Forge hooks /settings/account/integrations/forge"]);
    expect(moved("/settings/Smithy/")).toBe("/settings/account/integrations/forge");
    expect(activeSettingsPage("/settings/smithy")?.slug).toBe("account-integrations");
  });

  test("one in the place of GitHub: every address of GitHub leads to it, and the search finds only it", () => {
    add({ ...forge, replaces: "github" });
    expect(rowsOn("/settings/account/integrations")).toEqual(["/settings/account/integrations/forge"]);
    for (const old of ["account/integrations/github", "github", "integrations/github", "smithy"]) expect(moved(`/settings/${old}`)).toBe("/settings/account/integrations/forge");
    expect(moved("/settings/account/integrations/forge")).toBeUndefined();
    expect(found("github").filter((row) => row.endsWith("/github"))).toEqual([]);
  });

  test("one with the same address as the one it replaces, also when it differs only in capitals: that address stays", () => {
    for (const slug of ["github", "GitHub"]) {
      const back = settingsIntegrations.add({ ...forge, id: "github", slug });
      for (const path of ["github", "GitHub"]) {
        expect(moved(`/settings/account/integrations/${path}`)).toBeUndefined();
        expect(settings(`/settings/account/integrations/${path}`)).toContain("The page of the forge");
      }
      expect(moved("/settings/github")).toBe(`/settings/account/integrations/${slug}`);
      back();
    }
  });

  test("only the code provider of the server has a row (TON-537)", () => {
    add({ ...forge, useShown: () => useIsCodeProvider("forge") });
    const page = "/settings/account/integrations";
    expect(rowsOn(page)).toEqual([`${page}/github`]);
    expect(rowsOn(page, { id: "forge", name: "Forge" })).toEqual([`${page}/forge`]);
    expect(rowsOn(page, null)).toEqual([]);
    expect(settings(`${page}/github`, { id: "forge", name: "Forge" })).not.toContain("Your account");
    const none = integrationsWhere((entry) => entry.scope !== "account");
    expect(settingsNavigation("account", "", false, none).groups.flatMap((g) => g.pages).map((p) => p.slug)).not.toContain("account-integrations");
  });

  test("the older addresses of GitLab lead to the list", () => {
    for (const old of ["/settings/account/integrations/gitlab", "/settings/integrations/git-hosts/"]) expect(moved(old)).toBe("/settings/account/integrations");
    expect(found("gitlab")).toEqual([]);
  });

  test("one that the workspace shares", () => {
    add({ ...forge, scope: "workspace", order: 5 });
    expect(rowsOn("/settings/integrations")).toEqual(["/settings/integrations/forge", "/settings/integrations/lark"]);
    expect(settingsScope("/settings/integrations/forge")).toBe("workspace");
    expect(moved("/settings/smithy")).toBe("/settings/integrations/forge");
  });

  describe("one in the place of GitHub that says itself whether it is shown", () => {
    const page = "/settings/account/integrations";
    const inPlace = (shown: boolean | undefined) => {
      const entry = { ...forge, replaces: "github", useShown: () => shown };
      add(entry);
      return integrationsWhere((e) => (e === entry ? shown : true));
    };
    const movedWith = (pathname: string, shown: ReturnType<typeof inPlace>) => legacySettingsRedirect({ pathname, search: "", hash: "" }, shown)?.pathname;
    const foundWith = (query: string, shown: ReturnType<typeof inPlace>) => settingsNavigation("account", query, false, shown).rows.map((row) => row.path);

    test("yes: as without the question", () => {
      const shown = inPlace(true);
      expect(rowsOn(page)).toEqual([`${page}/forge`]);
      expect(movedWith(`${page}/github`, shown)).toBe(`${page}/forge`);
      expect(foundWith("anvil", shown)).toEqual([`${page}/forge`]);
    });

    test("no: GitHub is back with its row, page, addresses and search", () => {
      const shown = inPlace(false);
      expect(rowsOn(page)).toEqual([`${page}/github`]);
      expect(movedWith(`${page}/github`, shown)).toBeUndefined();
      expect(movedWith("/settings/integrations/github", shown)).toBe(`${page}/github`);
      expect(foundWith("reconnect", shown)).toContain(`${page}/github`);
      expect(foundWith("anvil", shown)).toEqual([]);
      for (const path of ["github", "forge"]) expect(settings(`${page}/${path}`)).not.toContain("The page of the forge");
      expect(settings(`${page}/github`)).not.toContain("integration-placeholder");
    });

    test("not known yet: a placeholder in its place, no jump, and the search says nothing", () => {
      const shown = inPlace(undefined);
      const list = settings(page);
      expect(rowsOn(page)).toEqual([]);
      expect(list.match(/min-h-16/g)).toHaveLength(1);
      for (const path of [`${page}/github`, `${page}/forge`, "/settings/smithy", "/settings/integrations/github"]) {
        expect(movedWith(path, shown)).toBeUndefined();
        expect(activeSettingsPage(path, shown)?.slug).toBe("account-integrations");
        expect(settings(path)).toContain("integration-placeholder");
      }
      expect([...foundWith("anvil", shown), ...foundWith("reconnect", shown).filter((path) => path.startsWith(page))]).toEqual([]);
    });
  });
});
