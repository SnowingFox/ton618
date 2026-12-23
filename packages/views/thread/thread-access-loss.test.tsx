import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  queryKeys,
  useThreadStream,
  useThreadStreamStore,
  useThreads,
  type PlatformAdapter,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

// TON-360 review H1: an id-only `thread.updated` tells the viewer that a thread may no longer be
// theirs to see. Whatever was read or asked for before the notice must not stay on screen, linked
// issue or not, and the notice always ends in a read that started after it.

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://fixture.invalid", wsBaseUrl: "ws://fixture.invalid", openExternal: () => undefined } as unknown as PlatformAdapter;
const LIST = { archived: false, limit: 60 } as const;
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const row = (id: string) => ({ id, title: `SECRET ${id}`, status: "idle", archived: false, targetId: "t", cwd: "/r" });
const turn = { id: "turn-1", threadId: "shared", turnIndex: 0, userMessage: "SECRET prompt", status: "completed", startedAt: "2026-12-22T00:00:00Z", completedAt: "2026-12-22T00:01:00Z", harness: "claude-code", modelKey: "m", routeId: "r" };

class QuietSocket {
  readyState = 0;
  send(): void {}
  close(): void {}
}

/** Answers from what the viewer may see when the request arrives; `hold` keeps answers back. */
function fakeServer() {
  const state = { allowed: true, hold: false, held: [] as (() => void)[], asked: [] as string[] };
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  const fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const path = new URL(String(input)).pathname;
    state.asked.push(path);
    const answer = path === "/api/threads"
      ? json([...(state.allowed ? [row("shared")] : []), row("mine")])
      : path === "/api/threads/shared"
        ? state.allowed
          ? json({ thread: row("shared"), turns: [turn], blocks: [], liveActive: false, latestSeq: 3, totalTurns: 1 })
          : json({ error: { code: "not_found", message: "thread not found" } }, 404)
        : json([]);
    if (state.hold) {
      await new Promise<void>((resolve, reject) => {
        state.held.push(resolve);
        init?.signal?.addEventListener("abort", () => reject(init.signal!.reason));
      });
    }
    return answer;
  };
  return { state, fetch, asks: (path: string) => state.asked.filter((p) => p === path).length };
}

const real = { fetch: globalThis.fetch, socket: globalThis.WebSocket };
let server = fakeServer();
beforeEach(() => {
  server = fakeServer();
  globalThis.fetch = server.fetch as typeof fetch;
  globalThis.WebSocket = QuietSocket as unknown as typeof WebSocket;
  useThreadStreamStore.getState().reset();
});
afterEach(() => {
  globalThis.fetch = real.fetch;
  globalThis.WebSocket = real.socket;
  useThreadStreamStore.getState().reset();
});

/** The sidebar's list and the open thread, as the app reads them. */
function mountViewer() {
  const client = createDefaultQueryClient();
  const seen: { rows?: string[]; stream?: ReturnType<typeof useThreadStream> } = {};
  function Viewer(): null {
    seen.rows = useThreads(LIST).data?.map((t) => t.id);
    seen.stream = useThreadStream("shared");
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
      <Viewer />
    </CoreProvider>,
  );
  return {
    client,
    seen,
    notice: () => applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "shared" } as never),
    granted: () => applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "shared", thread: row("shared") } as never),
    /** Everything the page could draw. */
    shown: () => JSON.stringify([client.getQueryCache().getAll().map((q) => q.state.data), useThreadStreamStore.getState().threads["shared"] ?? null]),
    stop: () => {
      root.unmount();
      client.clear();
    },
  };
}

describe("an id-only thread notice (TON-360 H1)", () => {
  test("a warm page drops the row, the detail and the transcript at once, then shows the refusal", async () => {
    const page = mountViewer();
    try {
      await wait(30);
      expect(page.seen.rows).toEqual(["shared", "mine"]);
      expect(page.shown()).toContain("SECRET prompt");
      server.state.allowed = false;
      page.notice();
      expect(page.shown()).not.toContain("SECRET shared");
      expect(page.shown()).not.toContain("SECRET prompt");
      await wait(40);
      expect(page.seen.rows).toEqual(["mine"]);
      expect(page.seen.stream?.detail).toBeUndefined();
      expect((page.seen.stream?.error as { status?: number } | null)?.status).toBe(404);
      expect(page.seen.stream?.stream).toBeUndefined();
    } finally {
      page.stop();
    }
  });

  test("first reads that started before the notice never reach the screen", async () => {
    server.state.hold = true;
    const page = mountViewer();
    try {
      await wait(20);
      const before = { list: server.asks("/api/threads"), detail: server.asks("/api/threads/shared") };
      server.state.allowed = false;
      page.notice();
      server.state.hold = false;
      server.state.held.splice(0).forEach((answer) => answer());
      await wait(40);
      expect(server.asks("/api/threads")).toBeGreaterThan(before.list);
      expect(server.asks("/api/threads/shared")).toBeGreaterThan(before.detail);
      expect(page.seen.rows).toEqual(["mine"]);
      expect(page.shown()).not.toContain("SECRET shared");
      expect((page.seen.stream?.error as { status?: number } | null)?.status).toBe(404);
    } finally {
      page.stop();
    }
  });

  test("a read nobody watches any more cannot leave the thread in the cache", async () => {
    server.state.hold = true;
    const client = createDefaultQueryClient();
    const key = queryKeys.threads.list(LIST);
    client.setQueryData(key, [row("shared"), row("mine")], { updatedAt: 1 });
    void client.prefetchQuery({ queryKey: key, queryFn: () => server.fetch("http://fixture.invalid/api/threads").then((r) => r.json()) });
    await wait(5);
    server.state.allowed = false;
    applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "shared" } as never);
    server.state.held.splice(0).forEach((answer) => answer());
    await wait(10);
    expect(JSON.stringify(client.getQueryData(key))).not.toContain("SECRET shared");
    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
    client.clear();
  });

  test("a refused refetch hides the old answer even when no notice arrived, and a later grant brings it back", async () => {
    const page = mountViewer();
    try {
      await wait(30);
      server.state.allowed = false;
      await page.client.invalidateQueries({ queryKey: queryKeys.threads.detail("shared") });
      await wait(20);
      expect(page.seen.stream?.detail).toBeUndefined();
      expect(page.seen.stream?.stream).toBeUndefined();
      server.state.allowed = true;
      await page.client.invalidateQueries({ queryKey: queryKeys.threads.detail("shared") });
      await wait(20);
      expect(page.seen.stream?.detail?.thread.id).toBe("shared");
      expect(page.seen.stream?.stream?.turnOrder).toEqual(["turn-1"]);
    } finally {
      page.stop();
    }
  });

  test("access given back shows the thread again", async () => {
    const page = mountViewer();
    try {
      await wait(30);
      server.state.allowed = false;
      page.notice();
      await wait(40);
      server.state.allowed = true;
      page.granted();
      await wait(600);
      expect(page.seen.rows).toEqual(["shared", "mine"]);
      expect(page.seen.stream?.error).toBeNull();
      expect(page.seen.stream?.stream?.turnOrder).toEqual(["turn-1"]);
    } finally {
      page.stop();
    }
  });
});
