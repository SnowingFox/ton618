import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { MemoryRouter, useLocation, useNavigate } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  createMemoryStorage,
  openPersonStorage,
  queryKeys,
  setCoreStorageAdapter,
  useAcceptInvitation,
  useAcceptInviteLink,
  useComposerStore,
  useCreateWorkspace,
  useLogout,
  usePasswordLogin,
  useSwitchWorkspace,
  useThreadInteractionStore,
  useThreadStreamStore,
  useVerifyEmailOtp,
  useWorkspaceStore,
  workspaceKeys,
  type PlatformAdapter,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useSettingsWorkspace } from "./settings-workspace";
import { useMonthlyBudget } from "./usage/budget-store";
import { clearRecentMentions, loadRecentMentions, rememberMention } from "../composer/recent-mentions";
import { useWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";
import {
  appendCachedShellBytes,
  shellCacheKey,
  shellSessionCache,
} from "../workspace-panel/shell-session-cache";
import { getSideChatStore } from "../workspace-panel/side-chat-store";
import { getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const origFetch = globalThis.fetch;

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function seedUserAState(queryClient: ReturnType<typeof createDefaultQueryClient>): void {
  useWorkspaceStore.getState().setActiveWorkspaceId("ws-alice");
  useWorkspaceStore.getState().setCsrfToken("csrf-alice");
  useWorkspaceStore.getState().setLastUserId("u-alice");
  openPersonStorage("u-alice", null);
  useComposerStore.getState().setDraft("th-alice", "Alice confidential draft");
  useComposerStore.getState().setSelectedProjectId("proj-alice");
  useThreadInteractionStore.getState().enqueueSteer("th-alice", {
    id: "st-alice",
    text: "Alice queued steer",
    turnId: "turn-alice",
    baseline: 0,
    status: "queued",
    createdAt: Date.now(),
  });
  useThreadStreamStore.getState().addOptimisticTurn("th-alice", {
    id: "optimistic-alice",
    threadId: "th-alice",
    userMessage: "Alice prompt",
    harness: "claude-code",
    modelKey: "m",
    routeId: "r",
    status: "running",
    startedAt: "2026-12-20T10:00:00Z",
  });
  getWorkspacePanelStore().openTab("th-alice", "files");
  getSideChatStore().createSideChat("th-alice", "Alice side question");
  appendCachedShellBytes(
    shellCacheKey("th-alice", "shell:sb-alice"),
    "sb-alice",
    new Uint8Array([65, 66]),
    "/workspace",
  );
  rememberMention({
    key: "captain:cap-alice",
    category: "captains",
    label: "Alice Captain",
    token: "alice",
    attachment: {
      id: "mention:captain:cap-alice",
      kind: "captain",
      name: "Alice Captain",
      ref: "cap-alice",
      token: "captain:alice",
    },
  });

  queryClient.setQueryData(queryKeys.drive.summary("cap-alice"), { files: 7 });
  queryClient.setQueryData(queryKeys.cloud.lists(), { sandboxes: [{ id: "sb-alice" }] });
  queryClient.setQueryData(queryKeys.outcomes.all, [{ id: "out-alice" }]);
  queryClient.setQueryData(queryKeys.workstreams.all, [{ id: "ws-stream-alice" }]);
  queryClient.setQueryData(queryKeys.automations.all, [{ id: "auto-alice" }]);
  queryClient.setQueryData(queryKeys.flows.all, [{ id: "flow-alice" }]);
  queryClient.setQueryData(queryKeys.threads.detail("th-alice"), { thread: { id: "th-alice" } });
}

describe("SPA sign-out, sign-in & workspace switch state isolation (TON-292)", () => {
  const storage = createMemoryStorage();

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
    useWorkspaceStore.getState().clear();
    getWorkspacePanelStore().resetAll();
    getSideChatStore().resetAll();
    shellSessionCache.clear();
    clearRecentMentions();
  });

  afterEach(() => {
    globalThis.fetch = origFetch;
    useWorkspaceStore.getState().clear();
  });

  test("useLogout clears QueryClient, persisted stores, workspace tabs, shellSessionCache, and navigates to /signin", async () => {
    let logoutCalled = false;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (new URL(url).pathname === "/api/auth/logout") {
        logoutCalled = true;
        return jsonResponse({ ok: true });
      }
      return jsonResponse({});
    }) as typeof fetch;

    const queryClient = createDefaultQueryClient();
    seedUserAState(queryClient);

    let pathname = "/settings/profile";
    let triggerSignOut: (() => Promise<void>) | null = null;
    let tabsAfter: Record<string, unknown> = {};

    function Harness(): null {
      pathname = useLocation().pathname;
      const navigate = useNavigate();
      const logout = useLogout();
      const openDocument = useWorkspacePanelStore((s) => s.openDocument);
      tabsAfter = useWorkspacePanelStore((s) => s.byThread);
      React.useEffect(() => {
        openDocument("th-alice", "file", "src/secret.ts");
      }, [openDocument]);
      triggerSignOut = async () => {
        await logout.mutateAsync();
        navigate("/signin", { replace: true });
      };
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <MemoryRouter initialEntries={["/settings/profile"]}>
          <Harness />
        </MemoryRouter>
      </CoreProvider>,
    );

    try {
      await triggerSignOut!();
      await new Promise((r) => setTimeout(r, 20));

      expect(logoutCalled).toBe(true);
      expect(pathname).toBe("/signin");
      expect(queryClient.getQueryCache().getAll().length).toBe(0);
      expect(useComposerStore.getState().draftsByThread).toEqual({});
      expect(useThreadInteractionStore.getState().steerQueueByThread).toEqual({});
      expect(useThreadStreamStore.getState().threads).toEqual({});
      expect(getWorkspacePanelStore().byThread).toEqual({});
      expect(getSideChatStore().byThread).toEqual({});
      expect(tabsAfter).toEqual({});
      expect(shellSessionCache.size).toBe(0);
      expect(loadRecentMentions()).toEqual([]);
      expect(useWorkspaceStore.getState().activeWorkspaceId).toBeNull();
    } finally {
      root.unmount();
    }
  });

  test("SPA sign-in (usePasswordLogin & useVerifyEmailOtp) clears previous user's stores, queryClient, and shellSessionCache", async () => {
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/auth/password/login") || url.endsWith("/api/auth/email/verify")) {
        return jsonResponse({
          ok: true,
          user: { id: "u-bob" },
          workspaceId: "ws-bob",
          csrfToken: "csrf-bob",
        });
      }
      return jsonResponse({});
    }) as typeof fetch;

    for (const mode of ["password", "otp"] as const) {
      const queryClient = createDefaultQueryClient();
      seedUserAState(queryClient);

      let trigger: (() => Promise<void>) | null = null;
      function Harness(): null {
        const pw = usePasswordLogin();
        const otp = useVerifyEmailOtp();
        trigger = async () => {
          if (mode === "password") {
            await pw.mutateAsync({ username: "bob", password: "secretpassword" });
          } else {
            await otp.mutateAsync({ email: "bob@example.com", code: "123456" });
          }
        };
        return null;
      }

      const root = mountHeadless(
        <CoreProvider
          platform={PLATFORM}
          storage={storage}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <Harness />
        </CoreProvider>,
      );

      try {
        await trigger!();
        expect(queryClient.getQueryCache().getAll().length).toBe(0);
        expect(useComposerStore.getState().draftsByThread).toEqual({});
        expect(useThreadInteractionStore.getState().steerQueueByThread).toEqual({});
        expect(useThreadStreamStore.getState().threads).toEqual({});
        expect(getWorkspacePanelStore().byThread).toEqual({});
        expect(getSideChatStore().byThread).toEqual({});
        expect(shellSessionCache.size).toBe(0);
        expect(useWorkspaceStore.getState().activeWorkspaceId).toBe("ws-bob");
        expect(useWorkspaceStore.getState().csrfToken).toBe("csrf-bob");
        expect(useWorkspaceStore.getState().lastUserId).toBe("u-bob");
      } finally {
        root.unmount();
      }
    }
  });

  test("Settings selections follow successful switches and keep a separate budget in each workspace", async () => {
    const budgetStorage = createMemoryStorage();
    budgetStorage.setItem("ton618.usage.monthlyBudgetUsd", "999");
    const workspaces = [
      { id: "a", name: "Personal", kind: "personal", role: "owner" },
      { id: "b", name: "Acme Core", kind: "team", role: "member" },
    ];
    let active = workspaces[0]!;
    const queryClient = createDefaultQueryClient();
    const auth = () => ({
      userId: "alex", workspaceId: active.id, activeWorkspaceId: active.id, workspaces, signedIn: true,
    });
    queryClient.setQueryData(queryKeys.auth.me(), auth());
    queryClient.setQueryData(workspaceKeys.all, workspaces);
    useWorkspaceStore.getState().setActiveWorkspaceId(active.id);
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (path === "/api/workspaces/switch") {
        const id = JSON.parse(String(init?.body)).workspaceId;
        const next = workspaces.find((ws) => ws.id === id);
        if (!next) return jsonResponse({ message: "Unknown workspace" }, 404);
        active = next;
        return jsonResponse(next);
      }
      if (path === "/api/workspaces") return jsonResponse(workspaces);
      if (path === "/api/auth/me") return jsonResponse(auth());
      if (path === "/api/bootstrap") return jsonResponse({ workspace: active });
      throw new Error(`Unexpected request to ${path}`);
    }) as typeof fetch;

    let selected: string | undefined;
    let switchTo: (id: string) => Promise<unknown>;
    let budget: ReturnType<typeof useMonthlyBudget>;
    function Harness(): null {
      selected = useSettingsWorkspace().current?.name;
      switchTo = useSwitchWorkspace().mutateAsync;
      budget = useMonthlyBudget();
      return null;
    }

    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} storage={budgetStorage} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <Harness />
      </CoreProvider>,
    );
    try {
      expect(selected).toBe("Personal");
      expect(budget![0]).toBeNull();
      budget![1](120);
      await switchTo!("b");
      expect(selected).toBe("Acme Core");
      expect(budget![0]).toBeNull();
      budget![1](60);
      await expect(switchTo!("removed")).rejects.toThrow();
      expect(selected).toBe("Acme Core");
      expect(budget![0]).toBe(60);
      await switchTo!("a");
      expect(selected).toBe("Personal");
      expect(budget![0]).toBe(120);
    } finally {
      root.unmount();
      queryClient.clear();
    }
  });

  test("workspace switch, create, acceptInvitation, and acceptInviteLink remove workspace queries and reset stream + shell cache", async () => {
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/switch")) return jsonResponse({ id: "ws-b", name: "B" });
      if (url.endsWith("/api/workspaces")) return jsonResponse({ id: "ws-b", name: "B" });
      if (url.includes("/invitations/") && url.endsWith("/accept")) {
        return jsonResponse({ id: "inv-1", workspaceId: "ws-b" });
      }
      if (url.includes("/invite-links/") && url.endsWith("/accept")) {
        return jsonResponse({ workspaceId: "ws-b", workspaceName: "B" });
      }
      return jsonResponse({});
    }) as typeof fetch;

    for (const action of ["switch", "create", "invitation", "invite-link"] as const) {
      const queryClient = createDefaultQueryClient();
      seedUserAState(queryClient);

      let run: (() => Promise<void>) | null = null;
      function Harness(): null {
        const sw = useSwitchWorkspace();
        const cr = useCreateWorkspace();
        const inv = useAcceptInvitation();
        const link = useAcceptInviteLink();
        run = async () => {
          if (action === "switch") await sw.mutateAsync("ws-b");
          else if (action === "create") await cr.mutateAsync({ name: "B", kind: "team" });
          else if (action === "invitation") await inv.mutateAsync("inv-1");
          else await link.mutateAsync("tok-1");
        };
        return null;
      }

      const root = mountHeadless(
        <CoreProvider
          platform={PLATFORM}
          storage={storage}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <Harness />
        </CoreProvider>,
      );

      try {
        await run!();
        expect(useWorkspaceStore.getState().activeWorkspaceId).toBe("ws-b");
        expect(queryClient.getQueryData(queryKeys.drive.summary("cap-alice"))).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.cloud.lists())).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.outcomes.all)).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.workstreams.all)).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.automations.all)).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.flows.all)).toBeUndefined();
        expect(queryClient.getQueryData(queryKeys.threads.detail("th-alice"))).toBeUndefined();
        expect(useThreadStreamStore.getState().threads).toEqual({});
        expect(shellSessionCache.size).toBe(0);
        expect(useComposerStore.getState().selectedProjectId).toBeNull();
      } finally {
        root.unmount();
      }
    }
  });
});
