import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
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
  type Thread,
  type ThreadDetail,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { ThreadRunSettingsProvider, useThreadRunSettings, type ThreadRunSettingsSource } from "../thread/thread-run-settings";
import { useSideThreadSend } from "./use-side-thread-send";

useHeadlessReactRoot();

// TON-219: what is done in the pane counts for the pane's thread only. The page's composer (its
// settings and what is typed there) belongs to another thread.

const PLATFORM: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
};
const pane = {
  id: "th-pane", code: "TH-9", title: "Slow query", targetId: "t", cwd: "/repo", harness: "codex", modelKey: "pane-model",
  routeId: "pane-route", effort: "low", permissionMode: "default", status: "running", lastActivityAt: "", createdAt: "", updatedAt: "",
} as Thread;
const detail = {
  thread: pane, latestSeq: 1, liveActive: true, activeTurnId: "turn-live", blocks: [],
  turns: [{ id: "turn-live", threadId: "th-pane", userMessage: "go", harness: "codex", modelKey: "m", routeId: "r", status: "running", startedAt: "" }],
} as unknown as ThreadDetail;
const origFetch = globalThis.fetch;
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

describe("the pane never writes to the page's composer", () => {
  const storage = createMemoryStorage();
  const calls: { path: string; body: Record<string, unknown> }[] = [];

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
    calls.length = 0;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (init?.method === "POST") calls.push({ path, body: JSON.parse(String(init.body)) });
      return new Response(JSON.stringify({ steerId: "s1", turnId: "turn-live", status: "queued" }), { status: 202, headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;
  });
  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  function mount(questionRouting?: Parameters<typeof useSideThreadSend>[0]["questionRouting"], thread = pane) {
    const queryClient = createDefaultQueryClient();
    queryClient.setQueryData(queryKeys.threads.detail("th-pane"), detail);
    useThreadStreamStore.getState().hydrate("th-pane", detail);
    let ctrl: ReturnType<typeof useSideThreadSend> | undefined;
    function Pane(): null {
      const stream = useThreadStreamStore((s) => s.threads["th-pane"]);
      ctrl = useSideThreadSend({
        sideThreadId: "th-pane", thread, detail, detailFetching: false, stream, activeTurnId: "turn-live", isStreaming: true,
        modelKey: "pane-model", routeId: "pane-route", effort: "low", fastMode: false, allowPlanMode: true, questionRouting,
      });
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} storage={storage} queryClient={queryClient} autoConnectWorkspaceEvents={false}><Pane /></CoreProvider>,
    );
    return { get: () => ctrl!, root };
  }

  test("a steer in the pane leaves the page's plan mode and draft alone", async () => {
    const composer = useComposerStore.getState();
    composer.setPlanMode(true);
    composer.setDraft("th-page", "/plan the migration");
    const { get, root } = mount();
    flushSync(() => get().steer.handleSteer("Use the index"));
    await wait(30);
    expect(calls.map((c) => c.path)).toEqual(["/api/threads/th-pane/steer"]);
    expect(useComposerStore.getState().planMode).toBe(true);
    expect(useComposerStore.getState().draftsByThread["th-page"]).toBe("/plan the migration");
    root.unmount();
  });

  test("a thread that is planning keeps planning when a message is sent from the pane", async () => {
    const { get, root } = mount(undefined, { ...pane, planMode: true });
    flushSync(() => get().handleSubmit("Also cover the index"));
    await wait(30);
    expect(calls[0]).toMatchObject({ path: "/api/threads/th-pane/turns", body: { message: "Also cover the index", planMode: true } });
    root.unmount();
  });

  test("text typed in the pane answers the pane's open question instead of starting a turn", async () => {
    const answered: string[] = [];
    useComposerStore.getState().setDraft("th-pane", "EU only");
    const { get, root } = mount({ answerAsOther: true, submitText: (text) => Boolean(answered.push(text)) });
    flushSync(() => get().handleSubmit("EU only"));
    flushSync(() => get().steer.handleSteer("EU only, please"));
    await wait(30);
    expect(answered).toEqual(["EU only", "EU only, please"]);
    expect(calls).toEqual([]);
    expect(useComposerStore.getState().draftsByThread["th-pane"] ?? "").toBe("");
    root.unmount();
  });
});

describe("the settings a thread's own controls use", () => {
  function read(wrap: (probe: React.ReactNode) => React.ReactNode): ThreadRunSettingsSource {
    let source: ThreadRunSettingsSource | undefined;
    function Probe(): null {
      source = useThreadRunSettings();
      return null;
    }
    mountHeadless(wrap(<Probe />)).unmount();
    return source!;
  }

  test("on the page they are the composer's, and an approved plan leaves its plan mode", () => {
    useComposerStore.getState().reset();
    useComposerStore.getState().setPlanMode(true);
    const page = read((p) => p);
    expect(page.read().planMode).toBe(true);
    page.planApproved("bypassPermissions");
    expect(useComposerStore.getState()).toMatchObject({ planMode: false, permissionMode: "bypassPermissions" });
  });

  test("in the pane they are the pane thread's, and approving a plan there leaves the page as it is", () => {
    useComposerStore.getState().reset();
    useComposerStore.getState().setPlanMode(true);
    const before = useComposerStore.getState().permissionMode;
    const inPane = read((p) => <ThreadRunSettingsProvider thread={pane} modelKey="pane-model" routeId="pane-route" effort="low" fastMode={false}>{p}</ThreadRunSettingsProvider>);
    expect(inPane.read()).toEqual({ harness: "codex", modelKey: "pane-model", routeId: "pane-route", effort: "low", fastMode: false, planMode: false, permissionMode: "default" });
    inPane.planApproved("bypassPermissions");
    expect(useComposerStore.getState()).toMatchObject({ planMode: true, permissionMode: before });
  });
});
