import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { TurnRecord } from "../protocol/targets";
import {
  claimLocalSteerByText,
  convertLocalSendToSteer,
  localSendIdFor,
  parkLocalSendAsSteer,
  registerLocalSend,
  registerLocalSteer,
  releaseLocalSteer,
  resetLocalSends,
  confirmLocalSteer,
  sendAgeMs,
  settleParkedSend,
  settleUnconvertedSend,
  steerEnterKey,
} from "./local-send-registry";
import { useThreadStreamStore } from "./thread-stream-store";

function makeTurn(patch: Partial<TurnRecord> = {}): TurnRecord {
  return {
    id: "turn-1",
    threadId: "th-1",
    userMessage: "Hello",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "official",
    effort: "high",
    status: "running",
    startedAt: "2026-12-20T10:00:00.000Z",
    ...patch,
  };
}

describe("replaceOptimisticTurn race protection (TON-293)", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
  });

  it("never reverts a WS-completed turn to running or wipes usage/steers/completedAt/durationMs", () => {
    const store = useThreadStreamStore.getState();
    const tempId = "optimistic-1";
    store.addOptimisticTurn("th-1", makeTurn({ id: tempId, senderUserId: "u-1" }));

    // Fast WS events arrive and complete the turn BEFORE POST /turns resolves.
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-1",
      userMessage: "Hello",
      startedAt: "2026-12-20T10:00:00.100Z",
    });
    store.applyEvent("th-1", 2, "2026-12-20T10:00:00.500Z", {
      type: "turn_steered",
      turnId: "turn-1",
      text: "be concise",
      steerId: "st-1",
    });
    store.applyEvent("th-1", 3, "2026-12-20T10:00:01.000Z", {
      type: "turn_usage",
      turnId: "turn-1",
      inputTokens: 120,
      outputTokens: 45,
      costUsd: 0.01,
    });
    store.applyEvent("th-1", 4, "2026-12-20T10:00:02.100Z", {
      type: "turn_completed",
      turnId: "turn-1",
      completedAt: "2026-12-20T10:00:02.100Z",
      durationMs: 2000,
    });

    // Late POST /turns HTTP response arrives with status="running" and none of the WS fields.
    store.replaceOptimisticTurn(
      "th-1",
      tempId,
      makeTurn({
        id: "turn-1",
        turnIndex: 7,
        permissionMode: "bypassPermissions",
        senderUserId: "u-1",
        status: "running",
      }),
    );

    const state = useThreadStreamStore.getState().threads["th-1"]!;
    const turn = state.turnsById["turn-1"]!;
    assert.equal(turn.status, "completed");
    assert.equal(turn.completedAt, "2026-12-20T10:00:02.100Z");
    assert.equal(turn.durationMs, 2000);
    assert.equal(turn.usage?.inputTokens, 120);
    assert.equal(turn.usage?.outputTokens, 45);
    assert.deepEqual(turn.steers, ["be concise"]);
    // Non-terminal metadata from POST /turns is still merged in.
    assert.equal(turn.turnIndex, 7);
    assert.equal(turn.permissionMode, "bypassPermissions");
    assert.equal(turn.senderUserId, "u-1");
    // Thread is NOT stuck streaming.
    assert.equal(state.activeTurnId, null);
    assert.equal(state.status, "idle");
  });

  it("never reverts a WS-failed turn or wipes errorCode/errorMessage", () => {
    const store = useThreadStreamStore.getState();
    const tempId = "optimistic-fail";
    store.addOptimisticTurn("th-1", makeTurn({ id: tempId }));

    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-fail",
      userMessage: "Hello",
      startedAt: "2026-12-20T10:00:00.100Z",
    });
    store.applyEvent("th-1", 2, "2026-12-20T10:00:00.600Z", {
      type: "turn_failed",
      turnId: "turn-fail",
      code: "rate_limited",
      message: "Too many requests",
      completedAt: "2026-12-20T10:00:00.600Z",
    });

    store.replaceOptimisticTurn(
      "th-1",
      tempId,
      makeTurn({ id: "turn-fail", status: "running", turnIndex: 2 }),
    );

    const state = useThreadStreamStore.getState().threads["th-1"]!;
    const turn = state.turnsById["turn-fail"]!;
    assert.equal(turn.status, "failed");
    assert.equal(turn.errorCode, "rate_limited");
    assert.equal(turn.errorMessage, "Too many requests");
    assert.equal(turn.completedAt, "2026-12-20T10:00:00.600Z");
    assert.equal(turn.durationMs, 500);
    assert.equal(turn.turnIndex, 2);
    assert.equal(state.activeTurnId, null);
    assert.equal(state.status, "error");
  });

  it("never reverts a WS-cancelled turn to running", () => {
    const store = useThreadStreamStore.getState();
    const tempId = "optimistic-cancel";
    store.addOptimisticTurn("th-1", makeTurn({ id: tempId }));

    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-cancel",
      userMessage: "Hello",
    });
    store.applyEvent("th-1", 2, "2026-12-20T10:00:01.100Z", {
      type: "turn_cancelled",
      turnId: "turn-cancel",
      code: "server_restarted",
      message: "Server updated",
      completedAt: "2026-12-20T10:00:01.100Z",
    });

    store.replaceOptimisticTurn(
      "th-1",
      tempId,
      makeTurn({ id: "turn-cancel", status: "running" }),
    );

    const state = useThreadStreamStore.getState().threads["th-1"]!;
    const turn = state.turnsById["turn-cancel"]!;
    assert.equal(turn.status, "cancelled");
    assert.equal(turn.errorCode, "server_restarted");
    assert.equal(turn.completedAt, "2026-12-20T10:00:01.100Z");
    assert.equal(state.activeTurnId, null);
    assert.equal(state.status, "idle");
  });

  it("preserves live WS fields and awaiting_approval status when turn is still running", () => {
    const store = useThreadStreamStore.getState();
    const tempId = "optimistic-live";
    store.addOptimisticTurn("th-1", makeTurn({ id: tempId }));

    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-live",
      userMessage: "Run tests",
    });
    store.applyEvent("th-1", 2, "2026-12-20T10:00:00.200Z", {
      type: "sandbox_status",
      turnId: "turn-live",
      status: "starting",
      sandboxId: "sb-9",
    });
    store.applyEvent("th-1", 3, "2026-12-20T10:00:00.300Z", {
      type: "turn_waiting",
      turnId: "turn-live",
      waitingOn: 2,
    });
    store.applyEvent("th-1", 4, "2026-12-20T10:00:00.400Z", {
      type: "approval_requested",
      turnId: "turn-live",
      approvalId: "ap-1",
      toolName: "Bash",
      input: { command: "rm -rf /tmp/x" },
    });

    // POST /turns returns status="queued" (earlier snapshot than WS "running").
    store.replaceOptimisticTurn(
      "th-1",
      tempId,
      makeTurn({ id: "turn-live", status: "queued", turnIndex: 4 }),
    );

    const state = useThreadStreamStore.getState().threads["th-1"]!;
    const turn = state.turnsById["turn-live"]!;
    assert.equal(turn.status, "running");
    assert.equal(turn.turnIndex, 4);
    assert.equal(turn.sandboxStatus?.sandboxId, "sb-9");
    assert.equal(turn.waitingOnTasks, 2);
    assert.equal(state.activeTurnId, "turn-live");
    assert.equal(state.status, "awaiting_approval");
  });

  it("does not clobber a newer active turn when an earlier turn's POST /turns resolves late", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-1",
      userMessage: "First",
    });
    store.applyEvent("th-1", 2, "2026-12-20T10:00:01.000Z", {
      type: "turn_completed",
      turnId: "turn-1",
    });
    store.applyEvent("th-1", 3, "2026-12-20T10:00:02.000Z", {
      type: "turn_started",
      turnId: "turn-2",
      userMessage: "Second",
    });

    // Turn 1's POST /turns resolves after Turn 2 is already active.
    store.replaceOptimisticTurn(
      "th-1",
      "optimistic-a",
      makeTurn({ id: "turn-1", status: "running", turnIndex: 1 }),
    );

    const state = useThreadStreamStore.getState().threads["th-1"]!;
    assert.equal(state.turnsById["turn-1"]?.status, "completed");
    assert.equal(state.activeTurnId, "turn-2");
    assert.equal(state.status, "running");
    assert.deepEqual(state.turnOrder, ["turn-1", "turn-2"]);
  });

  it("handles normal fast HTTP response before WS turn_started and terminal HTTP responses", () => {
    const store = useThreadStreamStore.getState();
    const att = [{ id: "att-1", kind: "image" as const, name: "pic.png" }];
    store.addOptimisticTurn(
      "th-1",
      makeTurn({ id: "optimistic-fast", attachments: att, senderUserId: "u-9" }),
    );
    store.replaceOptimisticTurn(
      "th-1",
      "optimistic-fast",
      makeTurn({ id: "turn-fast", status: "running", attachments: [] }),
    );

    let state = useThreadStreamStore.getState().threads["th-1"]!;
    assert.equal(state.activeTurnId, "turn-fast");
    assert.equal(state.status, "running");
    assert.equal(state.turnsById["turn-fast"]?.senderUserId, "u-9");
    assert.deepEqual(state.turnsById["turn-fast"]?.attachments, att);
    assert.equal(state.turnsById["optimistic-fast"], undefined);

    // Direct terminal HTTP response does not leave thread streaming.
    store.addOptimisticTurn("th-2", makeTurn({ id: "optimistic-term", threadId: "th-2" }));
    store.replaceOptimisticTurn(
      "th-2",
      "optimistic-term",
      makeTurn({
        id: "turn-term",
        threadId: "th-2",
        status: "failed",
        errorCode: "quota_exceeded",
        errorMessage: "Out of credits",
      }),
    );
    state = useThreadStreamStore.getState().threads["th-2"]!;
    assert.equal(state.activeTurnId, null);
    assert.equal(state.status, "error");
    assert.equal(state.turnsById["turn-term"]?.status, "failed");
  });

  it("preserves replyTo on optimistic turns, turn_started, and turn_steered blocks (TON-316)", () => {
    const store = useThreadStreamStore.getState();
    const replyTo = {
      turnId: "turn-0",
      messageKey: "assistant",
      senderName: "aaa",
      preview: "TON-5 冒烟测试过了",
    };
    const steerReplyTo = {
      turnId: "turn-1",
      messageKey: "user",
      senderName: "You",
      preview: "cool",
    };

    store.addOptimisticTurn("th-r", makeTurn({ id: "optimistic-r", threadId: "th-r", replyTo }));
    assert.deepEqual(
      useThreadStreamStore.getState().threads["th-r"]?.turnsById["optimistic-r"]?.replyTo,
      replyTo,
    );

    store.applyEvent("th-r", 1, "2026-12-20T10:00:00.100Z", {
      type: "turn_started",
      turnId: "turn-r1",
      userMessage: "cool",
      replyTo,
    });
    store.applyEvent("th-r", 2, "2026-12-20T10:00:00.500Z", {
      type: "turn_steered",
      turnId: "turn-r1",
      steerId: "st-r1",
      text: "follow up",
      replyTo: steerReplyTo,
    });

    store.replaceOptimisticTurn(
      "th-r",
      "optimistic-r",
      makeTurn({ id: "turn-r1", threadId: "th-r", userMessage: "cool", status: "running" }),
    );

    const state = useThreadStreamStore.getState().threads["th-r"]!;
    assert.deepEqual(state.turnsById["turn-r1"]?.replyTo, replyTo);
    const steerBlk = state.blocksById["steer-st-r1"];
    assert.equal(steerBlk?.kind, "steer");
    if (steerBlk?.kind === "steer") {
      assert.deepEqual(steerBlk.replyTo, steerReplyTo);
    }
  });
});

