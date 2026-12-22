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
  type ExecutionTarget,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { resolveComposerSubmitAction } from "../composer/composer-logic";
import { useThreadSend } from "./use-thread-send";

useHeadlessReactRoot();

// TON-349 review v3 H2 (full page): a `/plan` refused by the server (plan_needs_idle, or any
// other error) comes back to the main composer still marked `/plan`, so the untouched retry
// posts planMode=true again. Never steered, never queued as plain text.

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

const THREAD = {
  id: "th-main", code: "TH-1", title: "Main", targetId: "t", cwd: "/repo", harness: "claude-code",
  modelKey: "claude-sonnet-5-5", routeId: "official", effort: "high", status: "idle",
  lastActivityAt: "", createdAt: "", updatedAt: "",
} as Thread;
const DETAIL: ThreadDetail = { thread: THREAD, turns: [], blocks: [], latestSeq: 1, liveActive: false };

describe("full-page plan send retry (TON-349 H2)", () => {
  const storage = createMemoryStorage();
  const bodies: Array<Record<string, unknown>> = [];
  const steers: unknown[] = [];
  let nextError: { status: number; code: string } | null = null;

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
    useComposerStore.getState().setModel("claude-sonnet-5-5", "official");
    bodies.length = 0;
    steers.length = 0;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/threads/th-main/turns") && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        if (nextError) {
          const e = nextError;
          nextError = null;
          return json({ code: e.code, error: e.code, message: e.code }, e.status);
        }
        return json({ id: "turn-new", threadId: "th-main", userMessage: "x", harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: "" }, 201);
      }
      if (url.endsWith("/api/threads/th-main/steer")) {
        steers.push(init?.body);
        return json({ steerId: "s", turnId: "t", status: "queued" }, 202);
      }
      return json({});
    }) as typeof fetch;
  });
  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  for (const err of [
    { status: 409, code: "plan_needs_idle" },
    { status: 409, code: "turn_already_active" },
    { status: 400, code: "validation_error" },
  ]) {
    test(`after ${err.code}, the main composer keeps /plan and the retry plans again`, async () => {
      const queryClient = createDefaultQueryClient();
      queryClient.setQueryData(queryKeys.threads.detail("th-main"), DETAIL);
      let send: ReturnType<typeof useThreadSend> | null = null;
      function Harness(): null {
        send = useThreadSend({
          threadId: "th-main", detail: DETAIL, targets: [] as ExecutionTarget[], activeTurnId: null, chatRoomViewerId: undefined,
          questionRouting: { answerAsOther: false, submitText: () => false },
        });
        return null;
      }
      const root = mountHeadless(
        <CoreProvider platform={PLATFORM} storage={storage} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <Harness />
        </CoreProvider>,
      );
      try {
        nextError = err;
        useComposerStore.getState().setDraft("th-main", "/plan Assess the change");
        const first = resolveComposerSubmitAction({ value: "/plan Assess the change", isStreaming: false, hasAttachments: false });
        if (first.type !== "submit") throw new Error("expected submit");
        flushSync(() => send!.handleSend(first.text, { planMode: first.planMode, skills: first.skills }));
        await wait(1_200);
        const draft = useComposerStore.getState().draftsByThread["th-main"] ?? "";
        expect(draft).toBe("/plan Assess the change");
        expect(steers).toHaveLength(0);
        const retry = resolveComposerSubmitAction({ value: draft, isStreaming: false, hasAttachments: false });
        if (retry.type !== "submit") throw new Error("expected submit");
        flushSync(() => send!.handleSend(retry.text, { planMode: retry.planMode, skills: retry.skills }));
        await wait(40);
        expect(bodies.map((b) => [b.message, b.planMode])).toEqual([
          ["Assess the change", true],
          ["Assess the change", true],
        ]);
      } finally {
        root.unmount();
      }
    });
  }

  // Review v4 H2 + M12: the draft comes back exactly as typed (even "/plan /plan.md …"), with its
  // quoted message, and the retry is still a plan quoting the same message.
  for (const typed of ["/plan /plan.md needs review", "/plan /plan keep the literal", "/plan Assess the change"]) {
    test(`'${typed}' refused: restored verbatim with its quote; the retry is a plan with the same quote`, async () => {
      const queryClient = createDefaultQueryClient();
      queryClient.setQueryData(queryKeys.threads.detail("th-main"), DETAIL);
      let send: ReturnType<typeof useThreadSend> | null = null;
      function Harness(): null {
        send = useThreadSend({
          threadId: "th-main", detail: DETAIL, targets: [] as ExecutionTarget[], activeTurnId: null, chatRoomViewerId: undefined,
          questionRouting: { answerAsOther: false, submitText: () => false },
        });
        return null;
      }
      const root = mountHeadless(
        <CoreProvider platform={PLATFORM} storage={storage} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <Harness />
        </CoreProvider>,
      );
      const quote = { turnId: "turn-q", messageKey: "assistant", senderName: "Main", preview: "earlier answer" };
      try {
        nextError = { status: 409, code: "plan_needs_idle" };
        useComposerStore.getState().setDraft("th-main", typed);
        useComposerStore.getState().setReplyTo("th-main", quote);
        const first = resolveComposerSubmitAction({ value: typed, isStreaming: false, hasAttachments: false });
        if (first.type !== "submit") throw new Error("expected submit");
        flushSync(() => send!.handleSend(first.text, { planMode: first.planMode, skills: first.skills }));
        await wait(1_200);
        const draft = useComposerStore.getState().draftsByThread["th-main"] ?? "";
        expect(draft).toBe(typed);
        expect(useComposerStore.getState().replyToByThread["th-main"]).toMatchObject({ turnId: "turn-q" });
        const retry = resolveComposerSubmitAction({ value: draft, isStreaming: false, hasAttachments: false });
        if (retry.type !== "submit") throw new Error("expected submit");
        flushSync(() => send!.handleSend(retry.text, { planMode: retry.planMode, skills: retry.skills }));
        await wait(40);
        expect(bodies.map((b) => [b.message, b.planMode, (b.replyTo as { turnId?: string } | undefined)?.turnId])).toEqual([
          [first.text, true, "turn-q"],
          [first.text, true, "turn-q"],
        ]);
      } finally {
        root.unmount();
      }
    });
  }
});
