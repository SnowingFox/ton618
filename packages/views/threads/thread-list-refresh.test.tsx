import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mock } from "node:test";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  resetClientStateForAuthChange,
  resetClientStateForWorkspaceSwitch,
  syncAuthIdentityToClientState,
  useCreateThread,
  useSetThreadUnread,
  useThread,
  useThreadStreamStore,
  useThreads,
  useUpdateThread,
  useWorkspaceStore,
  type ListThreadsParams,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

// TON-360: after a change, each thread list is read once per burst, on its own, and the open thread
// only for its own changes. Rows are never written by hand, so they are always the server's.

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://fixture.invalid", wsBaseUrl: "ws://fixture.invalid", openExternal: () => undefined } as unknown as PlatformAdapter;
const LISTS = {
  all: { archived: false, limit: 60 },
  mine: { archived: false, participant: "me", participantRole: "creator", limit: 60 },
  mentions: { archived: false, limit: 200 },
} satisfies Record<string, ListThreadsParams>;
/** Lets React, the query library and the fake server finish what is due now. */
const settle = async () => {
  for (let i = 0; i < 4; i++) await new Promise<void>((resolve) => setImmediate(resolve));
};
/** Moves the page's clock: timers and `Date` are mocked, so no test really waits. */
const wait = async (ms: number) => {
  await settle();
  for (let left = ms; left > 0; left -= 10) {
    mock.timers.tick(Math.min(10, left));
    await settle();
  }
};
type Row = Partial<Thread> & { id: string };
const row = (id: string, patch: Partial<Thread> = {}): Row => ({ id, title: id, status: "idle", targetId: "mac", cwd: "/r", createdByUserId: "u-me", updatedAt: "2026-12-21T00:00:00Z", ...patch });

/** Like the Go server: false flags and empty values are left out of every answer. */
const wire = (t: Row): Row => Object.fromEntries(Object.entries(t).filter(([, v]) => v !== false && v !== undefined)) as Row;

/** A thread API whose answers are fixed when the request arrives; `hold` keeps matching ones back. */
class Server {
  rows: Row[] = [row("a"), row("b")];
  asked: string[] = [];
  hold: (request: string) => boolean = () => false;
  refuse = false;
  private held: { request: string; answer: () => void }[] = [];

  release(match: (request: string) => boolean = () => true): void {
    const out = this.held.filter((h) => match(h.request));
    this.held = this.held.filter((h) => !match(h.request));
    out.forEach((h) => h.answer());
  }

  /** GET /api/threads with exactly these parameters, or every list without them. */
  lists(params?: ListThreadsParams): number {
    const wanted = params && listQuery(params);
    return this.asked.filter((r) => r.startsWith("GET /api/threads?") && (!wanted || r === `GET /api/threads?${wanted}`)).length;
  }

  private answer(method: string, url: URL, body: Partial<Thread>): { status: number; body: unknown } {
    const id = url.pathname.split("/")[3];
    if (method === "GET" && !id && url.pathname === "/api/threads") {
      const q = url.searchParams;
      const limit = Number(q.get("limit") ?? 100);
      return { status: 200, body: this.rows.filter((t) =>
        (q.get("archived") === "true" || Boolean(t.archived) === (q.get("archived") === "only")) &&
        (!q.get("targetId") || t.targetId === q.get("targetId")) &&
        (!q.get("participant") || t.createdByUserId === "u-me"),
      ).slice(0, limit).map(wire) };
    }
    if (method === "POST" && url.pathname === "/api/threads") {
      const made = row(`new-${this.rows.length}`);
      this.rows = [made, ...this.rows];
      return { status: 200, body: wire(made) };
    }
    const found = this.rows.find((t) => t.id === id);
    if (!found) return { status: 200, body: [] };
    if (method === "GET") {
      return { status: 200, body: url.pathname.split("/").length === 4 ? { thread: wire(found), turns: [], blocks: [], liveActive: false, latestSeq: 1, totalTurns: 0 } : {} };
    }
    if (this.refuse) return { status: 409, body: { error: { code: "refused", message: "no" } } };
    if (/\/(un)?read$/.test(url.pathname)) {
      const unread = url.pathname.endsWith("/unread");
      this.set(found.id, { unread });
      return { status: 200, body: { id, unread } };
    }
    // A PATCH answer never carries the person's own unread mark.
    return { status: 200, body: wire({ ...this.set(found.id, body), unread: undefined }) };
  }

