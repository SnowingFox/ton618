import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it, mock } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { Thread } from "../protocol/targets";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { REFRESH_DEBOUNCE_MS } from "./refresh-scheduler";
import { patchThreadInLists, scheduleThreadRefresh } from "./thread-refresh";

/*
 * TON-360: one thread change refetched every mounted thread list twice, so seven quick changes
 * made 91 GET /api/threads. The bound here is requests per list, whatever number of events a turn
 * or a burst of edits sends.
 */

const thread = (id: string, patch: Partial<Thread> = {}): Thread => ({ id, title: id, status: "idle", archived: false, ...patch }) as Thread;
const LISTS = [{ archived: false, limit: 60 }, { archived: false, participant: "me", limit: 60 }, { archived: false, limit: 200 }] as const;

const settle = async () => {
  for (let i = 0; i < 30; i++) await Promise.resolve();
};

/** A captain page's thread queries, mounted. Each answers after `latencyMs`; `slow` waits for `release`. */
async function mountPage(slow?: string, latencyMs = 0) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: 10_000, retry: false } } });
  const requests: Record<string, number> = {};
  const release: (() => void)[] = [];
  const unmount: (() => void)[] = [];
  const watch = (name: string, queryKey: readonly unknown[], reply: () => unknown) => {
    requests[name] = 0;
    const observer = new QueryObserver(client, {
      queryKey,
      queryFn: async () => {
        requests[name]! += 1;
        if (latencyMs > 0) await new Promise<void>((resolve) => setTimeout(resolve, latencyMs));
        if (name === slow) await new Promise<void>((resolve) => release.push(resolve));
        return reply();
      },
    });
    unmount.push(observer.subscribe(() => undefined));
  };
  LISTS.forEach((params, i) => watch(`list${i}`, queryKeys.threads.list(params), () => [thread("cap"), thread("crew")]));
  watch("detail", queryKeys.threads.detail("cap"), () => ({ thread: thread("cap"), turns: [], blocks: [] }));
  watch("prs", queryKeys.threads.prs("cap"), () => ({ pullRequests: [] }));
  await settle();
  if (latencyMs > 0) {
    mock.timers.tick(latencyMs);
    await settle();
  }
  for (const name of Object.keys(requests)) requests[name] = 0;
  const tick = async (ms: number) => {
    for (let left = ms; left > 0; left -= 50) {
      mock.timers.tick(Math.min(50, left));
      await settle();
    }
  };
  return { client, requests, release, tick, stop: () => unmount.forEach((fn) => fn()) };
}

const updated = (id: string, patch: Partial<Thread> = {}): WorkspaceEvent =>
  ({ type: "thread.updated", threadId: id, thread: thread(id, patch) }) as WorkspaceEvent;

