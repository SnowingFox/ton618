import { afterEach, beforeEach, describe, expect, spyOn, test } from "bun:test";
import * as React from "react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, createMemoryStorage, queryKeys, setCoreStorageAdapter, useCore, useCacheClearRetry, usePasswordLogin, useSessionWatch, useWorkspaceStore, type PlatformAdapter } from "@ton618/core";
import { toast } from "@ton618/ui";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useSignOut } from "./use-sign-out";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined };
// The React Query instance @ton618/core runs on (this package does not depend on it itself).
const { onlineManager } = (await import(Bun.resolveSync("@tanstack/react-query", `${import.meta.dir}/../../core`))) as {
  onlineManager: { setOnline: (online: boolean) => void; isOnline: () => boolean };
};
const origFetch = globalThis.fetch;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const tick = (ms = 20) => new Promise((r) => setTimeout(r, ms));

/** A signed-in page at `at`; `answer` is the server. */
function open(at: string, answer: (path: string) => Response | Promise<Response>, Page: () => null) {
  const calls: string[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname;
    calls.push(path);
    return answer(path);
  }) as typeof fetch;
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { userId: "u-alice", signedIn: true });
  useWorkspaceStore.getState().setLastUserId("u-alice");
  const where = { current: at };
  function Where(): null {
    const l = useLocation();
    where.current = `${l.pathname}${l.search}`;
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={PLATFORM} storage={createMemoryStorage()} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <MemoryRouter initialEntries={[at]}><Where /><Page /></MemoryRouter>
    </CoreProvider>,
  );
  return { calls, queryClient, where, root };
}