describe("local send identity (TON-335 review M1/M1a/L2)", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
    resetLocalSends();
  });

  const detail = (turns: TurnRecord[], active = true) =>
    ({
      thread: { id: "th-1", status: active ? "running" : "idle" },
      turns,
      blocks: [],
      latestSeq: 0,
      totalTurns: turns.length,
      hasMoreTurns: false,
      oldestTurnIndex: 0,
      liveActive: active,
      activeTurnId: active ? turns.at(-1)?.id : undefined,
    }) as never;
  const turns = () => useThreadStreamStore.getState().threads["th-1"]!.turnsById;

  it("the HTTP confirmation maps the send; a refetch keeps it; nothing is stored on the turn", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a" }));
    store.replaceOptimisticTurn("th-1", "optimistic-a", makeTurn({ id: "turn-a" }));
    assert.equal(localSendIdFor("turn-a"), "optimistic-a");
    store.hydrate("th-1", detail([makeTurn({ id: "turn-a" })]));
    assert.equal(localSendIdFor("turn-a"), "optimistic-a");
    assert.equal(JSON.stringify(turns()["turn-a"]).includes("optimistic-a"), false);
  });

  it("turn_started for the one pending send keeps it; equal-text sends keep distinct ids", () => {
    const store = useThreadStreamStore.getState();
    // Chats stamp the sender on both sides (TON-335 v5: inferred matches need both stamps).
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "OK", senderUserId: "u-me" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "turn-a", userMessage: "OK", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.100Z" });
    store.replaceOptimisticTurn("th-1", "optimistic-a", makeTurn({ id: "turn-a", userMessage: "OK" }));
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-b", userMessage: "OK" }));
    store.replaceOptimisticTurn("th-1", "optimistic-b", makeTurn({ id: "turn-b", userMessage: "OK" }));
    assert.equal(localSendIdFor("turn-a"), "optimistic-a");
    assert.equal(localSendIdFor("turn-b"), "optimistic-b");
  });

  it("another turn starting while my send is pending never takes my send", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "Mine" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "turn-other", userMessage: "From another tab", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("turn-other"), undefined);
  });

  it("two pending sends: turn_started is ambiguous, so only the explicit HTTP pairs map", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "OK" }));
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-b", userMessage: "OK" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "turn-b", userMessage: "OK", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("turn-b"), undefined);
  });

  it("a detail that arrives first claims the one pending send", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "Hi", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.hydrate("th-1", detail([makeTurn({ id: "turn-a", userMessage: "Hi", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.200Z" })]));
    assert.equal(localSendIdFor("turn-a"), "optimistic-a");
  });

  it("detail-first: a teammate's equal-text turn never takes my send", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "OK", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.hydrate("th-1", detail([makeTurn({ id: "ana", userMessage: "OK", senderUserId: "u-ana", startedAt: "2026-12-20T10:00:00.200Z" })]));
    assert.equal(localSendIdFor("ana"), undefined);
  });

  it("detail-first: two matching real turns are ambiguous, and neither takes my send", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "OK", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.hydrate("th-1", detail([
      makeTurn({ id: "turn-b", userMessage: "OK", status: "completed", startedAt: "2026-12-20T10:00:00.100Z" }),
      makeTurn({ id: "turn-a", userMessage: "OK", startedAt: "2026-12-20T10:00:00.200Z" }),
    ]));
    assert.equal(localSendIdFor("turn-b"), undefined);
    assert.equal(localSendIdFor("turn-a"), undefined);
  });

  it("a turn_started without text or an attachment-only send never transfers", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "Mine" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "turn-x", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("turn-x"), undefined);
    resetLocalSends();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-b", userMessage: "" }));
    store.applyEvent("th-1", 2, "2026-12-20T10:00:00.200Z", { type: "turn_started", turnId: "turn-y", userMessage: "", startedAt: "2026-12-20T10:00:00.200Z" });
    assert.equal(localSendIdFor("turn-y"), undefined);
  });

  it("an unstamped or non-person turn never takes a stamped send", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "Continue", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "former", userMessage: "Continue", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("former"), undefined);
    resetLocalSends();
    store.reset();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-b", userMessage: "Continue", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.hydrate("th-1", detail([makeTurn({ id: "timer", userMessage: "Continue", senderUserId: "u-me", source: { kind: "timer" }, startedAt: "2026-12-20T10:00:00.200Z" })]));
    assert.equal(localSendIdFor("timer"), undefined);
    // My own stamped turn still keeps my row.
    resetLocalSends();
    store.reset();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-c", userMessage: "Continue", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "mine", userMessage: "Continue", senderUserId: "u-me", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("mine"), "optimistic-c");
  });

  it("history loaded from the server has no send identity", () => {
    useThreadStreamStore.getState().hydrate("th-1", detail([makeTurn({ id: "turn-old", status: "completed" })], false));
    assert.equal(localSendIdFor("turn-old"), undefined);
  });
});

