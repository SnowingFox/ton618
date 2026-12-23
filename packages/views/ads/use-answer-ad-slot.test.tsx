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
  useUpdatePreferences,
  useWorkspaceStore,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
  type ThreadStreamState,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useAnswerAdSlot } from "./use-answer-ad-slot";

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
function openThread({ visibility = "workspace", on = true, live = false, answerAds = true, settingsHold = Promise.resolve() }: { visibility?: Thread["visibility"]; on?: boolean; live?: boolean; answerAds?: boolean | null; settingsHold?: Promise<void> } = {}) {
  const storage = createMemoryStorage();
  setCoreStorageAdapter(storage);
  const client = createDefaultQueryClient();
  const server = { onlyViewer: true, thread: { id: "t", workspaceId: "ws", createdByUserId: "me", visibility, status: "idle" } as Thread, hold: Promise.resolve(), reads: 0 };
  const reply = () => ({ thread: { ...server.thread }, onlyViewer: server.onlyViewer, turns: [], blocks: [], latestSeq: 0 }) as unknown as ThreadDetail;
  const page = { turnId: "turn-1", show: false, slot: null as ReturnType<typeof useAnswerAdSlot>, send: () => Promise.resolve<unknown>(null), create: () => Promise.resolve<unknown>(null), invite: () => Promise.resolve<unknown>(null), link: () => Promise.resolve<unknown>(null), setAds: (_on: boolean) => Promise.resolve<unknown>(null) };
  const holds = { send: Promise.resolve(), ad: Promise.resolve() };
  const ads = { asked: [] as unknown[], reply: { ad: null } as object };
  const settings = { answerAds, hold: settingsHold };
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const path = new URL(String(input), "https://example.test").pathname;
    if (path === "/ads/answer") {
      ads.asked.push(JSON.parse(String(init?.body)));
      await holds.ad;
      return Response.json(ads.reply);
    }
    if (path === "/api/preferences") {
      if (init?.method === "PATCH") Object.assign(settings, JSON.parse(String(init.body)));
      const now = { answerAds: settings.answerAds };
      if (init?.method !== "PATCH") await settings.hold;
      init?.signal?.throwIfAborted();
      return Response.json(now);
    }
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
    const save = useUpdatePreferences();
    page.setAds = (answerAds) => save.mutateAsync({ answerAds });
    page.send = () => send.mutateAsync({ threadId: "t", input: { message: "hello" } });
    page.create = () => create.mutateAsync({ initialMessage: "hello" } as Parameters<typeof create.mutateAsync>[0]);
    page.invite = () => invite.mutateAsync({ workspaceId: "ws", input: { email: "you@example.test", role: "member" } });
    page.link = () => link.mutateAsync({ workspaceId: "ws", input: { role: "member" } });
    const stream = { threadId: "t", turnOrder: [page.turnId], turnsById: { [page.turnId]: { id: page.turnId, status: "completed" } } } as unknown as ThreadStreamState;
    // Not finished until the send below answered, like a real turn.
    page.slot = useAnswerAdSlot(detail, stream, answering);
    page.show = page.slot !== null;
    return null;
  }
  let answering = true;
  const platform = { isDesktop: false, os: "web", apiBaseUrl: "https://example.test", wsBaseUrl: "wss://example.test", openExternal: () => undefined, answerAds: { live, sample: on } } as PlatformAdapter;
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
  return { page, ads, settings, server, holds, client, answer, event, signIn, rerender: () => root.render(tree()) };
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

