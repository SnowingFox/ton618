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
  const page = { turnId: "turn-1", show: false, slot: null as ReturnType<typeof useAnswerAdSlot>, send: () => Promise.resolve<unknown>(null), create: () => Promise.resolve<unknown>(null), invite: () => Promise.resolve<unknown>(null), link: () => Promise.resolve<unknown>(null), setAds: (_on: boolean) => Promise.resolve<unknown>(null), setDark: () => Promise.resolve<unknown>(null) };
  const holds = { send: Promise.resolve(), ad: Promise.resolve() };
  const ads = { asked: [] as unknown[], reply: { ad: null } as object };
  const settings = { answerAds, hold: settingsHold, themeMode: "system", fails: false, loseReply: false, saveHold: Promise.resolve(), themeReply: Promise.resolve() };
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const path = new URL(String(input), "https://example.test").pathname;
    if (path === "/ads/answer") {
      ads.asked.push(JSON.parse(String(init?.body)));
      await holds.ad;
      return Response.json(ads.reply);
    }
    if (path === "/api/preferences") {
      if (settings.fails) return Response.json({ code: "forbidden", message: "no" }, { status: 403 });
      const patch = init?.method === "PATCH" ? (JSON.parse(String(init.body)) as object) : undefined;
      if (patch) {
        await settings.saveHold;
        Object.assign(settings, patch);
        if (settings.loseReply) throw new TypeError("connection lost");
      }
      // What the server had when it answered, however late the answer comes.
      const now = { answerAds: settings.answerAds, themeMode: settings.themeMode };
      if (!patch) await settings.hold;
      else if ("themeMode" in patch) await settings.themeReply;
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
    page.setDark = () => save.mutateAsync({ themeMode: "dark" });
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

// The four orders TH-2764 found in the review of #386, and what must hold in each.
describe("the ads switch when replies are slow, fail or come late", () => {
  const later = () => {
    let release = () => {};
    const wait = new Promise<void>((resolve) => (release = resolve));
    return { wait, release: () => release() };
  };
  const stored = (t: ReturnType<typeof openThread>) => t.client.getQueryData<{ answerAds?: boolean; themeMode?: string }>(queryKeys.preferences.all);

  test("a new answer waits for its own reading: nothing meanwhile, then what the server says", async () => {
    for (const nowOn of [true, false]) {
      const t = openThread();
      await t.answer(`early-${nowOn}`);
      expect(t.page.slot).toBe("sample");
      const slow = later();
      t.settings.hold = slow.wait;
      t.settings.answerAds = nowOn;
      await t.answer(`slow-${nowOn}`);
      expect(t.page.slot).toBeNull();
      slow.release();
      await settle();
      expect(t.page.slot).toBe(nowOn ? "sample" : null);
      unmount();
    }
  });

  test("a failed reading leaves the answer without, and takes a card on screen away for good", async () => {
    const t = openThread();
    await t.answer("card-stands");
    expect(t.page.slot).toBe("sample");
    t.settings.fails = true;
    await t.client.refetchQueries({ queryKey: queryKeys.preferences.all });
    await settle();
    expect(t.page.slot).toBeNull();
    await t.answer("no-reading");
    expect(t.page.slot).toBeNull();
    t.settings.fails = false;
    await t.client.refetchQueries({ queryKey: queryKeys.preferences.all });
    await settle();
    expect(t.page.slot).toBeNull();
    await t.answer("readable-again");
    expect(t.page.slot).toBe("sample");
  });

  test("a card on screen stays while the setting is read again, and goes when it is off", async () => {
    const t = openThread();
    await t.answer("read-again");
    const slow = later();
    t.settings.hold = slow.wait;
    t.settings.answerAds = false;
    const reading = t.client.refetchQueries({ queryKey: queryKeys.preferences.all });
    await settle();
    expect(t.page.slot).toBe("sample");
    slow.release();
    await reading;
    await settle();
    expect(t.page.slot).toBeNull();
  });

  test("a reading that began during the save can't bring the old value back", async () => {
    const t = openThread();
    await t.answer("late-reading");
    const save = later();
    const slow = later();
    t.settings.saveHold = save.wait;
    const saving = t.page.setAds(false);
    await settle();
    t.settings.hold = slow.wait;
    const reading = t.client.refetchQueries({ queryKey: queryKeys.preferences.all });
    await settle();
    t.settings.hold = Promise.resolve();
    save.release();
    await saving;
    await settle();
    expect(stored(t)?.answerAds).toBe(false);
    slow.release();
    await reading;
    await settle();
    expect(stored(t)?.answerAds).toBe(false);
  });

  test("a late reply about another setting changes that one only", async () => {
    const t = openThread();
    await t.answer("late-reply");
    const theme = later();
    const slow = later();
    t.settings.themeReply = theme.wait;
    const saving = t.page.setDark();
    await settle();
    await t.page.setAds(false);
    t.settings.hold = slow.wait;
    theme.release();
    await saving;
    // Before the reading that follows the last save has an answer.
    expect(stored(t)).toEqual({ answerAds: false, themeMode: "dark" });
    slow.release();
    await settle();
    expect(stored(t)).toEqual({ answerAds: false, themeMode: "dark" });
  });

  test("a save whose reply is lost: the server is asked what it has", async () => {
    const t = openThread();
    await t.answer("lost-reply");
    t.settings.loseReply = true;
    expect(await t.page.setAds(false).then(() => "saved", () => "failed")).toBe("failed");
    await settle();
    expect(stored(t)?.answerAds).toBe(false);
    expect(t.page.slot).toBeNull();
  });

  test("another setting saved while an answer waits for its reading: it waits for the next one", async () => {
    const t = openThread();
    await t.answer("before-the-save");
    const slow = later();
    t.settings.hold = slow.wait;
    await t.answer("save-between");
    t.settings.answerAds = false; // in another window
    await t.page.setDark();
    await settle();
    expect(t.page.slot).toBeNull();
    slow.release();
    await settle();
    expect(stored(t)).toEqual({ answerAds: false, themeMode: "dark" });
    expect(t.page.slot).toBeNull();
  });

  test("a setting saved during the very first reading is not undone by it", async () => {
    const slow = later();
    const t = openThread({ settingsHold: slow.wait });
    await settle();
    await t.page.setDark();
    slow.release();
    await settle();
    expect(stored(t)?.themeMode).toBe("dark");
  });
});