describe("a send that becomes a steer keeps its submission time (TON-335 review v4 L3)", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
    resetLocalSends();
  });

  it("receipt-first: the steer's age counts from the original send, not the reply", () => {
    registerLocalSend("th-1", "optimistic-a", "Follow up.", "u-me", 1_000);
    const localId = convertLocalSendToSteer("th-1", "optimistic-a", "Follow up.", "st-1", 1_360);
    assert.equal(localId, "send:optimistic-a");
    assert.equal(sendAgeMs(steerEnterKey("st-1")!, 1_360), 360);
  });

  it("event-first: a placeholder replaced by another turn still matches its steer by text", () => {
    registerLocalSend("th-1", "optimistic-a", "Follow up.", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-a");
    claimLocalSteerByText("th-1", "st-1", "Follow up.", 1_040);
    assert.equal(sendAgeMs(steerEnterKey("st-1")!, 1_065), 65);
    // The later receipt for the same send keeps that time.
    convertLocalSendToSteer("th-1", "optimistic-a", "Follow up.", "st-1", 1_400);
    assert.equal(sendAgeMs(steerEnterKey("st-1")!, 1_400), 400);
  });

  it("two pending messages with the same text: an event-first steer takes neither", () => {
    registerLocalSend("th-1", "optimistic-a", "Same", "u-me", 1_000);
    registerLocalSteer("th-1", "local-b", "Same", 1_010);
    claimLocalSteerByText("th-1", "st-x", "Same", 1_020);
    assert.equal(sendAgeMs(steerEnterKey("st-x")!, 1_030), undefined);
  });
});