describe("a real ad under an answer", () => {
  const AD = { brand: "Brand", title: "Title", text: "Text", cta: "Go", href: "https://api.trygravity.ai/track/click?p=1" };

  test("nothing while asking, then the ad; the page sends two ids and is asked once", async () => {
    const t = openThread({ live: true });
    t.ads.reply = { ad: AD };
    let release = () => {};
    t.holds.ad = new Promise<void>((resolve) => (release = resolve));
    await t.answer("live-1");
    expect(t.page.slot).toBeNull();
    release();
    await settle();
    expect(t.page.slot).toEqual(AD);
    t.rerender();
    await settle();
    expect(t.ads.asked).toEqual([{ threadId: "t", turnId: "live-1" }]);
  });

  test("no ad falls back to the sample, or to nothing where the sample is off", async () => {
    for (const on of [true, false]) {
      const t = openThread({ live: true, on });
      t.ads.reply = { ad: null, reason: "country" };
      await t.answer(`fallback-${on}`);
      expect(t.page.slot).toBe(on ? "sample" : null);
      unmount();
    }
  });

  test("goes at once when somebody is invited or joins from another device, and no new one is asked for", async () => {
    const t = openThread({ live: true });
    t.ads.reply = { ad: AD };
    await t.answer("live-2");
    expect(t.page.slot).toEqual(AD);
    let release = () => {};
    t.server.hold = new Promise<void>((resolve) => (release = resolve));
    applyWorkspaceEventToQueryClient(t.client, { type: "workspace.members_changed" });
    await settle();
    expect(t.page.slot).toBeNull();
    release();
    await settle();
    expect(t.page.slot).toBeNull();
    expect(t.ads.asked).toHaveLength(1);
  });

  test("is never asked for with real ads off, or in a thread somebody else can see", async () => {
    const off = openThread();
    await off.answer("quiet-1");
    expect(off.ads.asked).toEqual([]);
    unmount();
    const shared = openThread({ live: true });
    shared.server.onlyViewer = false;
    shared.client.setQueryData(queryKeys.threads.detail("t"), (d: ThreadDetail | undefined) => (d ? { ...d, onlyViewer: false } : d));
    await shared.answer("quiet-2");
    expect(shared.ads.asked).toEqual([]);
  });
});

describe("ads turned off in Settings", () => {
  const AD = { brand: "Brand", title: "Title", text: "Text", cta: "Go", href: "https://api.trygravity.ai/track/click?p=1" };

  test("neither an ad nor the sample, and nothing is asked for", async () => {
    for (const live of [true, false]) {
      const t = openThread({ live, answerAds: false });
      t.ads.reply = { ad: AD };
      await t.answer(`off-${live}`);
      expect(t.page.slot).toBeNull();
      expect(t.ads.asked).toEqual([]);
      unmount();
    }
  });

  test("a card on screen goes at once; turned on again, only the next answer has one", async () => {
    const t = openThread({ live: true });
    t.ads.reply = { ad: AD };
    await t.answer("card");
    expect(t.page.slot).toEqual(AD);
    await t.page.setAds(false);
    await settle();
    expect(t.page.slot).toBeNull();
    await t.page.setAds(true);
    await settle();
    expect(t.page.slot).toBeNull();
    await t.answer("card-2");
    expect(t.page.slot).toEqual(AD);
  });

  test("turned off in another window: the next answer here has none, real or sample", async () => {
    for (const live of [true, false]) {
      const t = openThread({ live });
      t.ads.reply = { ad: AD };
      await t.answer(`before-${live}`);
      expect(t.page.show).toBe(true);
      const asked = t.ads.asked.length;
      t.settings.answerAds = false;
      await t.answer(`after-${live}`, async () => {
        await t.page.send();
        await settle();
      });
      expect(t.page.slot).toBeNull();
      expect(t.ads.asked).toHaveLength(asked);
      unmount();
    }
  });

  test("nothing while the setting is unknown, and a late old reading doesn't turn ads on again", async () => {
    let release = () => {};
    const t = openThread({ settingsHold: new Promise<void>((resolve) => (release = resolve)) });
    await t.answer("unknown");
    expect(t.page.slot).toBeNull();
    release();
    await settle();
    expect(t.page.slot).toBe("sample");
    t.settings.hold = new Promise<void>((resolve) => (release = resolve));
    const late = t.client.refetchQueries({ queryKey: queryKeys.preferences.all });
    await t.page.setAds(false);
    release();
    await late;
    await settle();
    expect(t.client.getQueryData<{ answerAds?: boolean }>(queryKeys.preferences.all)?.answerAds).toBe(false);
    expect(t.page.slot).toBeNull();
  });

  test("a server that doesn't know the setting gets no ads", async () => {
    const t = openThread({ answerAds: null });
    await t.answer("older-server");
    expect(t.page.slot).toBeNull();
  });
});
