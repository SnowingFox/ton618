import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  returnMessage,
  useComposerStore,
  useThreadInteractionStore,
  useThreadStream,
  useThreadStreamStore,
  type PlatformAdapter,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { loadRecentMentions, rememberMention } from "../composer/recent-mentions";

useHeadlessReactRoot();

// TON-360, review of #372: a quote in the composer or in a queued message is somebody else's text.
// It goes with the thread; what the person wrote themselves stays.

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://fixture.invalid", wsBaseUrl: "ws://fixture.invalid", openExternal: () => undefined } as unknown as PlatformAdapter;
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const quote = (of: string) => ({ turnId: `turn-${of}`, senderName: "Ana", preview: `SECRET ${of}` });
const file = { id: "f1", name: "mine.txt", kind: "file" } as never;
const thread = { id: "shared", title: "Shared", status: "idle", targetId: "t", cwd: "/r" };
const real = { fetch: globalThis.fetch, socket: globalThis.WebSocket, storage: Object.getOwnPropertyDescriptor(globalThis, "localStorage") };

let allowed = true;
let stop = () => {};
beforeEach(() => {
  allowed = true;
  const kept = new Map<string, string>();
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) } });
  globalThis.WebSocket = class { readyState = 0; send() {} close() {} } as unknown as typeof WebSocket;
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const open = new URL(String(input)).pathname === "/api/threads/shared";
    const [status, body] = !open ? [200, []] : allowed ? [200, { thread, turns: [], blocks: [], liveActive: false, latestSeq: 1, totalTurns: 0 }] : [404, { code: "not_found", message: "thread not found" }];
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  }) as typeof fetch;
});
afterEach(() => {
  stop();
  useThreadStreamStore.setState({ threads: {}, forgotten: {} });
  useComposerStore.getState().reset();
  useThreadInteractionStore.getState().reset();
  globalThis.fetch = real.fetch;
  globalThis.WebSocket = real.socket;
  if (real.storage) Object.defineProperty(globalThis, "localStorage", real.storage);
  else delete (globalThis as { localStorage?: unknown }).localStorage;
});

function open() {
  const client = createDefaultQueryClient();
  function Page(): null {
    useThreadStream("shared");
    return null;
  }
  const root = mountHeadless(<CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}><Page /></CoreProvider>);
  stop = () => {
    root.unmount();
    client.clear();
  };
  return client;
}

/** The person answers a message in `shared`, and one in another thread; one more waits in the queue. */
function write() {
  const composer = useComposerStore.getState();
  for (const id of ["shared", "other"]) {
    composer.setDraft(id, `my words in ${id}`);
    composer.addAttachment(file, id);
    composer.setReplyTo(id, quote(id));
  }
  useThreadInteractionStore.getState().enqueueSteer("shared", { id: "q", text: "my queued words", turnId: null, baseline: 0, status: "queued", createdAt: Date.now(), replyTo: quote("shared") });
}

function expectOnlyOwnText() {
  const { replyToByThread, draftsByThread, attachmentsByThread } = useComposerStore.getState();
  const queue = useThreadInteractionStore.getState().steerQueueByThread["shared"];
  expect(replyToByThread["shared"]).toBeUndefined();
  expect(JSON.stringify(queue)).not.toContain("SECRET");
  expect(queue?.map((item) => item.text)).toEqual(["my queued words"]);
  expect(draftsByThread["shared"]).toBe("my words in shared");
  expect(attachmentsByThread["shared"]).toHaveLength(1);
  expect(replyToByThread["other"]).toEqual(quote("other"));
}

describe("a quote goes with the thread it quotes", () => {
  for (const type of ["thread.updated", "thread.deleted"] as const) {
    test(`on ${type}`, async () => {
      const client = open();
      await wait(20);
      write();
      allowed = false;
      applyWorkspaceEventToQueryClient(client, { type, threadId: "shared" } as never);
      expectOnlyOwnText();
    });
  }

  test("when the thread is refused without a notice", async () => {
    const client = open();
    await wait(20);
    write();
    allowed = false;
    await client.invalidateQueries({ queryKey: ["threads", "detail", "shared"] });
    await wait(20);
    expectOnlyOwnText();
  });

  test("when the first read of the thread is refused", async () => {
    allowed = false;
    write();
    open();
    await wait(20);
    expectOnlyOwnText();
  });

  test("and a send that fails later gives the words back without it; a grant allows quoting again", async () => {
    const client = open();
    await wait(20);
    allowed = false;
    applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "shared" } as never);
    returnMessage("shared", { text: "my words" }, undefined, quote("shared"));
    expect(useComposerStore.getState().draftsByThread["shared"]).toBe("my words");
    expect(useComposerStore.getState().replyToByThread["shared"]).toBeUndefined();
    await wait(20);
    allowed = true;
    await client.invalidateQueries({ queryKey: ["threads", "detail", "shared"] });
    await wait(20);
    useComposerStore.getState().setReplyTo("shared", quote("shared"));
    expect(useComposerStore.getState().replyToByThread["shared"]).toEqual(quote("shared"));
  });
});

test("a lost thread's title leaves the recent mentions, the others stay", () => {
  for (const [category, id] of [["threads", "shared"], ["threads", "other"], ["captains", "shared"], ["people", "shared"]]) {
    rememberMention({ key: `${category}:${id}`, category, label: `${category} ${id}`, token: id } as never);
  }
  useThreadStreamStore.getState().forgetThread("shared");
  expect(loadRecentMentions().map((m) => m.key)).toEqual(["people:shared", "threads:other"]);
});
