import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import type { RewindTurnResult } from "../protocol/fleet";
import type { ThreadDetail, TurnRecord } from "../protocol/targets";
import { useComposerStore } from "../stores/composer-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { rewindTurnMutationOptions, type RewindTurnVariables } from "./index";
import { applyRewindResult, rewoundDraftText } from "./rewind";

function turn(id: string, index: number, message: string): TurnRecord {
  return {
    id,
    threadId: "th1",
    turnIndex: index,
    userMessage: message,
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "",
    status: "completed",
    startedAt: "2026-12-15T10:00:00Z",
  } as TurnRecord;
}

function detail(turns: TurnRecord[]): ThreadDetail {
  return {
    thread: { id: "th1", title: "t", status: "idle" } as ThreadDetail["thread"],
    turns,
    blocks: [],
    latestSeq: 10,
  };
}

const RESULT: RewindTurnResult = {
  threadId: "th1",
  turnId: "turn-2",
  removedTurnIds: ["turn-2", "turn-3"],
  filesRestored: false,
  userMessage: "R2 fresh after rewind",
  attachments: [
    {
      id: "img-1",
      kind: "image",
      name: "shot.png",
      mimeType: "image/png",
      blobId: "blob-1",
      dataUrl: "/api/attachments/blob-1",
    },
  ],
};

describe("rewind puts the prompt back (TON-128)", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  it("restores the prompt and attachments even after the row that started it unmounted", async () => {
    useThreadStreamStore
      .getState()
      .hydrate("th1", detail([turn("turn-1", 1, "one"), turn("turn-2", 2, "two"), turn("turn-3", 3, "three")]));

    const queryClient = new QueryClient();
    let resolveRewind!: (r: RewindTurnResult) => void;
    let markStarted!: () => void;
    const started = new Promise<void>((resolve) => {
      markStarted = resolve;
    });
    const api = {
      rewindTurn: () =>
        new Promise<RewindTurnResult>((resolve) => {
          resolveRewind = resolve;
          markStarted();
        }),
    };
    let toasts = 0;
    let rowCallbackRan = false;
    // The message row: an observer created by useRewindTurn, subscribed while mounted.
    const observer = new MutationObserver<RewindTurnResult, Error, RewindTurnVariables>(
      queryClient,
      rewindTurnMutationOptions(api, queryClient, () => ({
        onRewound: () => {
          toasts += 1;
        },
      })),
    );
    const unsubscribe = observer.subscribe(() => undefined);
    const pending = observer.mutate(
      { threadId: "th1", turnId: "turn-2" },
      { onSuccess: () => (rowCallbackRan = true) },
    );
    await started;
    // The transcript is trimmed before the response lands (WS thread_rewound) and the row
    // unmounts: per-call callbacks are gone with it.
    unsubscribe();
    resolveRewind(RESULT);
    await pending;

    assert.equal(rowCallbackRan, false, "per-mutate callbacks never run after unmount");
    const composer = useComposerStore.getState();
    assert.equal(composer.draftsByThread.th1, "R2 fresh after rewind");
    assert.deepEqual(
      composer.attachmentsByThread.th1?.map((a) => a.id),
      ["img-1"],
    );
    assert.equal(toasts, 1, "the hook-level callback shows the Rewound toast");
    // The stream is trimmed in place, not cleared (TON-40).
    const stream = useThreadStreamStore.getState().threads.th1;
    assert.deepEqual(stream?.turnOrder, ["turn-1"]);
  });

  it("puts the prompt before an existing draft and never twice", () => {
    useComposerStore.getState().setDraft("th1", "half-typed follow-up");
    applyRewindResult("th1", RESULT);
    applyRewindResult("th1", RESULT);
    assert.equal(
      useComposerStore.getState().draftsByThread.th1,
      "R2 fresh after rewind\n\nhalf-typed follow-up",
    );
    assert.equal(useComposerStore.getState().attachmentsByThread.th1?.length, 1);
  });

  it("keeps /plan for a plan-mode message", () => {
    assert.equal(rewoundDraftText({ userMessage: "design it", planMode: true }), "/plan design it");
    assert.equal(rewoundDraftText({ userMessage: "/plan x", planMode: true }), "/plan x");
    assert.equal(rewoundDraftText({ userMessage: "do it" }), "do it");
  });

  it("puts an outcome command back as /outcomes new (TON-176)", () => {
    assert.equal(
      rewoundDraftText({ userMessage: "New outcome: cut CI time", intent: "outcome_new" }),
      "/outcomes new cut CI time",
    );
    // Without the marker the text is just text.
    assert.equal(rewoundDraftText({ userMessage: "New outcome: cut CI time" }), "New outcome: cut CI time");
    assert.equal(rewoundDraftText({ userMessage: "    if a:\n        b()", planMode: true }), "/plan\n    if a:\n        b()");
  });

  it("forgets queued steers sent into the removed turns (TON-129)", () => {
    const store = useThreadInteractionStore.getState();
    store.enqueueSteer("th1", {
      id: "kept",
      text: "about turn one",
      turnId: "turn-1",
      baseline: 0,
      status: "queued",
      steerId: "s-1",
      createdAt: Date.now(),
    });
    store.enqueueSteer("th1", {
      id: "gone",
      text: "delete the scratch branch",
      turnId: "turn-3",
      baseline: 0,
      status: "queued",
      steerId: "s-3",
      createdAt: Date.now(),
    });
    applyRewindResult("th1", RESULT);
    assert.deepEqual(
      useThreadInteractionStore.getState().steerQueueByThread.th1?.map((q) => q.id),
      ["kept"],
    );
  });
});