describe("signing out (TON-383)", () => {
  beforeEach(() => setCoreStorageAdapter(createMemoryStorage()));
  afterEach(() => {
    globalThis.fetch = origFetch;
    useWorkspaceStore.getState().clear();
  });

  test("goes to the sign-in page, back to this page after, without waiting for the cache to empty", async () => {
    let act = () => {};
    const never = new Promise<Response>(() => undefined);
    const page = open("/captains/c1?tab=x", (path) => (path === "/api/auth/clear-cache" ? never : json({ ok: true, revoked: true })), () => ((act = useSignOut().signOut), null));
    try {
      act();
      act();
      await tick();
      expect(page.where.current).toBe("/signin?return=%2Fcaptains%2Fc1%3Ftab%3Dx");
      expect(page.calls).toEqual(["/api/auth/logout", "/api/auth/clear-cache"]);
      expect(page.queryClient.getQueryCache().getAll()).toEqual([]);
      expect(useWorkspaceStore.getState().lastUserId).toBeNull();
    } finally {
      page.root.unmount();
    }
  });

  test("a late answer leaves the page of somebody who signed in meanwhile as it is (TON-394)", async () => {
    const answer = Promise.withResolvers<Response>();
    let act = () => {};
    const page = open("/captains/c1", (path) => (path === "/api/auth/logout" ? answer.promise : json({ ok: true })), () => ((act = useSignOut().signOut), null));
    try {
      act();
      await tick();
      useWorkspaceStore.getState().setLastUserId("u-ben");
      page.queryClient.setQueryData(queryKeys.auth.me(), { userId: "u-ben", signedIn: true });
      answer.resolve(json({ ok: true, revoked: true }));
      await tick();
      expect(page.where.current).toBe("/captains/c1");
      expect(page.queryClient.getQueryData<{ userId: string }>(queryKeys.auth.me())?.userId).toBe("u-ben");
      expect(useWorkspaceStore.getState().lastUserId).toBe("u-ben");
    } finally {
      page.root.unmount();
    }
  });

  test("a server that could not end the session keeps the person where they are and says so", async () => {
    const error = spyOn(toast, "error").mockImplementation(() => 1);
    try {
      for (const answer of [() => json({ code: "logout_failed", message: "x" }, 503), () => Promise.reject(new TypeError("offline"))]) {
        error.mockClear();
        let act = () => {};
        const page = open("/threads", answer, () => ((act = useSignOut().signOut), null));
        act();
        await tick();
        expect(page.where.current).toBe("/threads");
        expect(page.queryClient.getQueryData(queryKeys.auth.me())).toBeDefined();
        expect(page.calls).toEqual(["/api/auth/logout"]);
        expect(error).toHaveBeenCalledTimes(1);
        page.root.unmount();
      }
    } finally {
      error.mockRestore();
    }
  });

  // Review of #335 (TH-2783, M1): the default mutation waits for the network, then logs out by itself.
  // Review of #335 (TH-2783, M2): a clear that failed was forgotten, and private files stayed cached.
  test("a cache clear that fails is remembered and tried again, on reconnect and at the next sign-in", async () => {
    let status = 503;
    let act = () => {};
    let login: () => Promise<unknown> = async () => undefined;
    const page = open(
      "/threads",
      (path) => (path === "/api/auth/clear-cache" ? new Response(null, { status }) : path === "/api/auth/password/login" ? json({ ok: true }) : json({ ok: true, revoked: true })),
      () => {
        useCacheClearRetry();
        act = useSignOut().signOut;
        const password = usePasswordLogin();
        login = () => password.mutateAsync({ username: "bob", password: "x" });
        return null;
      },
    );
    const clears = () => page.calls.filter((c) => c === "/api/auth/clear-cache").length;
    try {
      act();
      await tick();
      expect(page.where.current).toStartWith("/signin");
      expect(clears()).toBe(1);
      globalThis.dispatchEvent(new Event("online"));
      await tick();
      expect(clears()).toBe(2);
      status = 204;
      await login();
      await tick();
      expect(clears()).toBe(3);
      // Done: nothing asks again.
      globalThis.dispatchEvent(new Event("online"));
      await tick();
      expect(clears()).toBe(3);
    } finally {
      page.root.unmount();
    }
  });

  test("offline, it says at once that it failed, and does not log out later on its own", async () => {
    const error = spyOn(toast, "error").mockImplementation(() => 1);
    onlineManager.setOnline(false);
    let act = () => {};
    const page = open("/threads", () => (onlineManager.isOnline() ? json({ ok: true, revoked: true }) : Promise.reject(new TypeError("offline"))), () => ((act = useSignOut().signOut), null));
    try {
      act();
      await tick();
      expect(error).toHaveBeenCalledTimes(1);
      expect(error.mock.calls[0]![0]).toBe("You're offline");
      expect(page.calls).toEqual(["/api/auth/logout"]);
      onlineManager.setOnline(true);
      await tick();
      expect(page.calls).toEqual(["/api/auth/logout"]);
      expect(page.where.current).toBe("/threads");
      // Pressing it again works.
      act();
      await tick();
      expect(page.where.current).toBe("/signin?return=%2Fthreads");
    } finally {
      onlineManager.setOnline(true);
      error.mockRestore();
      page.root.unmount();
    }
  });

  test.each([
    { label: "401", answer: () => json({ code: "unauthorized", message: "x" }, 401), ended: 1 },
    { label: "503 while the server restarts", answer: () => json({ code: "auth_unavailable", message: "x" }, 503), ended: 0 },
    { label: "no answer", answer: () => Promise.reject(new TypeError("offline")), ended: 0 },
    { label: "a valid session", answer: () => json({ userId: "u-alice", signedIn: true }), ended: 0 },
  ])("a 401 on some request ends the visit only when /api/auth/me agrees: $label", async ({ answer, ended }) => {
    let count = 0;
    let ask: () => Promise<unknown> = async () => undefined;
    const page = open("/threads", (path) => (path === "/api/auth/me" ? answer() : json({ code: "unauthorized", message: "x" }, 401)), () => {
      useSessionWatch(true, () => void (count += 1));
      const { api } = useCore();
      ask = () => api.getAuthProviders().catch(() => undefined);
      return null;
    });
    try {
      await tick();
      await ask();
      await tick();
      expect(page.calls).toContain("/api/auth/me");
      expect(count).toBe(ended);
    } finally {
      page.root.unmount();
    }
  });
});

test("every Log out goes through the one path", async () => {
  const root = `${import.meta.dir}/..`;
  const files = [...new Bun.Glob("**/*.{ts,tsx}").scanSync(root)].filter((f) => !/\.test\.|devtool\/|__tests__\/|settings\/use-sign-out\.ts$/.test(f));
  const texts = await Promise.all(files.map((f) => Bun.file(`${root}/${f}`).text()));
  const used = files.filter((_, i) => /\buseLogout\b|["'`]\/signin["'`]\)/.test(texts[i]!));
  expect(files.length).toBeGreaterThan(300);
  expect(used).toEqual([]);
}, 30_000);
