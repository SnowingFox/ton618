import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryObserver } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import type { CloudSandbox } from "../protocol/cloud";
import { queryKeys } from "./query-key-factory";
import { readAboutSandboxes, takeSandboxAnswer } from "./sandbox-access-loss";

const { cloud } = queryKeys;
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
const failing = (status: number) => () => Promise.reject(Object.assign(new Error("no"), { status }));

function open(status: number) {
  const client = createDefaultQueryClient();
  let reads = 0;
  client.setQueryData(cloud.detail("sbx"), { sandbox: { id: "sbx", thread: { title: "Private" } } });
  client.setQueryData(cloud.events("sbx"), { events: [{ sandboxId: "sbx", actorName: "Ada" }] });
  client.setQueryData(cloud.lists(), { sandboxes: [{ id: "sbx", thread: { title: "Private" } }] });
  client.setQueryData(cloud.logs("sbx"), ["Private"]);
  client.setQueryData(cloud.detail("other"), { sandbox: { id: "other" } });
  const page = new QueryObserver(client, { queryKey: cloud.detail("sbx"), staleTime: Infinity, queryFn: () => (++reads, { sandbox: { id: "sbx" } }) });
  const close = page.subscribe(() => undefined);
  const refuse = (queryKey: readonly unknown[]) => client.fetchQuery({ queryKey, queryFn: failing(status), retry: false, staleTime: 0 }).catch(() => undefined);
  return { client, refuse, reads: () => reads, data: (key: readonly unknown[]) => client.getQueryData(key), close };
}

describe("a sandbox that the server refuses", () => {
  for (const [what, key] of [["the question before End", cloud.endQuestion("sbx", "menu")], ["its logs, which were there before", cloud.logs("sbx")]] as const) {
    it(`404 for ${what}: the page and the older events go, too`, async () => {
      const t = open(404);
      await t.refuse(key);
      await tick();
      assert.deepEqual([t.data(key), t.data(cloud.events("sbx")), t.data(cloud.lists())], [undefined, undefined, undefined]);
      assert.deepEqual([t.data(cloud.detail("sbx")), t.reads()], [{ sandbox: { id: "sbx" } }, 1]);
      t.close();
    });
  }

  for (const [what, key] of [["another level of its logs", cloud.logs("sbx", "error")], ["another range of its metrics", cloud.metrics("sbx", "6h")]] as const) {
    it(`404 for ${what}: the logs and events that were read before go, once`, async () => {
      const t = open(404);
      for (let i = 0; i < 3; i++) {
        await t.refuse(key);
        await tick();
      }
      assert.deepEqual([t.data(cloud.logs("sbx")), t.data(cloud.events("sbx")), t.data(cloud.lists()), t.reads()], [undefined, undefined, undefined, 1]);
      t.close();
    });
  }

  it("logs or metrics that somebody never had say nothing new, however often they are asked for", async () => {
    const t = open(404);
    for (const key of [cloud.events("sbx"), cloud.logs("sbx")]) t.client.removeQueries({ queryKey: key });
    await t.refuse(cloud.logs("sbx", "error"));
    await t.refuse(cloud.metrics("sbx"));
    await tick();
    assert.ok(t.data(cloud.lists()));
    assert.equal(t.reads(), 0);
    t.close();
  });

  it("the older events of another sandbox that are on their way arrive", async () => {
    const t = open(404);
    let arrive = (_: unknown) => undefined as void;
    const reading = t.client.fetchQuery({ queryKey: cloud.events("other"), queryFn: () => new Promise((resolve) => (arrive = resolve)) });
    await t.refuse(cloud.events("sbx"));
    arrive({ events: [] });
    assert.deepEqual(await reading, { events: [] });
    t.close();
  });

  for (const status of [403, 404]) {
    it(`${status} for its events: all that names it goes, and its page is read again once`, async () => {
      const t = open(status);
      await t.refuse(cloud.events("sbx"));
      await tick();
      assert.deepEqual([t.data(cloud.events("sbx")), t.data(cloud.lists()), t.data(cloud.logs("sbx"))], [undefined, undefined, undefined]);
      assert.deepEqual([t.data(cloud.detail("sbx")), t.reads()], [{ sandbox: { id: "sbx" } }, 1]);
      assert.deepEqual(t.data(cloud.detail("other")), { sandbox: { id: "other" } });
      t.close();
    });
  }

  it("a failure that can pass takes nothing away", async () => {
    const t = open(503);
    await t.refuse(cloud.events("sbx"));
    await tick();
    assert.ok(t.data(cloud.events("sbx")) && t.data(cloud.lists()));
    assert.equal(t.reads(), 0);
    t.close();
  });
});