  private now = Date.parse("2026-12-22T00:00:00Z");
  set(id: string, patch: Partial<Thread>): Row {
    const updatedAt = new Date((this.now += 1000)).toISOString();
    this.rows = this.rows.map((t) => (t.id === id ? { ...t, ...patch, updatedAt } : t));
    return this.rows.find((t) => t.id === id)!;
  }

  fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const request = `${method} ${url.pathname}${url.search}`;
    this.asked.push(request);
    const { status, body } = this.answer(method, url, init?.body ? JSON.parse(String(init.body)) : {});
    if (this.hold(request)) {
      await new Promise<void>((resolve, reject) => {
        this.held.push({ request, answer: resolve });
        init?.signal?.addEventListener("abort", () => reject(init.signal!.reason));
      });
    } else {
      await new Promise<void>((resolve) => setImmediate(resolve));
    }
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
}

function listQuery(p: ListThreadsParams): string {
  const q = new URLSearchParams();
  const role = { participantRole: "role" } as Record<string, string>;
  for (const k of ["projectId", "targetId", "status", "archived", "participant", "participantRole", "captainId", "isCaptain", "automations", "automationId", "q", "limit", "offset"] as const) {
    if (p[k] !== undefined) q.set(role[k] ?? k, String(p[k]));
  }
  return q.toString();
}

const real = globalThis.fetch;
let server = new Server();
let pages: (() => void)[] = [];
beforeEach(() => {
  mock.timers.enable({ apis: ["setTimeout", "Date"], now: Date.parse("2026-12-22T00:00:00Z") });
  server = new Server();
  globalThis.fetch = server.fetch as typeof fetch;
});
afterEach(async () => {
  pages.splice(0).forEach((stop) => stop());
  globalThis.fetch = real;
  useThreadStreamStore.getState().reset();
  useWorkspaceStore.getState().clear();
  await wait(10);
  mock.timers.reset();
});

/** A page with these lists and, optionally, one open thread; every control is the app's own hook. */
function mountPage(lists: Record<string, ListThreadsParams> = LISTS, open?: string) {
  const client = createDefaultQueryClient();
  const shown: Record<string, Thread[] | undefined> = {};
  // A redraw that causes the next one would hang the run, timeouts included: stop it instead.
  let renders = 0;
  const fuse = () => {
    if (++renders > 1_000) throw new Error("the page redraws without end");
  };
  const app = {} as {
    detail?: Thread;
    update: ReturnType<typeof useUpdateThread>;
    unread: ReturnType<typeof useSetThreadUnread>;
    create: ReturnType<typeof useCreateThread>;
  };
  function List({ name }: { name: string }): null {
    fuse();
    shown[name] = useThreads(lists[name]).data;
    return null;
  }
  function Page(): null {
    fuse();
    app.detail = useThread(open).data?.thread;
    app.update = useUpdateThread();
    app.unread = useSetThreadUnread();
    app.create = useCreateThread();
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
      {Object.keys(lists).map((name) => <List key={name} name={name} />)}
      <Page />
    </CoreProvider>,
  );
  pages.push(() => {
    root.unmount();
    client.clear();
  });
  const event = (e: object) => applyWorkspaceEventToQueryClient(client, e as never);
  return {
    client,
    app,
    ids: (name: string) => shown[name]?.map((t) => t.id),
    row: (name: string, id = "a") => shown[name]?.find((t) => t.id === id),
    /** The server changes a thread and says so. */
    changed: (id: string, patch: Partial<Thread>) => event({ type: "thread.updated", threadId: id, thread: wire({ ...server.set(id, patch), unread: undefined }) }),
    event,
    save: (id: string, patch: Partial<Thread>) => app.update.mutateAsync({ id, patch: patch as never }).then(() => undefined, () => undefined),
  };
}

describe("requests per change", () => {
  test("one turn reads each list at most twice, seven quick edits at most four times", async () => {
    const page = mountPage(LISTS, "a");
    await wait(30);
    server.asked = [];
    page.changed("a", { status: "running" });
    await wait(50);
    page.changed("a", { status: "running", title: "named" });
    await wait(1700);
    page.changed("a", { status: "idle" });
    await wait(300);
    for (const p of Object.values(LISTS)) expect(server.lists(p)).toBeLessThanOrEqual(2);
    expect(page.row("all")?.status).toBe("idle");

    await wait(1600);
    server.asked = [];
    for (let i = 0; i < 7; i++) {
      await page.save("a", { effort: i % 2 ? "high" : "low" });
      page.changed("a", {});
      await wait(200);
    }
    await wait(1700);
    for (const p of Object.values(LISTS)) expect(server.lists(p)).toBeLessThanOrEqual(4);
    expect(page.row("all")?.effort).toBe("low");
  });

  test("a status change is on screen within a few hundred ms", async () => {
    const page = mountPage();
    await wait(30);
    page.changed("a", { status: "running" });
    await wait(300);
    expect(page.row("all")?.status).toBe("running");
  });
});

