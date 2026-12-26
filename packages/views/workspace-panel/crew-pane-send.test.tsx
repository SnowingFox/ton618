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
  type TurnRecord,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { resolveComposerSubmitAction } from "../composer/composer-logic";
import { useSideThreadSend } from "./use-side-thread-send";

useHeadlessReactRoot();

// TON-349 review H2: the crew pane must not drop /plan. A fresh `/plan …` send posts
// planMode=true; a `/plan …` while the crew's turn runs never becomes a plain steer: it is sent as a plan,
// which waits for its turn on the server (TON-535).

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const origFetch = globalThis.fetch;
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function crewThread(patch: Partial<Thread> = {}): Thread {
  return {
    id: "th-crew", code: "TH-7", title: "Crew", targetId: "t", cwd: "/repo", captainId: "cap-1",
    harness: "claude-code", modelKey: "m", routeId: "r", effort: "high", status: "idle",
    lastActivityAt: "", createdAt: "", updatedAt: "", ...patch,
  } as Thread;
}

describe("crew pane send (TON-349 H2)", () => {
  const storage = createMemoryStorage();
  const turnBodies: Array<Record<string, unknown>> = [];
  const steerBodies: Array<Record<string, unknown>> = [];
  /** The next POST /turns answer (null = success). */
  let nextTurnError: { status: number; code: string } | null = null;

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
    turnBodies.length = 0;
    steerBodies.length = 0;
    nextTurnError = null;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/threads/th-crew/turns") && init?.method === "POST") {
        turnBodies.push(JSON.parse(String(init.body)));
        if (nextTurnError) {
          const e = nextTurnError;
          nextTurnError = null;
          return json({ code: e.code, error: e.code, message: e.code }, e.status);
        }
        return json({ id: "turn-new", threadId: "th-crew", userMessage: "x", harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: "" }, 201);
      }
      if (url.endsWith("/api/threads/th-crew/steer") && init?.method === "POST") {
        steerBodies.push(JSON.parse(String(init.body)));
        return json({ steerId: "st-1", turnId: "turn-live", status: "queued" }, 202);
      }
      return json({});
    }) as typeof fetch;
  });
  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  function mount(thread: Thread, detail: ThreadDetail, allowPlanMode: boolean) {
    const queryClient = createDefaultQueryClient();
    queryClient.setQueryData(queryKeys.threads.detail(thread.id), detail);
    useThreadStreamStore.getState().hydrate(thread.id, detail);
    let ctrl: ReturnType<typeof useSideThreadSend> | null = null;
    function Harness(): null {
      const stream = useThreadStreamStore((s) => s.threads[thread.id]);
      const activeTurnId = stream?.activeTurnId ?? null;
      ctrl = useSideThreadSend({
        sideThreadId: thread.id, thread, detail, detailFetching: false, stream, activeTurnId,
        isStreaming: Boolean(activeTurnId), modelKey: "m", routeId: "r", effort: "high", fastMode: false, allowPlanMode,
      });
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} storage={storage} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <Harness />
      </CoreProvider>,
    );
    return { get: () => ctrl!, root };
  }

  test("a fresh `/plan …` posts planMode=true with the clean prompt", async () => {
    const thread = crewThread();
    const { get, root } = mount(thread, { thread, turns: [], blocks: [], latestSeq: 1, liveActive: false }, true);
    try {
      const action = resolveComposerSubmitAction({ value: "/plan Assess the change", isStreaming: false, hasAttachments: false });
      expect(action.type).toBe("submit");
      if (action.type !== "submit") return;
      flushSync(() => get().handleSubmit(action.text, { planMode: action.planMode, skills: action.skills }));
      await wait(40);
      expect(turnBodies).toHaveLength(1);
      expect(turnBodies[0]!.message).toBe("Assess the change");
      expect(turnBodies[0]!.planMode).toBe(true);
    } finally {
      root.unmount();
    }
  });

  test("a `/plan …` while the crew's turn runs is sent as a plan that waits, never as a plain steer", async () => {
    const thread = crewThread({ status: "running" });
    const live: TurnRecord = { id: "turn-live", threadId: thread.id, userMessage: "go", harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: "" };
    const { get, root } = mount(thread, { thread, turns: [live], blocks: [], latestSeq: 1, liveActive: true, activeTurnId: "turn-live" }, true);
    try {
      const action = resolveComposerSubmitAction({ value: "/plan Assess the change", isStreaming: true, hasAttachments: false });
      expect(action.type).toBe("steer");
      if (action.type !== "steer") return;
      flushSync(() => get().steer.handleSteer(action.text, { planMode: action.planMode, skills: action.skills }));
      await wait(40);
      expect(steerBodies).toHaveLength(0);
      expect(turnBodies.map((b) => [b.message, b.planMode])).toEqual([["Assess the change", true]]);
      // A normal steer still goes through.
      flushSync(() => get().steer.handleSteer("also check CI", { planMode: false, skills: [] }));
      await wait(40);
      expect(steerBodies.map((b) => b.text)).toEqual(["also check CI"]);
    } finally {
      root.unmount();
    }
  });

  test("a read-only side thread never sends planMode=true", async () => {
    const thread = crewThread({ id: "th-crew", captainId: undefined, parentThreadId: "th-main" });
    const { get, root } = mount(thread, { thread, turns: [], blocks: [], latestSeq: 1, liveActive: false }, false);
    try {
      flushSync(() => get().handleSubmit("Assess", { planMode: true, skills: [] }));
      await wait(40);
      expect(turnBodies[0]!.planMode).toBe(false);
    } finally {
      root.unmount();
    }
  });

  // v2 H2: whatever refuses a plan send (validation error, plan_needs_idle 409, a turn that
  // started first), the draft comes back still marked /plan, and the retry plans again.
  for (const [label, err] of [
    ["a validation error", { status: 400, code: "validation_error" }],
    ["plan_needs_idle (a turn started first)", { status: 409, code: "plan_needs_idle" }],
    ["turn_owner_only", { status: 409, code: "turn_owner_only" }],
  ] as const) {
    test(`after ${label}, the restored draft keeps /plan and the retry posts planMode=true`, async () => {
      const thread = crewThread();
      const { get, root } = mount(thread, { thread, turns: [], blocks: [], latestSeq: 1, liveActive: false }, true);
      try {
        nextTurnError = err;
        useComposerStore.getState().setDraft(thread.id, "/plan Assess the change");
        const first = resolveComposerSubmitAction({ value: "/plan Assess the change", isStreaming: false, hasAttachments: false });
        if (first.type !== "submit") throw new Error("expected submit");
        flushSync(() => get().handleSubmit(first.text, { planMode: first.planMode, skills: first.skills }));
        await wait(40);
        const draft = useComposerStore.getState().draftsByThread[thread.id] ?? "";
        expect(String(draft)).toBe("/plan Assess the change");
        // Nothing was queued or steered as plain text.
        expect(steerBodies).toHaveLength(0);
        expect(useThreadInteractionStore.getState().steerQueueByThread[thread.id] ?? []).toHaveLength(0);
        // Resubmit the restored draft untouched.
        const retry = resolveComposerSubmitAction({ value: String(draft), isStreaming: false, hasAttachments: false });
        if (retry.type !== "submit") throw new Error("expected submit");
        flushSync(() => get().handleSubmit(retry.text, { planMode: retry.planMode, skills: retry.skills }));
        await wait(40);
        expect(turnBodies.map((b) => [b.message, b.planMode])).toEqual([
          ["Assess the change", true],
          ["Assess the change", true],
        ]);
      } finally {
        root.unmount();
      }
    });
  }

  // v3 H2: a pane that closed before the refusal still gets its draft back as `/plan …`, and the
  // optimistic turn is dropped (`onAnswer` does not depend on the pane).
  test("a plan refused after the pane closed restores '/plan …' and drops the optimistic turn", async () => {
    const thread = crewThread();
    let releaseTurn: (() => void) | null = null;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/api/threads/th-crew/turns") && init?.method === "POST") {
        turnBodies.push(JSON.parse(String(init.body)));
        await new Promise<void>((r) => (releaseTurn = r));
        return json({ code: "plan_needs_idle", error: "plan_needs_idle", message: "plan_needs_idle" }, 409);
      }
      return json({});
    }) as typeof fetch;
    const { get, root } = mount(thread, { thread, turns: [], blocks: [], latestSeq: 1, liveActive: false }, true);
    useComposerStore.getState().setDraft(thread.id, "/plan Assess the change");
    const action = resolveComposerSubmitAction({ value: "/plan Assess the change", isStreaming: false, hasAttachments: false });
    if (action.type !== "submit") throw new Error("expected submit");
    flushSync(() => get().handleSubmit(action.text, { planMode: action.planMode, skills: action.skills }));
    await wait(20);
    expect(Object.keys(useThreadStreamStore.getState().threads[thread.id]?.turnsById ?? {}).some((id) => id.startsWith("optimistic-"))).toBe(true);
    root.unmount();
    releaseTurn!();
    await wait(40);
    expect(useComposerStore.getState().draftsByThread[thread.id]).toBe("/plan Assess the change");
    expect(Object.keys(useThreadStreamStore.getState().threads[thread.id]?.turnsById ?? {}).some((id) => id.startsWith("optimistic-"))).toBe(false);
  });

  // Review v4 H2 + M12 in the pane, closed before the refusal: exact text and its quote come back.
  test("a closed pane's refused '/plan /plan.md …' comes back verbatim with its quote", async () => {
    const thread = crewThread();
    let releaseTurn: (() => void) | null = null;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/api/threads/th-crew/turns") && init?.method === "POST") {
        turnBodies.push(JSON.parse(String(init.body)));
        await new Promise<void>((r) => (releaseTurn = r));
        return json({ code: "plan_needs_idle", error: "plan_needs_idle", message: "plan_needs_idle" }, 409);
      }
      return json({});
    }) as typeof fetch;
    const { get, root } = mount(thread, { thread, turns: [], blocks: [], latestSeq: 1, liveActive: false }, true);
    const typed = "/plan /plan.md needs review";
    const quote = { turnId: "turn-q", messageKey: "assistant", senderName: "Crew", preview: "earlier" };
    useComposerStore.getState().setDraft(thread.id, typed);
    useComposerStore.getState().setReplyTo(thread.id, quote);
    const action = resolveComposerSubmitAction({ value: typed, isStreaming: false, hasAttachments: false });
    if (action.type !== "submit") throw new Error("expected submit");
    flushSync(() => get().handleSubmit(action.text, { planMode: action.planMode, skills: action.skills }));
    await wait(20);
    expect((turnBodies[0]!.replyTo as { turnId?: string } | undefined)?.turnId).toBe("turn-q");
    root.unmount();
    releaseTurn!();
    await wait(40);
    expect(useComposerStore.getState().draftsByThread[thread.id]).toBe(typed);
    expect(useComposerStore.getState().replyToByThread[thread.id]).toMatchObject({ turnId: "turn-q" });
    const retry = resolveComposerSubmitAction({ value: typed, isStreaming: false, hasAttachments: false });
    expect(retry.type === "submit" && retry.planMode).toBe(true);
  });
});