describe("an answer that shows less of a sandbox than before", () => {
  const SBX = { id: "sbx", kind: "thread", state: "running" } as CloudSandbox;
  const PRIVATE = { id: "t", code: "TH-1", title: "Private" };
  const named = { ...SBX, threadId: "t", thread: PRIVATE };
  const USED = [{ threadId: "t", threadTitle: "Private", lastSandboxId: "sbx" }, { threadId: "z", threadTitle: "Birch", lastSandboxId: "other" }];

  /** Everything a page can hold of it, and what `answer` leaves of that. */
  function take(key: readonly unknown[], answer: unknown, before: CloudSandbox = named) {
    const client = createDefaultQueryClient();
    const all: [readonly unknown[], unknown][] = [
      [cloud.detail("sbx"), { sandbox: before, events: [{ id: 1, actorName: "Ada" }], canManage: true }],
      [cloud.events("sbx"), { events: [{ sandboxId: "sbx", actorName: "Ada" }] }],
      [cloud.logs("sbx"), { lines: ["Private"] }], [cloud.logs("sbx", "error"), { lines: ["Private"] }], [cloud.metrics("sbx", "seen"), [{ cpuUsedPct: 3 }]],
      [cloud.list({ limit: 5 }), { sandboxes: [{ id: "other", thread: { id: "z" } }, before] }],
      [cloud.memory(), { usedMb: 4, sandboxes: [{ id: "sbx", threadId: "t", threadCode: "TH-1", threadTitle: "Private", memoryMb: 4 }] }],
      [cloud.sandboxUsage({ tz: "UTC" }), { threads: USED }],
      [cloud.detail("other"), { sandbox: { id: "other", thread: { id: "z" } }, events: [{ id: 2 }] }], [cloud.logs("other"), { lines: ["Birch"] }],
    ];
    for (const [k, v] of all) client.setQueryData(k, v);
    takeSandboxAnswer(client, key, answer, new AbortController().signal);
    return { client, unchanged: all.every(([k, v]) => client.getQueryData(k) === v) };
  }

  for (const [what, key] of [["the page", cloud.detail("sbx")], ["the read before End", cloud.endQuestion("sbx", "menu")]] as const) {
    it(`${what} without its thread and events: no name, log or event of it stays, in any copy`, () => {
      const t = take(key, { sandbox: SBX, events: [], canManage: true });
      // The page's own answer takes the place of the old one right after this.
      if (key[1] === "sandbox") t.client.setQueryData(key, { sandbox: SBX, events: [] });
      const left = JSON.stringify(t.client.getQueryCache().getAll().map((q) => q.state.data));
      assert.doesNotMatch(left, /Private|Ada/);
      assert.equal(t.client.getQueryData(cloud.sandboxUsage({ tz: "UTC" })), undefined);
      assert.deepEqual(JSON.parse(JSON.stringify(t.client.getQueryData(cloud.memory()))), { usedMb: 4, sandboxes: [{ id: "sbx", memoryMb: 4 }] });
      assert.ok(t.client.getQueryData(cloud.logs("other")) && t.client.getQueryData(cloud.detail("other")));
    });

    it(`${what} with the same as before changes nothing`, () => {
      assert.ok(take(key, { sandbox: named, events: [{ id: 1 }], canManage: true }).unchanged);
    });
  }

  it("a thread that left the sandbox is not hidden: its time stays in the list of threads", () => {
    const t = take(cloud.detail("sbx"), { sandbox: { ...SBX, threadId: "u", thread: { id: "u", code: "TH-2", title: "Next" }, wasShared: true }, events: [{ id: 1 }], canManage: true });
    assert.ok(t.unchanged);
  });

  it("an operator's page that never named the thread takes nothing from the person's own pages", () => {
    assert.ok(take(cloud.adminSandbox("sbx"), { sandbox: SBX, events: [], canManage: true }).unchanged);
  });

  /** An ended sandbox that was shared: only the usage by thread still names one. */
  function usageAlone() {
    const client = createDefaultQueryClient(), usage = cloud.sandboxUsage({ tz: "UTC" });
    let at = Date.now() - 60_000;
    const report = () => client.setQueryData(usage, { threads: USED }, { updatedAt: at });
    report();
    return {
      named: () => client.getQueryData(usage) !== undefined,
      take: (key: readonly unknown[], answer: unknown) => void client.setQueryData(key, takeSandboxAnswer(client, key, answer, new AbortController().signal)),
      /** The server gave the same rows again, after `ms`. */
      readAgain: (ms: number) => { at = Date.now() + ms; report(); },
    };
  }
  const HIDDEN = { ...SBX, state: "killed", wasShared: true } as CloudSandbox;
  const ANSWERS = [
    ["the page", cloud.detail("sbx"), (sandbox: CloudSandbox) => ({ sandbox, events: [] })],
    ["the read before End", cloud.endQuestion("sbx", "menu"), (sandbox: CloudSandbox) => ({ sandbox, events: [] })],
    ["the history", cloud.list({ limit: 9 }), (sandbox: CloudSandbox) => ({ sandboxes: [sandbox] })],
    ["the thread's own sandbox", cloud.thread("u"), (sandbox: CloudSandbox) => sandbox],
  ] as const;
  for (const [what, key, answer] of ANSWERS) {
    it(`${what} hides the thread of a sandbox that was shared: the usage by thread goes`, () => {
      const t = usageAlone();
      t.take(key, answer(HIDDEN));
      assert.equal(t.named(), false);
    });

    it(`${what} takes no usage for a thread that moved on, a disk without a thread or a hidden guest`, () => {
      for (const sandbox of [{ ...HIDDEN, threadId: "u", thread: { id: "u", code: "TH-2", title: "Next" } }, { ...HIDDEN, noThread: true }, { ...HIDDEN, ...named, sharedHidden: 1 }]) {
        const t = usageAlone();
        t.take(key, answer(sandbox as CloudSandbox));
        assert.ok(t.named(), JSON.stringify(sandbox));
      }
    });
  }

  it("a thread before that the person may still open comes back, and later answers leave it there until the thread was shown and is hidden again", () => {
    const t = usageAlone();
    const [, key, answer] = ANSWERS[0];
    t.take(key, answer(HIDDEN));
    t.readAgain(5);
    for (const [, k, a] of ANSWERS) t.take(k, a(HIDDEN));
    assert.ok(t.named());
    t.take(key, answer({ ...HIDDEN, ...named }));
    t.take(key, answer(HIDDEN));
    assert.equal(t.named(), false);
  });

  for (const [what, key, data] of [
    ["a thread's last sandbox", cloud.threadUsage("t"), { sandboxes: 1, latest: named }],
    ["the operator's list of what is kept", cloud.kept(), { cantPause: [], cantSave: [], leftovers: [named] }],
  ] as const) {
    it(`only ${what} still names it: that goes, too`, () => {
      const client = createDefaultQueryClient();
      client.setQueryData(key, data);
      takeSandboxAnswer(client, cloud.detail("sbx"), { sandbox: SBX, events: [] }, new AbortController().signal);
      assert.equal(client.getQueryData(key), undefined);
    });
  }

  it("the usage of the range before, on screen while the next one loads, goes as well", async () => {
    const client = createDefaultQueryClient();
    const range = (from: string) => ({ queryKey: cloud.sandboxUsage({ from }), staleTime: Infinity, placeholderData: (prev: unknown) => prev, queryFn: () => new Promise<unknown>(() => undefined) });
    client.setQueryData(cloud.sandboxUsage({ from: "a" }), { threads: USED });
    const page = new QueryObserver<unknown>(client, range("a"));
    const close = page.subscribe(() => undefined);
    page.setOptions(range("b"));
    assert.match(JSON.stringify(page.getCurrentResult().data), /Private/);
    takeSandboxAnswer(client, cloud.detail("sbx"), { sandbox: HIDDEN, events: [] }, new AbortController().signal);
    await tick();
    assert.equal(page.getCurrentResult().data, undefined);
    page.setOptions(range("b")); // the next render
    assert.equal(page.getCurrentResult().data, undefined);
    close();
  });

  it("pages that show the page, the history and the usage read each a few times at most, also when the usage goes on naming the thread", async () => {
    for (const sandbox of [HIDDEN, { ...HIDDEN, wasShared: undefined }]) {
      const client = createDefaultQueryClient();
      const reads: string[] = [];
      const usage = cloud.sandboxUsage({ tz: "UTC" });
      client.setQueryData(usage, { threads: USED }, { updatedAt: Date.now() - 60_000 });
      const read = (queryKey: readonly unknown[], answer: unknown, ms: number) => new QueryObserver<unknown>(client, {
        queryKey, staleTime: Infinity, retry: false,
        queryFn: async ({ signal }) => { reads.push(String(queryKey[1])); await new Promise((resolve) => setTimeout(resolve, ms)); return takeSandboxAnswer(client, queryKey, answer, signal); },
      }).subscribe(() => undefined);
      const close = [read(usage, { threads: USED }, 3), read(cloud.detail("sbx"), { sandbox, events: [] }, 8), read(cloud.list({ limit: 9 }), { sandboxes: [sandbox] }, 14)];
      await new Promise((resolve) => setTimeout(resolve, 200));
      const settled = reads.length;
      await new Promise((resolve) => setTimeout(resolve, 150));
      assert.equal(reads.length, settled);
      assert.ok(settled <= 6, reads.join(" "));
      close.forEach((stop) => stop());
      client.clear();
    }
  });

  it("an answer whose read was cancelled is not taken", () => {
    const client = createDefaultQueryClient(), stop = new AbortController();
    client.setQueryData(cloud.logs("sbx"), { lines: ["x"] });
    stop.abort();
    assert.throws(() => takeSandboxAnswer(client, cloud.detail("sbx"), { sandbox: SBX, events: [] }, stop.signal));
    assert.ok(client.getQueryData(cloud.logs("sbx")));
  });
});

