import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  createMemoryStorage,
  queryKeys,
  resetClientStateForAuthChange,
  setCoreStorageAdapter,
  useCreateThread,
  useCreateWorkspaceInvitation,
  useCreateWorkspaceInviteLink,
  useSendTurn,
  useThread,
  useWorkspaceStore,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
  type ThreadStreamState,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useAnswerAdSample } from "./use-answer-ad-sample";

// Based on TH-2784's review fixture for #356: the app's own hooks, a mocked server.
useHeadlessReactRoot();
const realFetch = globalThis.fetch;
const settle = () => new Promise<void>((resolve) => setTimeout(resolve, 30));

let unmount = () => {};
afterEach(() => {
  unmount();
  globalThis.fetch = realFetch;
  useWorkspaceStore.getState().clear();
});

/** A page on thread "t" whose newest answer is `turnId`, signed in as "me". */
function openThread({ visibility = "workspace", on = true }: { visibility?: Thread["visibility"]; on?: boolean } = {}) {
  const storage = createMemoryStorage();
  setCoreStorageAdapter(storage);
  const client = createDefaultQueryClient();
  const server = { onlyViewer: true, thread: { id: "t", workspaceId: "ws", createdByUserId: "me", visibility, status: "idle" } as Thread, hold: Promise.resolve(), reads: 0 };
  const reply = () => ({ thread: { ...server.thread }, onlyViewer: server.onlyViewer, turns: [], blocks: [], latestSeq: 0 }) as unknown as ThreadDetail;
  const page = { turnId: "turn-1", show: false, send: () => Promise.resolve<unknown>(null), create: () => Promise.resolve<unknown>(null), invite: () => Promise.resolve<unknown>(null), link: () => Promise.resolve<unknown>(null) };
  const holds = { send: Promise.resolve() };
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const path = new URL(String(input)).pathname;
    if (path === "/api/threads/t/turns") {
      const id = page.turnId;
      await holds.send;
      return Response.json({ id, status: "running" }, { status: 201 });
    }
    if (path === "/api/threads" && init?.method === "POST") return Response.json({ ...server.thread, lastTurnId: page.turnId }, { status: 201 });
    if (path === "/api/threads/t") {
      server.reads += 1;
      await server.hold;
      return Response.json(reply());
    }
    if (path.startsWith("/api/workspaces/ws/invit")) {
      server.onlyViewer = false;
      return Response.json({ id: "i", workspaceId: "ws" }, { status: 201 });
    }
    throw new Error(`unexpected request ${path}`);
  }) as typeof fetch;
  const signIn = (userId: string) => client.setQueryData(queryKeys.auth.me(), { kind: "user", userId, activeWorkspaceId: "ws" });
  signIn("me");
  client.setQueryData(queryKeys.threads.detail("t"), reply());

  function Page() {
    const detail = useThread("t").data;
    const send = useSendTurn();
    const create = useCreateThread();
    const invite = useCreateWorkspaceInvitation();
    const link = useCreateWorkspaceInviteLink();
    page.send = () => send.mutateAsync({ threadId: "t", input: { message: "hello" } });
    page.create = () => create.mutateAsync({ initialMessage: "hello" } as Parameters<typeof create.mutateAsync>[0]);
    page.invite = () => invite.mutateAsync({ workspaceId: "ws", input: { email: "you@example.test", role: "member" } });
    page.link = () => link.mutateAsync({ workspaceId: "ws", input: { role: "member" } });
    const stream = { threadId: "t", turnOrder: [page.turnId], turnsById: { [page.turnId]: { id: page.turnId, status: "completed" } } } as unknown as ThreadStreamState;
    // Not finished until the send below answered, like a real turn.
    page.show = useAnswerAdSample(detail, stream, answering);
    return null;
  }
  let answering = true;
  const platform = { isDesktop: false, os: "web", apiBaseUrl: "https://example.test", wsBaseUrl: "wss://example.test", openExternal: () => undefined, answerAdSample: on } as PlatformAdapter;
  const tree = () => (
    <CoreProvider platform={platform} queryClient={client} storage={storage} autoConnectWorkspaceEvents={false}>
      <Page />
    </CoreProvider>
  );
  const root = mountHeadless(tree());
  unmount = () => {
    root.unmount();
    client.clear();
  };
  const answer = async (turnId: string, start: () => Promise<unknown> = () => page.send()) => {
    answering = true;
    page.turnId = turnId;
    root.render(tree());
    await start();
    answering = false;
    root.render(tree());
    await settle();
  };
  const event = (thread: Partial<Thread>) =>
    applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "t", thread: { ...server.thread, ...thread } } as Parameters<typeof applyWorkspaceEventToQueryClient>[1]);
  return { page, server, holds, client, answer, event, signIn, rerender: () => root.render(tree()) };
}

