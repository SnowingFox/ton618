import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import type * as React from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import {
  CoreProvider, createDefaultQueryClient, queryKeys, workspaceKeys,
  type AuthMe, type WhoAmI, type Workspace,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { AdminLayout } from "../admin/admin-layout";
import { WebNavigationProvider } from "../navigation/web";
import { useFakeDom } from "../workspace-panel/fake-dom-fixtures";
import { SettingsLayout } from "./settings-layout";

// TON-392: an unknown address under /settings or /admin was added to itself without end.

const workspace: Workspace = {
  id: "a", name: "Personal", slug: "personal", role: "owner", kind: "personal", createdAt: "", updatedAt: "",
};
const me: AuthMe = {
  kind: "user", signedIn: true, userId: "alex", role: "owner", name: "Alex Kim", email: "alex@example.com",
  workspaceId: "a", activeWorkspaceId: "a", workspaces: [workspace],
};

const mount = useFakeDom();
const realFetch = globalThis.fetch;
beforeAll(() => {
  globalThis.fetch = (() => new Promise<Response>(() => undefined)) as unknown as typeof fetch; // pages keep loading
});
afterAll(() => {
  globalThis.fetch = realFetch;
});

/** The addresses the app goes through from `path`, until it stays at one (or clearly never will). */
async function visited(path: string): Promise<string[]> {
  const seen: string[] = [];
  function Address(): null {
    const { pathname, search, hash } = useLocation();
    const at = pathname + search + hash;
    if (seen.at(-1) !== at) seen.push(at);
    return null;
  }
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), me);
  queryClient.setQueryData(
    queryKeys.auth.whoami(),
    { kind: "user", role: "owner", operator: true, userId: "alex", workspaceId: "a", workspaceKind: "team", workspaceMemberCount: 2 } as WhoAmI,
  );
  queryClient.setQueryData(workspaceKeys.all, [workspace]);
  const platform = {
    isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined,
  } as const;
  const app: React.ReactNode = (
    <MemoryRouter initialEntries={[path]}>
      <WebNavigationProvider>
        <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Address />
            <Routes>
              <Route path="/settings/*" element={<SettingsLayout />} />
              <Route path="/admin/*" element={<AdminLayout />} />
            </Routes>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>
  );
  mount(app);
  for (let settled = 0; settled < 5 && seen.length < 6; ) {
    const before = seen.length;
    await new Promise((resolve) => setTimeout(resolve, 10));
    settled = seen.length === before ? settled + 1 : 0;
  }
  queryClient.clear();
  return seen;
}

const QUERY = "?from=mail&next=%2Fsetup#link%2Faccount";

describe("unknown addresses arrive after one redirect", () => {
  for (const [from, to] of [
    ["/settings/people", "/settings/general"],
    ["/settings/members/invite", "/settings/general"],
    // Under a page of the organization.
    ["/settings/models/unknown", "/settings/general"],
    ["/settings/integrations/unknown", "/settings/general"],
    ["/admin/unknown", "/admin/overview"],
    ["/admin/unknown/deeper", "/admin/overview"],
    ["/admin/runs/turn-1/unknown", "/admin/overview"],
  ] as const) {
    test(from, async () => {
      expect(await visited(from)).toEqual([from, to]);
      expect(await visited(from + QUERY)).toEqual([from + QUERY, to + QUERY]);
    });
  }

  test("/settings, also with the scope of older links", async () => {
    expect(await visited("/settings")).toEqual(["/settings", "/settings/general"]);
    expect(await visited("/settings?scope=workspace")).toEqual(["/settings?scope=workspace", "/settings/general?scope=workspace"]);
  });

  test("the addresses from before the one list", async () => {
    for (const [from, to] of [
      ["account", "profile"], ["workspace", "organization"], ["machines", "devices"], ["devboxes", "devices"], ["api-keys", "api"],
    ]) {
      expect(await visited(`/settings/${from}${QUERY}`)).toEqual([`/settings/${from}${QUERY}`, `/settings/${to}${QUERY}`]);
    }
  });

  test("/admin", async () => {
    expect(await visited("/admin")).toEqual(["/admin", "/admin/overview"]);
  });

  test("known addresses stay", async () => {
    for (const path of ["/settings/general", "/settings/members", "/settings/account/integrations", "/settings/usage/people", "/admin/overview", "/admin/updates"]) {
      expect(await visited(path)).toEqual([path]);
    }
  });
});