describe("the open thread", () => {
  const detailReads = () => server.asked.filter((r) => /^GET \/api\/threads\/a\?/.test(r)).length;

  test("is not read again for other threads, however many change", async () => {
    server.rows = [row("a"), row("b"), row("crew", { captainId: "a" })];
    const page = mountPage(LISTS, "a");
    await wait(30);
    server.asked = [];
    for (let i = 0; i < 5; i++) {
      page.changed("b", { title: `b${i}` });
      page.changed("crew", { status: i % 2 ? "idle" : "running" });
      await wait(1_100);
    }
    expect(detailReads()).toBe(0);
    expect(page.row("all", "b")?.title).toBe("b4");
    page.changed("a", { title: "mine" });
    await wait(300);
    expect(detailReads()).toBe(1);
    expect(page.app.detail?.title).toBe("mine");
  });

  test("an answer asked for before the thread's own change never undoes it", async () => {
    const page = mountPage(LISTS, "a");
    await wait(30);
    server.hold = (r) => /^GET \/api\/threads\/a\?/.test(r);
    page.changed("a", { title: "one" });
    await wait(300); // this read is on its way, and holds "one"
    page.changed("a", { title: "two", visibility: "private" });
    server.hold = () => false;
    server.release();
    const seen: unknown[] = [];
    for (let i = 0; i < 150; i++) {
      await wait(10);
      seen.push(`${page.app.detail?.title} ${page.app.detail?.visibility}`);
    }
    expect([...new Set(seen)]).toEqual(["two private"]);
  });

  for (const link of ["parentThreadId", "captainId"] as const) {
    test(`is read again when the thread in its ${link} changes`, async () => {
      server.rows = [row("a", { [link]: "b" }), row("b")];
      const page = mountPage(LISTS, "a");
      await wait(30);
      server.asked = [];
      page.changed("b", { visibility: "private" });
      await wait(300);
      expect(detailReads()).toBe(1);
    });
  }
});

describe("each query reads on its own", () => {
  test("a hanging read of the open thread holds up no list, and the next change replaces it", async () => {
    const page = mountPage(LISTS, "a");
    await wait(30);
    server.hold = (r) => r.startsWith("GET /api/threads/a?");
    page.changed("a", { title: "one" });
    await wait(300);
    server.hold = () => false;
    page.changed("a", { title: "two" });
    await wait(1_300);
    for (const name of Object.keys(LISTS)) expect(page.row(name)?.title).toBe("two");
    expect(page.app.detail?.title).toBe("two");
  });

  for (const [what, match] of [
    ["one list", (r: string) => r === `GET /api/threads?${listQuery(LISTS.mentions)}`],
  ] as const) {
    test(`a hanging read of ${what} holds up no other list, and is read again once it settles`, async () => {
      const page = mountPage(LISTS, "a");
      await wait(30);
      server.hold = match;
      page.changed("a", { title: "one" });
      await wait(300);
      server.asked = [];
      page.changed("a", { title: "two" });
      await wait(1700);
      expect(page.row("all")?.title).toBe("two");
      expect(page.row("mine")?.title).toBe("two");
      expect(server.asked.filter(match)).toEqual([]);
      server.hold = () => false;
      server.release();
      await wait(300);
      expect(server.asked.filter(match)).toHaveLength(1);
      expect(page.row("mentions")?.title).toBe("two");
      expect(page.app.detail?.title).toBe("two");
    });
  }

  test("a change during the very first read is read again", async () => {
    server.hold = () => true;
    const page = mountPage();
    await wait(20);
    page.changed("a", { title: "newer" });
    await wait(200);
    server.hold = () => false;
    server.release();
    await wait(300);
    for (const name of Object.keys(LISTS)) expect(page.row(name)?.title).toBe("newer");
  });
});

