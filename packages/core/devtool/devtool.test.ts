import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { GalaxiaApiClient } from "../api/client";
import { addApiRequestListener, type ApiRequestEvent } from "../api/request-listeners";
import { createMemoryStorage, getCoreStorageAdapter, setCoreStorageAdapter } from "../platform/storage";
import type { StorageAdapter } from "../platform/types";
import { forceMockEmail, shouldShowDevTool } from "./mock";
import {
  clearDevToolRequests,
  DEVTOOL_REQUEST_LIMIT,
  devToolRequestStore,
  recordDevToolRequest,
  sanitizeRequestPath,
  startDevToolRequestLog,
  stopDevToolRequestLog,
} from "./requests";
import {
  clampDevToolTop,
  DEVTOOL_DEFAULT_TOP,
  DEVTOOL_STORAGE_KEY,
  sanitizeDevToolPrefs,
  useDevToolStore,
} from "./store";

const event = (over: Partial<ApiRequestEvent> = {}): ApiRequestEvent => ({
  method: "get",
  path: "/api/health",
  status: 200,
  startedAt: 1_700_000_000_000,
  durationMs: 12.4,
  ...over,
});

describe("devtool store", () => {
  let previous: StorageAdapter;
  let storage: StorageAdapter;

  beforeEach(() => {
    previous = getCoreStorageAdapter();
    storage = createMemoryStorage();
    setCoreStorageAdapter(storage);
    useDevToolStore.getState().reset();
  });

  afterEach(() => {
    setCoreStorageAdapter(previous);
  });

  it("clamps the pill position", () => {
    assert.equal(clampDevToolTop(0), 0.08);
    assert.equal(clampDevToolTop(2), 0.92);
    assert.equal(clampDevToolTop(0.5), 0.5);
    assert.equal(clampDevToolTop(Number.NaN), DEVTOOL_DEFAULT_TOP);
  });

  it("persists open, top and closed folders under galaxia.devtool", () => {
    const s = useDevToolStore.getState();
    s.setOpen(true);
    s.setTop(5);
    s.toggleFolder("Requests");
    s.toggleFolder("Tools");
    s.toggleFolder("Tools");
    const raw = storage.getItem(DEVTOOL_STORAGE_KEY);
    assert.ok(raw, "prefs are written to storage");
    const saved = JSON.parse(raw!).state;
    assert.deepEqual(saved, { open: true, top: 0.92, closedFolders: ["Requests"] });
    useDevToolStore.getState().toggleOpen();
    assert.equal(useDevToolStore.getState().open, false);
  });

  it("rehydrates and sanitizes stored prefs", async () => {
    storage.setItem(
      DEVTOOL_STORAGE_KEY,
      JSON.stringify({ state: { open: true, top: -3, closedFolders: ["App", 7, "App"] }, version: 1 }),
    );
    await useDevToolStore.persist.rehydrate();
    const s = useDevToolStore.getState();
    assert.equal(s.open, true);
    assert.equal(s.top, 0.08);
    assert.deepEqual(s.closedFolders, ["App"]);
    assert.deepEqual(sanitizeDevToolPrefs("garbage"), { open: false, top: DEVTOOL_DEFAULT_TOP, closedFolders: [] });
  });
});