describe("TON-335 review v5: sender evidence, file-only time, failed sends", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
    resetLocalSends();
  });

  it("L2: two missing sender ids never match (no viewer id, unstamped turn)", () => {
    const store = useThreadStreamStore.getState();
    store.addOptimisticTurn("th-1", makeTurn({ id: "optimistic-a", userMessage: "Continue", startedAt: "2026-12-20T10:00:00.000Z" }));
    store.applyEvent("th-1", 1, "2026-12-20T10:00:00.100Z", { type: "turn_started", turnId: "former", userMessage: "Continue", startedAt: "2026-12-20T10:00:00.100Z" });
    assert.equal(localSendIdFor("former"), undefined);
  });

  it("L3: a file-only send keeps its submission time when another turn replaces its placeholder", () => {
    registerLocalSend("th-1", "optimistic-f", "", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-f");
    convertLocalSendToSteer("th-1", "optimistic-f", "", "st-file", 1_335);
    assert.equal(sendAgeMs(steerEnterKey("st-file")!, 1_375), 375);
  });

  it("L3: a steer whose submission time is unknown stays settled (no fresh window at receipt)", () => {
    convertLocalSendToSteer("th-1", "optimistic-unknown", "Hi", "st-unknown", 5_000);
    assert.ok((sendAgeMs(steerEnterKey("st-unknown")!, 5_000) ?? 0) >= 200);
  });

  it("L4: a failed send is no longer a steer candidate, so a same-text retry matches alone", () => {
    registerLocalSend("th-1", "optimistic-r", "Retry me", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-r");
    settleParkedSend("optimistic-r");
    registerLocalSteer("th-1", "retry-1", "Retry me", 1_270);
    claimLocalSteerByText("th-1", "st-retry", "Retry me", 1_300);
    assert.equal(sendAgeMs(steerEnterKey("st-retry")!, 1_330), 60);
  });

  it("L4: settling keeps a steer the send already became", () => {
    registerLocalSend("th-1", "optimistic-s", "Keep", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-s");
    claimLocalSteerByText("th-1", "st-keep", "Keep", 1_050);
    settleParkedSend("optimistic-s");
    assert.equal(sendAgeMs(steerEnterKey("st-keep")!, 1_100), 100);
  });
});

describe("TON-355: settling a send after the view is gone", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
    resetLocalSends();
  });

  it("settleUnconvertedSend releases a parked send the view never converted", () => {
    registerLocalSend("th-1", "optimistic-a", "Follow up.", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-a");
    settleUnconvertedSend("optimistic-a");
    registerLocalSteer("th-1", "retry-1", "Follow up.", 1_300);
    claimLocalSteerByText("th-1", "st-retry", "Follow up.", 1_320);
    assert.equal(sendAgeMs(steerEnterKey("st-retry")!, 1_340), 40);
  });

  it("settleUnconvertedSend leaves a send the 409 fallback already converted", () => {
    registerLocalSend("th-1", "optimistic-b", "Keep me.", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-b");
    const localId = convertLocalSendToSteer("th-1", "optimistic-b", "Keep me.");
    settleUnconvertedSend("optimistic-b");
    confirmLocalSteer(localId, "st-fallback");
    assert.equal(sendAgeMs(steerEnterKey("st-fallback")!, 1_060), 60);
  });
});