describe("the lists show the server's answer", () => {
  test("a late reply to an earlier save cannot undo a later change", async () => {
    const page = mountPage();
    await wait(30);
    server.hold = (r) => r.startsWith("PATCH");
    const first = page.save("a", { title: "First" });
    await wait(20);
    page.changed("a", { title: "Second", status: "awaiting_approval" });
    await wait(1_700);
    server.hold = (r) => r.startsWith("GET");
    server.release((r) => r.startsWith("PATCH"));
    await first;
    await wait(300);
    expect(page.row("all")).toMatchObject({ title: "Second", status: "awaiting_approval" });
  });

  test("a mark as unread shows at once and outlives a read that began before it", async () => {
    const page = mountPage();
    await wait(30);
    server.hold = (r) => r.startsWith("GET");
    page.changed("b", {});
    await wait(500); // the held reads have started
    await page.app.unread.mutateAsync({ id: "a", unread: true });
    await wait(10);
    expect(page.row("all")?.unread).toBe(true);
    server.hold = () => false;
    server.release();
    await wait(1_700);
    for (const name of Object.keys(LISTS)) expect(page.row(name)?.unread).toBe(true);
  });

  test("Unpin and Restore clear the row's flags, which the server leaves out, and keep the unread mark", async () => {
    server.rows = [row("a", { pinned: true, unread: true, waiting: { kind: "timer" } as never }), row("z", { archived: true })];
    const page = mountPage({ ...LISTS, archived: { archived: "only", limit: 60 } });
    await wait(30);
    server.set("a", { waiting: undefined });
    await page.save("a", { pinned: false });
    await page.save("z", { archived: false });
    await wait(300);
    expect(page.row("all")?.pinned).toBeFalsy();
    expect(page.row("all")?.waiting).toBeUndefined();
    expect(page.row("all")?.unread).toBe(true);
    expect(page.ids("archived")).toEqual([]);
    expect(page.ids("all")?.sort()).toEqual(["a", "z"]);
  });
});

describe("a queued refresh belongs to its session", () => {
  const LEAVE = {
    "a workspace switch": (page: ReturnType<typeof mountPage>) => resetClientStateForWorkspaceSwitch({ queryClient: page.client, nextWorkspaceId: "ws-b" }),
    "signing out": (page: ReturnType<typeof mountPage>) => resetClientStateForAuthChange({ queryClient: page.client }),
    "signing in as someone else": (page: ReturnType<typeof mountPage>) => resetClientStateForAuthChange({ queryClient: page.client, nextSession: { userId: "u-2", workspaceId: "ws-b" } }),
    "another account appearing under the page": (page: ReturnType<typeof mountPage>) => {
      useWorkspaceStore.getState().setLastUserId("u-me");
      syncAuthIdentityToClientState({ userId: "u-2", kind: "user", role: "member", activeWorkspaceId: "ws-b" } as never, page.client);
    },
  };
  for (const [name, leave] of Object.entries(LEAVE)) {
    test(`${name} drops the queued refresh and its waiting time`, async () => {
      const page = mountPage();
      await wait(30);
      page.changed("a", { title: "read once" });
      await wait(300);
      page.changed("a", { title: "queued in the old session" });
      server.asked = [];
      leave(page);
      await wait(1700);
      for (const p of Object.values(LISTS)) expect(server.lists(p)).toBeLessThanOrEqual(1);
    });
  }

  test("the first change in the next workspace is read right away", async () => {
    const page = mountPage();
    await wait(30);
    page.changed("a", { title: "x" });
    await wait(200);
    LEAVE["a workspace switch"](page);
    await wait(30);
    page.changed("b", { title: "first change" });
    await wait(300);
    expect(page.row("all", "b")?.title).toBe("first change");
  });
});

describe("rows are in the lists they belong to", () => {
  test("a moved thread changes lists", async () => {
    const page = mountPage({ mac: { targetId: "mac" }, box: { targetId: "box" } });
    await wait(30);
    await page.save("a", { targetId: "box" });
    await wait(300);
    expect([page.ids("mac"), page.ids("box")]).toEqual([["b"], ["a"]]);
  });

  test("new threads never widen a list or land in someone else's", async () => {
    const page = mountPage({ one: { limit: 1 }, mine: LISTS.mine });
    const seen: number[] = [];
    await wait(30);
    for (const id of ["n1", "n2"]) {
      const made = row(id, { createdByUserId: "u-ana" });
      server.rows = [made, ...server.rows];
      page.event({ type: "thread.created", threadId: id, thread: made });
      seen.push(page.ids("one")!.length, page.ids("mine")!.length);
    }
    for (let i = 0; i < 20; i++) {
      await wait(20);
      seen.push(page.ids("one")!.length);
      expect(page.ids("mine")).toEqual(["a", "b"]);
    }
    expect(Math.max(...seen.filter((_, i) => i !== 1 && i !== 3))).toBe(1);
    expect(page.ids("one")).toEqual(["n2"]);
  });
});