describe("the sample under an answer", () => {
  test("shows for my own answer, also when the message started the thread, and never when switched off", async () => {
    const a = openThread();
    await a.answer("mine");
    expect(a.page.show).toBe(true);
    await a.answer("first-message", () => a.page.create());
    expect(a.page.show).toBe(true);
    unmount();
    const off = openThread({ on: false });
    await off.answer("mine-2");
    expect(off.page.show).toBe(false);
  });

  for (const how of ["invite", "link"] as const) {
    test(`goes at once after an ${how === "invite" ? "email invitation" : "invite link"}, before any new answer of the server`, async () => {
      const t = openThread();
      await t.answer(`before-${how}`);
      expect(t.page.show).toBe(true);
      let release = () => {};
      t.server.hold = new Promise<void>((resolve) => (release = resolve));
      await t.page[how]();
      await settle();
      expect(t.page.show).toBe(false);
      release();
      await settle();
      expect(t.page.show).toBe(false);
    });
  }

  test("goes at once when the thread opens to the workspace, and comes back only with the next answer", async () => {
    const t = openThread({ visibility: "private" });
    await t.answer("read-1");
    expect(t.page.show).toBe(true);
    let release = () => {};
    t.server.hold = new Promise<void>((resolve) => (release = resolve));
    t.event({ visibility: "workspace" });
    await settle();
    expect(t.page.show).toBe(false);
    // The server says that still nobody else can see it: not under the answer being read.
    release();
    const asked = () => t.client.getQueryData<ThreadDetail>(queryKeys.threads.detail("t"))?.onlyViewer;
    for (let i = 0; i < 100 && asked() === undefined; i++) await settle();
    expect(t.client.getQueryData<ThreadDetail>(queryKeys.threads.detail("t"))?.onlyViewer).toBe(true);
    expect(t.page.show).toBe(false);
    await t.answer("read-2");
    expect(t.page.show).toBe(true);
  });

  test("an ordinary update of the thread leaves it alone", async () => {
    const t = openThread();
    await t.answer("steady");
    t.event({ title: "Renamed" });
    expect(t.page.show).toBe(true);
    await settle();
    expect(t.page.show).toBe(true);
  });

  test("a turn belongs to who sent it, also when the reply comes after another person signed in", async () => {
    for (const late of [false, true]) {
      const t = openThread({ visibility: "private" });
      t.signIn("editor");
      let release = () => {};
      if (late) t.holds.send = new Promise<void>((resolve) => (release = resolve));
      t.page.turnId = `editors-${late}`;
      t.rerender();
      const sent = t.page.send();
      await settle();
      if (!late) await sent;
      resetClientStateForAuthChange({ queryClient: t.client });
      t.signIn("me");
      release();
      await sent;
      await t.answer(t.page.turnId, async () => {});
      expect(t.client.getQueryData<ThreadDetail>(queryKeys.threads.detail("t"))?.onlyViewer).toBe(true);
      expect(t.page.show).toBe(false);
      unmount();
    }
  });
});