describe("TON-355 L5a: the 409 fallback identity settles in the steer hook", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
    resetLocalSends();
  });

  it("a failed fallback releases its candidate, so a same-text retry matches alone", () => {
    registerLocalSend("th-1", "optimistic-a", "Retry me", "u-me", 1_000);
    parkLocalSendAsSteer("optimistic-a");
    const localId = convertLocalSendToSteer("th-1", "optimistic-a", "Retry me");
    releaseLocalSteer(localId);
    registerLocalSteer("th-1", "retry-1", "Retry me", 2_200);
    claimLocalSteerByText("th-1", "st-retry", "Retry me", 2_230);
    assert.equal(sendAgeMs(steerEnterKey("st-retry")!, 2_260), 60);
    // An unrelated equal-text steer never takes the dead fallback.
    claimLocalSteerByText("th-1", "st-other", "Retry me", 2_300);
    assert.equal(sendAgeMs(steerEnterKey("st-other")!, 2_310), undefined);
  });

  it("releasing a steer that already has a server id keeps it", () => {
    registerLocalSteer("th-1", "local-1", "Kept", 1_000);
    confirmLocalSteer("local-1", "st-kept");
    releaseLocalSteer("local-1");
    assert.equal(sendAgeMs(steerEnterKey("st-kept")!, 1_050), 50);
  });
});
