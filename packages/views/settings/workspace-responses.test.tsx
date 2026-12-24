import { afterEach, describe, expect, test } from "bun:test";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, queryKeys,
  resetClientStateForAuthChange, setCoreStorageAdapter,
  useApiKeys, useBillingAccount, useChangePlan, useCreateApiKey, useCreateMachine,
  useMachines, useSwitchWorkspace, useUpdatePreferences, useWakeMachine, useWhoAmI, useWorkspaceStore,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const originalFetch = globalThis.fetch;

afterEach(() => {
  globalThis.fetch = originalFetch;
  useWorkspaceStore.getState().clear();
});

function gate() {
  let open!: () => void;
  const ready = new Promise<void>((resolve) => { open = resolve; });
  return { ready, open };
}

function mountSettings(start: string, deferLists = false) {
  const storage = createMemoryStorage();
  setCoreStorageAdapter(storage);
  useWorkspaceStore.getState().setLastUserId("alex");
  useWorkspaceStore.getState().setActiveWorkspaceId(start);
  const client = createDefaultQueryClient();
  const started = gate();
  const release = gate();
  let pending = 0;
  const listSignals: AbortSignal[] = [];
  const role = (id: string) => id === "a" ? "owner" : "member";
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input)).pathname;
    const id = new Headers(init?.headers).get("X-Workspace-ID")!;
    if (path === "/api/workspaces/switch") {
      const next = JSON.parse(String(init?.body)).workspaceId;
      return Response.json({ id: next, role: role(next) });
    }
    if (init?.method === "POST" || init?.method === "PATCH") {
      if (++pending === 5) started.open();
      await release.ready;
      if (path === "/api/preferences") return Response.json(JSON.parse(String(init.body)));
      if (path === "/api/api-keys") {
        return Response.json({ key: { id: "late-key", workspaceId: id }, secret: "shown-once" });
      }
      if (path === "/api/admin/billing/plan") return Response.json({ workspaceId: id, planId: "pro" });
      if (path === "/api/machines" || path === "/api/machines/wake-me/wake") {
        return Response.json({ id: path.endsWith("/wake") ? "wake-me" : "late-machine", state: "ready", workspaceId: id });
      }
    }
    if (deferLists && id === start && (path === "/api/api-keys" || path === "/api/machines")) {
      // Simulate a transport which still resolves after receiving cancellation.
      listSignals.push(init!.signal!);
      if (listSignals.length === 2) started.open();
      await release.ready;
    }
    if (path === "/api/api-keys") return Response.json([{ id: "key-" + id }]);
    if (path === "/api/machines") return Response.json([{ id: "machine-" + id, state: "ready" }]);
    if (path === "/api/billing/account") return Response.json({ workspaceId: id, planId: "free" });
    if (path === "/api/auth/whoami") return Response.json({ workspaceId: id, role: role(id) });
    throw new Error("Unexpected request " + path);
  }) as typeof fetch;

  let switchTo!: ReturnType<typeof useSwitchWorkspace>["mutateAsync"];
  let changePlan!: ReturnType<typeof useChangePlan>["mutateAsync"];
  let submit!: () => Promise<PromiseSettledResult<unknown>[]>;
  function Pane() {
    useApiKeys();
    useMachines();
    useBillingAccount();
    useWhoAmI();
    const createKey = useCreateApiKey();
    const createMachine = useCreateMachine();
    const wake = useWakeMachine();
    const preferences = useUpdatePreferences();
    submit = () => Promise.allSettled([
      createKey.mutateAsync({ name: "Test key" }),
      createMachine.mutateAsync({ name: "Test machine" }),
      wake.mutateAsync("wake-me"),
      changePlan({ planId: "pro" }),
      preferences.mutateAsync({ defaultRouteId: "alex-private", defaultModelKey: "alex-model" }),
    ]);
    return null;
  }
  function Shell() {
    switchTo = useSwitchWorkspace().mutateAsync;
    // Exercise both a persistent observer and the keyed form remount in Settings.
    changePlan = useChangePlan().mutateAsync;
    const id = useWorkspaceStore((s) => s.activeWorkspaceId);
    return <Pane key={id} />;
  }

  const root = mountHeadless(
    <CoreProvider
      platform={{
        isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1",
        wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
      }}
      storage={storage} queryClient={client} autoConnectWorkspaceEvents={false}
    >
      <Shell />
    </CoreProvider>,
  );
  return {
    client, started, release, listSignals,
    // Wait for the switch to reload active queries without forcing a refetch.
    async waitForLists() {
      if (!client.isFetching()) return;
      await new Promise<void>((resolve) => {
        const stop = client.getQueryCache().subscribe(() => {
          if (client.isFetching()) return;
          stop();
          resolve();
        });
      });
    },
    submit: () => submit(),
    switchTo: (id: string) => switchTo(id),
    close() {
      release.open();
      root.unmount();
      client.clear();
    },
  };
}

