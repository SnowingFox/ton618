import { afterEach, beforeEach, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  createMemoryStorage,
  queryKeys,
  setCoreStorageAdapter,
  useComposerStore,
  useThreadInteractionStore,
  useThreadStreamStore,
  type PlatformAdapter,
  type QueuedMessage,
  type ThreadDetail,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { QueuedMessages } from "../workstreams/queued-messages";
import { useThreadSteerQueue } from "./use-thread-steer-queue";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const ID = "th-exec";
const origFetch = globalThis.fetch;
const storage = createMemoryStorage();

beforeEach(() => setCoreStorageAdapter(storage));
afterEach(() => {
  globalThis.fetch = origFetch;
  useThreadInteractionStore.setState({ steerQueueByThread: {} });
  useThreadStreamStore.setState({ threads: {} });
  useComposerStore.setState({ draftsByThread: {} });
});

const queued = (patch: Partial<QueuedMessage> = {}): QueuedMessage => ({
  id: "qm-1",
  threadId: ID,
  senderUserId: "u-me",
  message: "one more thing",
  createdAt: "2026-12-23T10:00:00Z",
  ...patch,
});

function wrap(queryClient: ReturnType<typeof createDefaultQueryClient>, children: React.ReactNode) {
  return (
    <CoreProvider platform={PLATFORM} storage={storage} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      {children}
    </CoreProvider>
  );
}

// TON-381: a running turn that takes no messages (codex exec) answers a steer with the queued message.
test("a steer the running turn doesn't take moves to the messages that wait on the server", async () => {
  globalThis.fetch = (async (input: RequestInfo | URL) =>
    new Response(JSON.stringify(String(input).endsWith("/steer") ? { queued: queued() } : {}), {
      status: String(input).endsWith("/steer") ? 202 : 200,
      headers: { "Content-Type": "application/json" },
    })) as typeof fetch;
  const queryClient = createDefaultQueryClient();
  const detail = {
    thread: { id: ID, title: "t", harness: "codex", status: "running" },
    turns: [],
    blocks: [],
    latestSeq: 1,
    queuedMessages: [],
  } as unknown as ThreadDetail;
  queryClient.setQueryData(queryKeys.threads.detail(ID), detail);
  useThreadStreamStore.getState().hydrate(ID, detail);

  let steer: ReturnType<typeof useThreadSteerQueue>["handleSteer"] | null = null;
  function Harness(): null {
    steer = useThreadSteerQueue({
      threadId: ID,
      detail,
      detailFetching: false,
      stream: useThreadStreamStore((s) => s.threads[ID]),
      activeTurnId: "turn-1",
      activeTurnOwner: undefined,
      isStreaming: true,
      hasChatRoom: false,
      chatRoomViewerId: "u-me",
      questionRouting: { answerAsOther: false, submitText: () => false },
      sendMessage: () => undefined,
      enqueueLocalPending: () => undefined,
    }).handleSteer;
    return null;
  }
  const root = mountHeadless(wrap(queryClient, <Harness />));
  try {
    flushSync(() => steer!("one more thing"));
    expect(useThreadInteractionStore.getState().steerQueueByThread[ID]?.length).toBe(1);
    for (let i = 0; i < 50 && useThreadInteractionStore.getState().steerQueueByThread[ID]?.length; i++) {
      await new Promise((r) => setTimeout(r, 10));
    }
    expect(useThreadInteractionStore.getState().steerQueueByThread[ID] ?? []).toEqual([]);
    expect(
      queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail(ID))?.queuedMessages?.map((q) => q.id),
    ).toEqual(["qm-1"]);
  } finally {
    root.unmount();
  }
});

test("a waiting message of an agent carries its thread's code, and two agents stay apart", () => {
  const from = (id: string, threadCode: string) =>
    queued({ id, message: `text of ${threadCode}`, source: { kind: "thread", threadId: id, threadCode } });
  const html = renderToStaticMarkup(
    wrap(
      createDefaultQueryClient(),
      <QueuedMessages threadId={ID} queue={[from("a", "TH-7"), from("b", "TH-8")]} members={[]} />,
    ),
  );
  expect(html).toContain("TH-7");
  expect(html).toContain("TH-8");
  expect(html.split('data-slot="queued-message"').length - 1).toBe(2);
});