describe("an answer that is older than the one that hid a thread", () => {
  const OLD = { id: "sbx", kind: "thread", state: "killed", threadId: "t", thread: { id: "t", code: "TH-1", title: "Private" } } as CloudSandbox;
  const NOW = { id: "sbx", kind: "thread", state: "killed" } as CloudSandbox;
  const row = { threadId: "t", threadTitle: "Private", lastSandboxId: "sbx" };
  const KINDS: Record<string, readonly [readonly unknown[], unknown, unknown]> = {
    "the usage by thread": [cloud.sandboxUsage({ tz: "UTC" }), { threads: [row] }, { threads: [{ seconds: 1 }] }],
    "the usage, which names it for another of its sandboxes": [cloud.sandboxUsage({ tz: "UTC" }), { threads: [{ ...row, lastSandboxId: "later" }] }, { threads: [{ seconds: 1 }] }],
    "the memory list": [cloud.memory(), { sandboxes: [{ id: "sbx", threadId: "t", threadCode: "TH-1", threadTitle: "Private" }] }, { sandboxes: [{ id: "sbx" }] }],
    "the history": [cloud.list({ limit: 7 }), { sandboxes: [OLD] }, { sandboxes: [NOW] }],
    "the page": [cloud.detail("sbx"), { sandbox: OLD, events: [{ id: 1, actorName: "Private" }] }, { sandbox: NOW, events: [] }],
    "a thread's sandbox": [cloud.thread("u"), OLD, NOW],
    "a thread's last sandbox": [cloud.threadUsage("u"), { latest: OLD }, { latest: NOW }],
    "what is kept": [cloud.kept(), { leftovers: [OLD] }, { leftovers: [NOW] }],
    "the operator's list": [cloud.adminSandboxes(), { sandboxes: [OLD] }, { sandboxes: [NOW] }],
    "the operator's page": [cloud.adminSandbox("sbx"), { sandbox: OLD, events: [] }, { sandbox: NOW, events: [] }],
    "its logs": [cloud.logs("sbx"), { lines: ["Private"] }, { lines: [] }],
    "its older events": [cloud.events("sbx"), { events: [{ sandboxId: "sbx", actorName: "Private" }] }, { events: [] }],
  };
  const hiding = [["the history", cloud.list({ limit: 9 }), { sandboxes: [NOW] }], ["the page", cloud.detail("sbx"), { sandbox: NOW, events: [] }], ["the memory list", cloud.memory(), { sandboxes: [{ id: "sbx" }] }]] as const;
  const { signal } = new AbortController();

  /** The first read of `key` starts, `meanwhile` happens, and the old answer arrives. */
  async function late(key: readonly unknown[], old: unknown, now: unknown, meanwhile: (client: ReturnType<typeof createDefaultQueryClient>) => void) {
    const client = createDefaultQueryClient();
    let reads = 0, arrive = (_: unknown) => undefined as void;
    const seen: unknown[] = [];
    const page = new QueryObserver<unknown>(client, {
      queryKey: key, staleTime: Infinity, retry: false,
      queryFn: ({ signal: own }) => readAboutSandboxes<unknown>(client, key, own, () => (++reads === 1 ? new Promise((resolve) => (arrive = resolve)) : Promise.resolve(now))),
    });
    const close = page.subscribe((result) => void seen.push(result.data));
    await tick();
    meanwhile(client);
    arrive(old);
    await tick();
    await tick();
    const result = { reads, data: client.getQueryData(key), seen: JSON.stringify(seen) };
    close();
    client.clear();
    return result;
  }

  for (const [by, hidingKey, answer] of hiding) {
    for (const [what, [key, old, now]] of Object.entries(KINDS)) {
      if (key[1] === hidingKey[1]) continue;
      it(`${by} hid it, then ${what} arrives for the first time: read again, never shown`, async () => {
        const t = await late(key, old, now, (client) => void client.setQueryData(hidingKey, takeSandboxAnswer(client, hidingKey, answer, signal)));
        assert.doesNotMatch(t.seen, /Private/);
        assert.deepEqual([t.reads, t.data], [2, now]);
      });
    }
  }

  it("nothing is read twice when the thread is shown, is another one, or is gone from the sandbox", async () => {
    for (const sandbox of [OLD, { ...NOW, wasShared: true, threadId: "u", thread: { id: "u", code: "TH-2", title: "Next" } }, { ...NOW, wasShared: true, noThread: true }] as CloudSandbox[]) {
      const [key, old, now] = KINDS["the usage by thread"]!;
      const t = await late(key, old, now, (client) => void takeSandboxAnswer(client, cloud.list({ limit: 9 }), { sandboxes: [sandbox] }, signal));
      assert.deepEqual([t.reads, t.data], [1, old], JSON.stringify(sandbox));
    }
  });

  it("the same answer once more hides nothing new, so a read that began in between counts", async () => {
    const client = createDefaultQueryClient();
    const hide = () => void takeSandboxAnswer(client, cloud.list({ limit: 9 }), { sandboxes: [{ ...NOW, wasShared: true }] }, signal);
    hide();
    let reads = 0;
    const [key, old] = KINDS["the usage by thread"]!; // an earlier thread, which the person may still open
    const answer = await readAboutSandboxes(client, key, signal, async () => (++reads, hide(), old));
    assert.deepEqual([reads, answer], [1, old]);
  });

  it("gives up when something is hidden during every read", async () => {
    const client = createDefaultQueryClient();
    let reads = 0;
    const [key, old] = KINDS["the usage by thread"]!;
    await assert.rejects(readAboutSandboxes(client, key, signal, async () => {
      takeSandboxAnswer(client, cloud.detail(`sbx_${++reads}`), { sandbox: { ...NOW, id: `sbx_${reads}` }, events: [] }, signal);
      return old;
    }), /changing right now/);
    assert.equal(reads, 3);
  });

  it("the history hides the thread: the page, its logs and the memory list that still have the name go", () => {
    const client = createDefaultQueryClient();
    client.setQueryData(cloud.detail("sbx"), { sandbox: OLD, events: [{ id: 1 }] });
    client.setQueryData(cloud.logs("sbx"), { lines: ["Private"] });
    client.setQueryData(cloud.memory(), KINDS["the memory list"]![1]);
    client.setQueryData(cloud.logs("other"), { lines: ["Birch"] });
    takeSandboxAnswer(client, cloud.list({ limit: 9 }), { sandboxes: [NOW] }, signal);
    assert.doesNotMatch(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data)), /Private/);
    assert.ok(client.getQueryData(cloud.logs("other")));
  });
});