describe("Settings responses after a workspace change", () => {
  for (const [start, ...destinations] of [["a", "b"], ["b", "a"], ["a", "b", "a"]] as const) {
    test(`late creation, wake and billing results stay out of ${[start, ...destinations].join(" → ")}`, async () => {
      const app = mountSettings(start);
      try {
        await app.client.refetchQueries();
        const pending = app.submit();
        await app.started.ready;
        for (const id of destinations) await app.switchTo(id);
        await app.waitForLists();
        const id = destinations.at(-1)!;
        const keys = () => app.client.getQueryData(queryKeys.apiKeys.all);
        expect(keys()).toEqual([{ id: "key-" + id }]);
        app.release.open();
        const results = await pending;
        expect(keys()).toEqual([{ id: "key-" + id }]);
        expect(app.client.getQueryData(queryKeys.machines.list())).toMatchObject([{ id: "machine-" + id }]);
        expect(app.client.getQueryData(queryKeys.machines.detail("wake-me"))).toBeUndefined();
        expect(app.client.getQueryData(queryKeys.machines.detail("late-machine"))).toBeUndefined();
        expect(app.client.getQueryData(queryKeys.billing.account())).toEqual({ workspaceId: id, planId: "free" });
        expect(app.client.getQueryData(queryKeys.auth.whoami())).toMatchObject({ role: id === "a" ? "owner" : "member" });
        expect(results.every((result) => result.status === "rejected")).toBe(true);
      } finally {
        app.close();
      }
    });
  }

  test("a cancelled API-key or machine list cannot replace the new member's lists", async () => {
    const app = mountSettings("a", true);
    try {
      await app.started.ready;
      await app.switchTo("b");
      await app.waitForLists();
      expect(app.listSignals.every((signal) => signal.aborted)).toBe(true);
      app.release.open();
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(app.client.getQueryData(queryKeys.apiKeys.all)).toEqual([{ id: "key-b" }]);
      expect(app.client.getQueryData(queryKeys.machines.list())).toMatchObject([{ id: "machine-b" }]);
      expect(app.client.getQueryData(queryKeys.auth.whoami())).toMatchObject({ role: "member" });
    } finally {
      app.close();
    }
  });

  test("switching users in the same workspace discards pending writes", async () => {
    const app = mountSettings("a");
    try {
      const pending = app.submit();
      await app.started.ready;
      resetClientStateForAuthChange({ queryClient: app.client, nextSession: { userId: "sam", workspaceId: "a" } });
      app.client.setQueryData(queryKeys.apiKeys.all, [{ id: "sam-key" }]);
      app.client.setQueryData(queryKeys.preferences.all, { defaultRouteId: "sam-private" });
      app.release.open();
      await pending;
      expect(app.client.getQueryData(queryKeys.apiKeys.all)).toEqual([{ id: "sam-key" }]);
      expect(app.client.getQueryData(queryKeys.preferences.all)).toEqual({ defaultRouteId: "sam-private" });
    } finally {
      app.close();
    }
  });

  test("a current response still updates the active cache without storing the one-time secret in the list", async () => {
    const app = mountSettings("a");
    try {
      await app.client.refetchQueries();
      const pending = app.submit();
      await app.started.ready;
      app.release.open();
      expect((await pending).every((result) => result.status === "fulfilled")).toBe(true);
      expect(app.client.getQueryData(queryKeys.apiKeys.all)).toEqual([{ id: "key-a" }, { id: "late-key", workspaceId: "a" }]);
      expect(app.client.getQueryData(queryKeys.machines.detail("wake-me"))).toMatchObject({ workspaceId: "a" });
      expect(app.client.getQueryData(queryKeys.machines.detail("late-machine"))).toMatchObject({ workspaceId: "a" });
    } finally {
      app.close();
    }
  });
});