describe("thread list requests per change (TON-360)", () => {
  beforeEach(() => mock.timers.enable({ apis: ["setTimeout"] }));
  afterEach(() => mock.timers.reset());

  it("one turn asks for each list at most twice", async () => {
    const page = await mountPage();
    // What a turn sends: the send's own refresh, running, a title, a branch, idle.
    scheduleThreadRefresh(page.client);
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "running" }));
    await page.tick(200);
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "running", title: "New title" }));
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "running", branch: "b" }));
    await page.tick(8_000);
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "idle" }));
    await page.tick(5_000);
    for (const i of LISTS.keys()) assert.ok(page.requests[`list${i}`]! <= 2, JSON.stringify(page.requests));
    page.stop();
  });

  it("seven quick edits, each with its event, ask for each list at most three times", async () => {
    const page = await mountPage();
    for (let i = 0; i < 7; i++) {
      scheduleThreadRefresh(page.client);
      applyWorkspaceEventToQueryClient(page.client, updated("cap", { effort: i % 2 ? "high" : "low" } as Partial<Thread>));
      await page.tick(400);
    }
    await page.tick(5_000);
    for (const i of LISTS.keys()) assert.ok(page.requests[`list${i}`]! <= 3, JSON.stringify(page.requests));
    page.stop();
  });

  for (const every of [400, 450, 500]) {
    it(`edits every ${every} ms that keep landing during a read stay limited too`, async () => {
      const page = await mountPage(undefined, 100);
      for (let i = 0; i < 7; i++) {
        applyWorkspaceEventToQueryClient(page.client, updated("cap", { title: `t${i}` }));
        await page.tick(every);
      }
      await page.tick(6_000);
      for (const i of LISTS.keys()) assert.ok(page.requests[`list${i}`]! <= 4, JSON.stringify(page.requests));
      page.stop();
    });
  }

  it("a steady stream of updates still refreshes, at most once every two seconds", async () => {
    const page = await mountPage();
    for (let t = 0; t < 6_000; t += 100) {
      applyWorkspaceEventToQueryClient(page.client, updated("crew"));
      await page.tick(100);
    }
    assert.ok(page.requests.list0! >= 2 && page.requests.list0! <= 4, JSON.stringify(page.requests));
    const during = page.requests.list0!;
    await page.tick(5_000);
    assert.equal(page.requests.list0, during + 1, "the last update is always read");
    page.stop();
  });

  it("the change itself is on screen at once, before any request", async () => {
    const page = await mountPage();
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { title: "Renamed", status: "running" }));
    for (const params of LISTS) {
      const row = page.client.getQueryData<Thread[]>(queryKeys.threads.list(params))?.find((t) => t.id === "cap");
      assert.deepEqual([row?.title, row?.status], ["Renamed", "running"]);
    }
    assert.equal(page.requests.list0, 0);
    page.stop();
  });

  it("an id-only event (access may be gone) refetches at once", async () => {
    const page = await mountPage();
    applyWorkspaceEventToQueryClient(page.client, updated("crew"));
    applyWorkspaceEventToQueryClient(page.client, { type: "thread.updated", threadId: "crew" } as WorkspaceEvent);
    await settle();
    assert.equal(page.requests.list0, 1);
    await page.tick(5_000);
    assert.equal(page.requests.list0, 1, "the queued refresh was dropped");
    page.stop();
  });

  it("a slow pull request read never holds up the lists, and is read again after it settles", async () => {
    const page = await mountPage("prs");
    applyWorkspaceEventToQueryClient(page.client, updated("cap"));
    await page.tick(REFRESH_DEBOUNCE_MS);
    assert.equal(page.requests.list0, 1);
    const before = page.requests.prs!;
    page.release.shift()?.();
    await page.tick(3_000);
    assert.equal(page.requests.prs, before + 1);
    page.stop();
  });

  it("an update during a slow list read is read again right after it, not after the two-second gap", async () => {
    const page = await mountPage("list0");
    page.release.shift()?.();
    await settle();
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "running" }));
    await page.tick(REFRESH_DEBOUNCE_MS);
    const before = page.requests.list0!;
    applyWorkspaceEventToQueryClient(page.client, updated("cap", { status: "idle" }));
    await page.tick(REFRESH_DEBOUNCE_MS);
    page.release.splice(0).forEach((answer) => answer());
    await page.tick(50);
    assert.equal(page.requests.list0, before + 1);
    page.release.splice(0).forEach((answer) => answer());
    page.stop();
  });

  it("an archived thread leaves the unarchived lists and stays in the others; untouched lists keep identity", () => {
    const client = new QueryClient();
    const other = [thread("x")];
    client.setQueryData(queryKeys.threads.list({ archived: false }), [thread("cap"), thread("crew")]);
    client.setQueryData(queryKeys.threads.list({ q: "cap", archived: true }), [thread("cap")]);
    client.setQueryData(queryKeys.threads.list({ projectId: "p" }), other);
    patchThreadInLists(client, "cap", { archived: true });
    assert.deepEqual(client.getQueryData<Thread[]>(queryKeys.threads.list({ archived: false }))?.map((t) => t.id), ["crew"]);
    assert.equal(client.getQueryData<Thread[]>(queryKeys.threads.list({ q: "cap", archived: true }))?.[0]?.archived, true);
    assert.equal(client.getQueryData(queryKeys.threads.list({ projectId: "p" })), other);
  });

  it("a new thread shows at once only in lists it belongs to", () => {
    const client = new QueryClient();
    const mine = queryKeys.threads.list({ archived: false, participant: "me", participantRole: "creator", limit: 60 });
    const all = queryKeys.threads.list({ archived: false, limit: 60 });
    const project = queryKeys.threads.list({ projectId: "p" });
    const withArchived = queryKeys.threads.list({ archived: true });
    const onlyArchived = queryKeys.threads.list({ archived: "only" });
    client.setQueryData(queryKeys.auth.me(), { userId: "u-me" });
    for (const key of [mine, all, project, withArchived, onlyArchived]) client.setQueryData(key, []);
    const ids = (key: readonly unknown[]) => client.getQueryData<Thread[]>(key)?.map((t) => t.id);
    const created = (id: string, createdByUserId: string) =>
      applyWorkspaceEventToQueryClient(client, { type: "thread.created", thread: thread(id, { createdByUserId }) } as WorkspaceEvent);
    created("theirs", "u-ana");
    created("own", "u-me");
    assert.deepEqual([ids(all), ids(mine), ids(project)], [["own", "theirs"], ["own"], []]);
    assert.deepEqual([ids(withArchived), ids(onlyArchived)], [["own", "theirs"], []]);
  });
});
