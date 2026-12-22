import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { ToolCallBlock } from "../protocol/blocks";
import type { ThreadDetail } from "../protocol/targets";
import { getOrderedBlocks, useThreadStreamStore } from "./thread-stream-store";

const THREAD_ID = "thr_01";
const TURN_ID = "turn_01";

function makeBaseDetail(overrides: Partial<ThreadDetail> = {}): ThreadDetail {
  return {
    thread: {
      id: THREAD_ID,
      targetId: "tgt_local",
      cwd: "/tmp/repo",
      title: "Test Thread",
      harness: "claude-code",
      modelKey: "claude-sonnet-4-6",
      routeId: "subscription:claude",
      effort: "high",
      status: "idle",
      lastActivityAt: "2026-12-09T10:00:00.000Z",
      createdAt: "2026-12-09T10:00:00.000Z",
      updatedAt: "2026-12-09T10:00:00.000Z",
    },
    turns: [],
    blocks: [],
    latestSeq: 0,
    ...overrides,
  };
}

describe("a tool call the server stored while it still ran", () => {
  it("keeps streaming a tool call that the server stored before it had any input", () => {
    const store = useThreadStreamStore.getState();
    const stored = {
      id: "tool-call_sh_0",
      turnId: TURN_ID,
      kind: "tool_call",
      seq: 1,
      callId: "call_sh_0",
      toolName: "Bash",
      category: "shell",
      status: "running",
      createdAt: "2026-12-09T10:00:00.000Z",
      updatedAt: "2026-12-09T10:00:00.000Z",
    } as unknown as ToolCallBlock;
    store.hydrate(THREAD_ID, makeBaseDetail({ blocks: [stored], latestSeq: 1 }));
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "tool_call_delta",
      turnId: TURN_ID,
      callId: "call_sh_0",
      inputDelta: '{"command"',
    });
    const state = useThreadStreamStore.getState().threads[THREAD_ID];
    assert.ok(state);
    const tool = getOrderedBlocks(state)[0] as ToolCallBlock;
    assert.equal(tool.input._partialInput, '{"command"');
  });
});