describe("devtool request log", () => {
  beforeEach(() => {
    stopDevToolRequestLog();
    clearDevToolRequests();
  });

  it("drops queries and redacts capability segments", () => {
    assert.equal(sanitizeRequestPath("/api/threads?limit=5#x"), "/api/threads");
    assert.equal(sanitizeRequestPath("/api/invitations/abc123/accept"), "/api/invitations/{id}/accept");
    assert.equal(sanitizeRequestPath("/api/invitations/pending"), "/api/invitations/pending");
  });

  it("keeps the last 50 requests as a ring buffer", () => {
    for (let i = 0; i < DEVTOOL_REQUEST_LIMIT + 7; i++) {
      recordDevToolRequest(event({ path: `/api/r/${i}?token=secret` }));
    }
    const { records, total } = devToolRequestStore.getState();
    assert.equal(DEVTOOL_REQUEST_LIMIT, 50);
    assert.equal(records.length, 50);
    assert.equal(total, 57);
    assert.equal(records[0]!.path, "/api/r/7");
    assert.equal(records.at(-1)!.path, "/api/r/56");
    assert.equal(records.at(-1)!.method, "GET");
    assert.equal(records.at(-1)!.durationMs, 12);
    assert.ok(records.every((r) => !r.path.includes("secret")));
    assert.ok(records[1]!.seq > records[0]!.seq);
    clearDevToolRequests();
    assert.deepEqual(devToolRequestStore.getState(), { records: [], total: 0 });
  });

  it("records real client requests only while started, without changing them", async () => {
    const client = new GalaxiaApiClient({
      baseUrl: "http://ton.test",
      fetch: (async (input: string | URL | Request) => {
        const url = String(input);
        if (url.includes("/api/updates")) throw new TypeError("network down");
        if (url.includes("/api/auth/me")) {
          return new Response(JSON.stringify({ ok: true }), {
            status: 200,
            headers: { "X-Galaxia-Mock-Session": "1" },
          });
        }
        return new Response(JSON.stringify({ code: "nope" }), { status: 404 });
      }) as typeof fetch,
    });

    // Not started: nothing is recorded.
    await assert.rejects(client.health());
    assert.equal(devToolRequestStore.getState().total, 0);

    const stop = startDevToolRequestLog();
    startDevToolRequestLog(); // idempotent: one listener
    const me = await client.authMe();
    assert.deepEqual(me, { ok: true }, "the response is unchanged");
    await assert.rejects(client.health(), (err: Error & { status?: number }) => err.status === 404);
    await assert.rejects(client.getUpdates(), TypeError);
    stop();
    await client.authMe();

    const { records, total } = devToolRequestStore.getState();
    assert.equal(total, 3);
    assert.deepEqual(
      records.map((r) => [r.method, r.path, r.status, r.failure ?? null, r.mockSession ?? false]),
      [
        ["GET", "/api/auth/me", 200, null, true],
        ["GET", "/api/health", 404, null, false],
        ["GET", "/api/updates", null, "network", false],
      ],
    );
  });

  it("isolates listener errors from requests", async () => {
    const off = addApiRequestListener(() => {
      throw new Error("observer bug");
    });
    const client = new GalaxiaApiClient({
      baseUrl: "http://ton.test",
      fetch: (async () => new Response(JSON.stringify({ ok: true, status: "ok" }))) as unknown as typeof fetch,
    });
    try {
      assert.deepEqual(await client.health(), { ok: true, status: "ok" });
    } finally {
      off();
    }
  });
});

describe("mock helpers", () => {
  it("forces the reserved mock domain like the server", () => {
    assert.equal(forceMockEmail("alice@example.com"), "alice@mock.galaxia.test");
    assert.equal(forceMockEmail("Bob"), "bob@mock.galaxia.test");
    assert.equal(forceMockEmail("", "Carol Danvers"), "carol-danvers@mock.galaxia.test");
    assert.equal(forceMockEmail(""), "mock-user@mock.galaxia.test");
    assert.equal(forceMockEmail("../../etc@evil.com"), "etc@mock.galaxia.test");
    assert.equal(forceMockEmail("a+b@c.d"), "a+b@mock.galaxia.test");
  });

  it("shows the devtool only in Vite dev or on dev-auth servers", () => {
    assert.equal(shouldShowDevTool({ viteDev: true, serverDevAuth: undefined }), true);
    assert.equal(shouldShowDevTool({ viteDev: false, serverDevAuth: true }), true);
    assert.equal(shouldShowDevTool({ viteDev: false, serverDevAuth: false }), false);
    assert.equal(shouldShowDevTool({ viteDev: false, serverDevAuth: undefined }), false);
  });
});
