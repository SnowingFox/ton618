import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type {
  ApprovalBlock,
  DiffBlock,
  ErrorBlock,
  PlanBlock,
  QuestionBlock,
  TaskBlock,
  TextBlock,
  ThinkingBlock,
  ToolCallBlock,
} from "../protocol/blocks";
import type { ThreadDetail } from "../protocol/targets";
import {
  evictRetainedThreads,
  getOrderedBlocks,
  getOrderedTurns,
  MAX_RETAINED_THREADS,
  getRunningThreadTasks,
  getThreadTasks,
  useThreadStreamStore,
} from "./thread-stream-store";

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

describe("useThreadStreamStore", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
  });

  it("hydrates persisted blocks sorted by seq and restores pending state", () => {
    const detail = makeBaseDetail({
      latestSeq: 12,
      thread: {
        ...makeBaseDetail().thread,
        status: "awaiting_approval",
      },
      turns: [
        {
          id: TURN_ID,
          threadId: THREAD_ID,
          userMessage: "Run tests",
          harness: "claude-code",
          modelKey: "claude-sonnet-4-6",
          routeId: "subscription:claude",
          status: "running",
          startedAt: "2026-12-09T10:00:01.000Z",
        },
      ],
      blocks: [
        {
          id: "blk_approval",
          turnId: TURN_ID,
          seq: 10,
          kind: "approval",
          approvalId: "apr_1",
          callId: "call_1",
          toolName: "Bash",
          reason: "Run test suite",
          input: { command: "bun test" },
          status: "pending",
        },
        {
          id: "blk_text",
          turnId: TURN_ID,
          seq: 3,
          kind: "text",
          content: "Running tests now.",
          streaming: false,
        },
      ],
    });

    useThreadStreamStore.getState().hydrate(THREAD_ID, detail);
    const state = useThreadStreamStore.getState().threads[THREAD_ID];

    assert.ok(state);
    assert.equal(state.lastAppliedSeq, 12);
    assert.equal(state.activeTurnId, TURN_ID);
    assert.equal(state.status, "awaiting_approval");
    assert.deepEqual(state.blockOrder, ["blk_text", "blk_approval"]);
    assert.ok(state.pendingApprovals.apr_1);
    assert.equal(getOrderedBlocks(state).length, 2);
    assert.equal(getOrderedTurns(state).length, 1);
  });

  it("enforces strict seq deduplication and idempotency", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
      harness: "claude-code",
      modelKey: "claude-sonnet-4-6",
      routeId: "subscription:claude",
      userMessage: "Hello",
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: "Hello",
    });

    const snapshotBeforeDup = useThreadStreamStore.getState().threads[THREAD_ID];

    // Replaying equal and older sequences must be ignored completely.
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: "Hello",
    });
    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: "SHOULD_NOT_APPLY",
    });

    const snapshotAfterDup = useThreadStreamStore.getState().threads[THREAD_ID];
    assert.equal(snapshotAfterDup, snapshotBeforeDup);

    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: " world!",
    });

    const finalState = useThreadStreamStore.getState().threads[THREAD_ID];
    assert.ok(finalState);
    assert.equal(finalState.lastAppliedSeq, 3);
    assert.equal(finalState.blockOrder.length, 1);
    const textBlock = finalState.blocksById[
      finalState.blockOrder[0]!
    ] as TextBlock;
    assert.equal(textBlock.content, "Hello world!");
  });

  it("coalesces thinking deltas, records thinking_done metadata, and splits text around tool calls", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "thinking_delta",
      turnId: TURN_ID,
      delta: "First check ",
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "thinking_delta",
      turnId: TURN_ID,
      delta: "the config.",
    });
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.500Z", {
      type: "thinking_done",
      turnId: TURN_ID,
      durationMs: 2500,
      title: "Inspecting configuration",
    });
    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:04.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: "Let me read package.json.",
    });
    store.applyEvent(THREAD_ID, 6, "2026-12-09T10:00:05.000Z", {
      type: "tool_call_started",
      turnId: TURN_ID,
      callId: "call_read_1",
      toolName: "Read",
      input: { file_path: "/tmp/repo/package.json" },
    });
    store.applyEvent(THREAD_ID, 7, "2026-12-09T10:00:06.000Z", {
      type: "tool_call_completed",
      turnId: TURN_ID,
      callId: "call_read_1",
      output: '{"name":"demo"}',
    });
    store.applyEvent(THREAD_ID, 8, "2026-12-09T10:00:07.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      delta: "Done reading.",
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID];
    assert.ok(state);
    const blocks = getOrderedBlocks(state);
    assert.equal(blocks.length, 4);

    const thinking = blocks[0] as ThinkingBlock;
    assert.equal(thinking.kind, "thinking");
    assert.equal(thinking.content, "First check the config.");
    assert.equal(thinking.streaming, false);
    assert.equal(thinking.durationMs, 2500);
    assert.equal(thinking.title, "Inspecting configuration");

    const firstText = blocks[1] as TextBlock;
    assert.equal(firstText.kind, "text");
    assert.equal(firstText.content, "Let me read package.json.");
    assert.equal(firstText.streaming, false);

    const tool = blocks[2] as ToolCallBlock;
    assert.equal(tool.kind, "tool_call");
    assert.equal(tool.category, "read");
    assert.equal(tool.status, "completed");
    assert.equal(tool.output, '{"name":"demo"}');

    const secondText = blocks[3] as TextBlock;
    assert.equal(secondText.kind, "text");
    assert.equal(secondText.content, "Done reading.");
    assert.equal(secondText.streaming, true);
  });

  it("patches tool calls across started, delta, and completed events", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "tool_call_started",
      turnId: TURN_ID,
      callId: "call_sh_1",
      toolName: "Bash",
      category: "shell",
      input: { command: "bun test" },
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "tool_call_delta",
      turnId: TURN_ID,
      callId: "call_sh_1",
      outputDelta: "Running 1/2\n",
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "tool_call_delta",
      turnId: TURN_ID,
      callId: "call_sh_1",
      outputDelta: "Running 2/2\n",
    });
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "tool_call_completed",
      turnId: TURN_ID,
      callId: "call_sh_1",
      status: "completed",
      diff: {
        path: "src/index.ts",
        status: "modified",
        additions: 3,
        deletions: 1,
        patch: "@@ -1 +1,3 @@",
      },
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID];
    assert.ok(state);
    const tool = getOrderedBlocks(state)[0] as ToolCallBlock;
    assert.equal(tool.status, "completed");
    assert.equal(tool.output, "Running 1/2\nRunning 2/2\n");
    assert.equal(tool.completedAt, "2026-12-09T10:00:03.000Z");
    assert.ok(tool.diff);
  });

  it("handles plan mode proposal, superseding, and decision lifecycle", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
      planMode: true,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "plan_proposed",
      turnId: TURN_ID,
      planId: "plan_v1",
      title: "Initial Plan",
      markdown: "1. Do A",
    });

    let state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "awaiting_plan");
    assert.equal(state.pendingPlan?.planId, "plan_v1");

    // Proposing a newer plan supersedes the earlier proposed plan.
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "plan_proposed",
      turnId: TURN_ID,
      planId: "plan_v2",
      title: "Revised Plan",
      markdown: "1. Do A\n2. Do B",
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const planV1 = state.blocksById[state.planBlockIdByPlanId.plan_v1!] as PlanBlock;
    assert.equal(planV1.status, "superseded");
    assert.equal(state.pendingPlan?.planId, "plan_v2");

    // Approving with edited markdown clears pendingPlan and updates block.
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "plan_decided",
      turnId: TURN_ID,
      planId: "plan_v2",
      status: "edited_and_approved",
      markdown: "1. Do A\n2. Do B\n3. Add tests",
      feedback: "Include unit tests",
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const planV2 = state.blocksById[state.planBlockIdByPlanId.plan_v2!] as PlanBlock;
    assert.equal(planV2.status, "edited_and_approved");
    assert.equal(planV2.markdown, "1. Do A\n2. Do B\n3. Add tests");
    assert.equal(planV2.feedback, "Include unit tests");
    assert.equal(state.pendingPlan, null);
    assert.equal(state.status, "running");
  });

  it("records a plan the agent carried on with as proceeding, without a review request", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "plan_proposed",
      turnId: TURN_ID,
      planId: "plan_crew",
      title: "Crew plan",
      markdown: "1. Do A",
      status: "proceeding",
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const plan = state.blocksById[state.planBlockIdByPlanId.plan_crew!] as PlanBlock;
    assert.equal(plan.status, "proceeding");
    assert.equal(state.pendingPlan, null);
    assert.notEqual(state.status, "awaiting_plan");
  });

  it("handles approval denial propagating to linked running tool call and question answers", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "tool_call_started",
      turnId: TURN_ID,
      callId: "call_rm",
      toolName: "Bash",
      input: { command: "rm -rf dist" },
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "approval_requested",
      turnId: TURN_ID,
      approvalId: "apr_rm",
      callId: "call_rm",
      toolName: "Bash",
      reason: "Destructive command",
      input: { command: "rm -rf dist" },
    });

    let state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "awaiting_approval");
    assert.ok(state.pendingApprovals.apr_rm);

    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "approval_resolved",
      turnId: TURN_ID,
      approvalId: "apr_rm",
      callId: "call_rm",
      status: "denied",
      decision: "deny",
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(Object.keys(state.pendingApprovals).length, 0);
    const approval = state.blocksById[
      state.approvalBlockIdByApprovalId.apr_rm!
    ] as ApprovalBlock;
    assert.equal(approval.status, "denied");
    const tool = state.blocksById[
      state.toolCallBlockIdByCallId.call_rm!
    ] as ToolCallBlock;
    assert.equal(tool.status, "denied");

    // Question flow
    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:04.000Z", {
      type: "question_requested",
      turnId: TURN_ID,
      questionId: "q_1",
      questions: [
        {
          id: "db",
          prompt: "Which database?",
          options: [{ label: "PostgreSQL" }, { label: "SQLite" }],
        },
      ],
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "awaiting_question");
    assert.ok(state.pendingQuestions.q_1);

    store.applyEvent(THREAD_ID, 6, "2026-12-09T10:00:05.000Z", {
      type: "question_answered",
      turnId: TURN_ID,
      questionId: "q_1",
      status: "answered",
      answers: { db: "PostgreSQL" },
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(Object.keys(state.pendingQuestions).length, 0);
    const qBlock = state.blocksById[
      state.questionBlockIdByQuestionId.q_1!
    ] as QuestionBlock;
    assert.equal(qBlock.status, "answered");
    assert.deepEqual(qBlock.answers, { db: "PostgreSQL" });
    assert.equal(state.status, "running");
  });

  it("handles diff_snapshot, turn_usage, turn_completed, turn_failed, and turn_cancelled", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: "turn_a",
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "diff_snapshot",
      turnId: "turn_a",
      files: [
        {
          path: "README.md",
          status: "modified",
          additions: 5,
          deletions: 2,
          patch: "+hello",
        },
      ],
      totalAdditions: 5,
      totalDeletions: 2,
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "turn_usage",
      turnId: "turn_a",
      inputTokens: 1200,
      outputTokens: 350,
      costUsd: 0.012,
    });
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "turn_completed",
      turnId: "turn_a",
    });

    let state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "idle");
    assert.equal(state.activeTurnId, null);
    assert.equal(state.lastUsage?.inputTokens, 1200);
    assert.equal(state.lastUsage?.outputTokens, 350);
    const diffBlock = getOrderedBlocks(state)[0] as DiffBlock;
    assert.equal(diffBlock.kind, "diff");
    assert.equal(diffBlock.totalAdditions, 5);

    // Failed turn adds ErrorBlock
    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:01:00.000Z", {
      type: "turn_started",
      turnId: "turn_b",
    });
    store.applyEvent(THREAD_ID, 6, "2026-12-09T10:01:02.000Z", {
      type: "turn_failed",
      turnId: "turn_b",
      code: "rate_limited",
      message: "Too many requests",
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "error");
    assert.equal(state.turnsById.turn_b?.status, "failed");
    const errBlock = getOrderedBlocks(state).at(-1) as ErrorBlock;
    assert.equal(errBlock.kind, "error");
    assert.equal(errBlock.code, "rate_limited");

    // Cancelled turn marks running tool calls cancelled and expires pending approvals
    store.applyEvent(THREAD_ID, 7, "2026-12-09T10:02:00.000Z", {
      type: "turn_started",
      turnId: "turn_c",
    });
    store.applyEvent(THREAD_ID, 8, "2026-12-09T10:02:01.000Z", {
      type: "tool_call_started",
      turnId: "turn_c",
      callId: "call_c",
      toolName: "Bash",
      input: { command: "sleep 60" },
    });
    store.applyEvent(THREAD_ID, 9, "2026-12-09T10:02:02.000Z", {
      type: "approval_requested",
      turnId: "turn_c",
      approvalId: "apr_c",
      callId: "call_c",
      toolName: "Bash",
      input: { command: "sleep 60" },
    });
    store.applyEvent(THREAD_ID, 10, "2026-12-09T10:02:03.000Z", {
      type: "turn_cancelled",
      turnId: "turn_c",
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.status, "idle");
    assert.equal(state.activeTurnId, null);
    assert.equal(state.turnsById.turn_c?.status, "cancelled");
    assert.equal(Object.keys(state.pendingApprovals).length, 0);
    const toolC = state.blocksById[
      state.toolCallBlockIdByCallId.call_c!
    ] as ToolCallBlock;
    assert.equal(toolC.status, "cancelled");
    const aprC = state.blocksById[
      state.approvalBlockIdByApprovalId.apr_c!
    ] as ApprovalBlock;
    assert.equal(aprC.status, "expired");
  });

  it("tracks wsStatus and processes WSServerMessage via applyServerMessage", () => {
    const store = useThreadStreamStore.getState();
    store.setWsStatus(THREAD_ID, "connected");
    store.applyServerMessage(THREAD_ID, {
      type: "event",
      threadId: THREAD_ID,
      seq: 1,
      ts: "2026-12-09T10:00:00.000Z",
      event: {
        type: "text_delta",
        turnId: TURN_ID,
        delta: "Streamed via WS",
      },
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.equal(state.wsStatus, "connected");
    assert.equal(state.lastAppliedSeq, 1);
    const block = getOrderedBlocks(state)[0] as TextBlock;
    assert.equal(block.content, "Streamed via WS");
  });

  it("tracks turn_steered, plan overview, and per-turn usage across live events and reload", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
      userMessage: "Refactor auth",
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "turn_steered",
      turnId: TURN_ID,
      text: "Keep JWT middleware backwards-compatible",
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "plan_proposed",
      turnId: TURN_ID,
      planId: "plan_auth",
      title: "Auth Refactor Plan",
      overview: "Split token verification into a stateless verifier while keeping legacy headers.",
      markdown: "# Auth Refactor Plan\n\n1. Extract verifier",
    });
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "turn_usage",
      turnId: TURN_ID,
      inputTokens: 4200,
      outputTokens: 1450,
    });
    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:08.000Z", {
      type: "turn_completed",
      turnId: TURN_ID,
      durationMs: 8000,
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const turn = state.turnsById[TURN_ID]!;
    assert.deepEqual(turn.steers, ["Keep JWT middleware backwards-compatible"]);
    const steerBlocks = state.blockOrder
      .map((id) => state.blocksById[id])
      .filter((b) => b?.kind === "steer");
    assert.equal(steerBlocks.length, 1);
    assert.equal(steerBlocks[0]?.seq, 2);
    assert.equal(turn.usage?.inputTokens, 4200);

    // Simulating switching to another thread and back: REST hydrate without
    // steer blocks (e.g. older server snapshot) must preserve chronological
    // steer blocks and their cached attachments in seq order.
    store.rememberSteerAttachments(THREAD_ID, [`${TURN_ID}:Keep JWT middleware backwards-compatible`], [
      { id: "img-1", kind: "image", name: "shot.png", dataUrl: "data:image/png;base64,AA==" },
    ]);
    store.hydrate(THREAD_ID, {
      thread: {
        id: THREAD_ID,
        targetId: "local",
        cwd: "/repo",
        title: "Refactor auth",
        harness: "claude-code",
        modelKey: "claude-opus-5-5",
        routeId: "magpie",
        effort: "high",
        status: "idle",
        lastActivityAt: "2026-12-09T10:00:08.000Z",
        createdAt: "2026-12-09T10:00:00.000Z",
        updatedAt: "2026-12-09T10:00:08.000Z",
      },
      turns: [turn],
      blocks: [
        {
          id: "tool-1",
          turnId: TURN_ID,
          seq: 1,
          kind: "tool_call",
          callId: "c1",
          toolName: "Read",
          category: "read",
          status: "completed",
          input: {},
          startedAt: "2026-12-09T10:00:00.000Z",
        },
        {
          id: "tool-2",
          turnId: TURN_ID,
          seq: 4,
          kind: "tool_call",
          callId: "c2",
          toolName: "Edit",
          category: "edit",
          status: "completed",
          input: {},
          startedAt: "2026-12-09T10:00:03.000Z",
        },
      ],
      latestSeq: 5,
    });
    const rehydrated = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const orderedKinds = rehydrated.blockOrder.map((id) => rehydrated.blocksById[id]?.kind);
    assert.deepEqual(orderedKinds, ["tool_call", "steer", "tool_call"]);
    const preservedSteer = rehydrated.blocksById[rehydrated.blockOrder[1]!]!;
    assert.equal(preservedSteer.kind, "steer");
    if (preservedSteer.kind === "steer") {
      assert.equal(preservedSteer.attachments?.length, 1);
      assert.equal(preservedSteer.attachments?.[0]?.name, "shot.png");
    }
    assert.equal(turn.usage?.outputTokens, 1450);
    assert.equal(turn.durationMs, 8000);

    const plan = state.blocksById[
      state.planBlockIdByPlanId.plan_auth!
    ] as PlanBlock;
    assert.equal(
      plan.overview,
      "Split token verification into a stateless verifier while keeping legacy headers.",
    );
  });

  it("handles task_started, task_updated (activity, output, steps), and task_completed cleanly", () => {
    const store = useThreadStreamStore.getState();

    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
      userMessage: "Audit the auth module",
    });

    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "task_started",
      turnId: TURN_ID,
      taskId: "sub_1",
      kind: "subagent",
      title: "Inspect auth middleware",
      role: "Explorer",
      model: "claude-sonnet-4-6",
      liveActivity: "Searching auth files",
    });

    let state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const blockId = "task-sub_1";
    assert.equal(state.taskBlockIdByTaskId.sub_1, blockId);
    assert.equal(getRunningThreadTasks(state).length, 1);

    // Update liveActivity, append output chunks, and append + patch steps
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "task_updated",
      turnId: TURN_ID,
      taskId: "sub_1",
      liveActivity: "Reading jwt.ts",
      outputDelta: "Found 2 middleware files\n",
      step: {
        id: "step_1",
        kind: "tool_call",
        toolName: "Grep",
        title: "verifyToken",
        status: "running",
      },
    });

    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "task_updated",
      turnId: TURN_ID,
      taskId: "sub_1",
      status: "waiting",
      outputDelta: "Verified HS256 fallback\n",
      steps: [
        {
          id: "step_1",
          kind: "tool_call",
          toolName: "Grep",
          title: "verifyToken",
          status: "completed",
        },
        {
          id: "step_2",
          kind: "tool_call",
          toolName: "Read",
          title: "jwt.ts",
          status: "completed",
        },
      ],
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    let taskBlock = state.blocksById[blockId] as TaskBlock;
    assert.equal(taskBlock.kind, "task");
    assert.equal(taskBlock.task.status, "waiting");
    assert.equal(taskBlock.task.liveActivity, "Reading jwt.ts");
    assert.equal(
      taskBlock.task.output,
      "Found 2 middleware files\nVerified HS256 fallback\n",
    );
    assert.equal(taskBlock.task.steps?.length, 2);
    assert.equal(taskBlock.task.steps?.[0]?.status, "completed");
    assert.equal(taskBlock.task.steps?.[1]?.title, "jwt.ts");
    assert.equal(getRunningThreadTasks(state).length, 1);

    // Complete task
    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:06.000Z", {
      type: "task_completed",
      turnId: TURN_ID,
      taskId: "sub_1",
      status: "completed",
      liveActivity: "Explored 2 files",
      exitCode: 0,
    });

    state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    taskBlock = state.blocksById[blockId] as TaskBlock;
    assert.equal(taskBlock.task.status, "completed");
    assert.equal(taskBlock.task.durationMs, 5000);
    assert.equal(taskBlock.task.exitCode, 0);
    assert.equal(taskBlock.task.liveActivity, "Explored 2 files");
    assert.equal(getThreadTasks(state).length, 1);
    assert.equal(getRunningThreadTasks(state).length, 0);
  });

  it("finalizes still-running tasks on turn_completed, turn_failed, and turn_cancelled", () => {
    const store = useThreadStreamStore.getState();

    // 1. turn_completed finalizes running task -> completed
    store.applyEvent("thr_term_1", 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: "turn_1",
      userMessage: "Run bg task",
    });
    store.applyEvent("thr_term_1", 2, "2026-12-09T10:00:01.000Z", {
      type: "task_started",
      turnId: "turn_1",
      taskId: "bg_1",
      kind: "shell",
      title: "Background loop",
    });
    store.applyEvent("thr_term_1", 3, "2026-12-09T10:00:05.000Z", {
      type: "turn_completed",
      turnId: "turn_1",
    });
    let st = useThreadStreamStore.getState().threads["thr_term_1"]!;
    assert.equal(getRunningThreadTasks(st).length, 0);
    assert.equal((st.blocksById["task-bg_1"] as TaskBlock).task.status, "completed");

    // 2. turn_cancelled finalizes running task -> stopped
    store.applyEvent("thr_term_2", 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: "turn_2",
      userMessage: "Cancel bg task",
    });
    store.applyEvent("thr_term_2", 2, "2026-12-09T10:00:01.000Z", {
      type: "task_started",
      turnId: "turn_2",
      taskId: "bg_2",
      kind: "subagent",
      title: "Explorer",
    });
    store.applyEvent("thr_term_2", 3, "2026-12-09T10:00:04.000Z", {
      type: "turn_cancelled",
      turnId: "turn_2",
    });
    st = useThreadStreamStore.getState().threads["thr_term_2"]!;
    assert.equal(getRunningThreadTasks(st).length, 0);
    assert.equal((st.blocksById["task-bg_2"] as TaskBlock).task.status, "stopped");
  });
});

describe("thread_rewound", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
  });

  it("drops the rewound turn, later turns and their blocks", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(THREAD_ID, makeBaseDetail());
    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:01.000Z", {
      type: "turn_started",
      turnId: "turn_a",
      userMessage: "first",
    } as never);
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:02.000Z", {
      type: "text_delta",
      turnId: "turn_a",
      blockId: "blk_a",
      delta: "answer a",
    } as never);
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:03.000Z", {
      type: "turn_started",
      turnId: "turn_b",
      userMessage: "second",
    } as never);
    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:04.000Z", {
      type: "text_delta",
      turnId: "turn_b",
      blockId: "blk_b",
      delta: "answer b",
    } as never);

    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:05.000Z", {
      type: "thread_rewound",
      turnId: "turn_b",
      removedTurnIds: ["turn_b"],
      filesRestored: false,
    });

    const state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    assert.deepEqual(
      getOrderedTurns(state).map((t) => t.id),
      ["turn_a"],
    );
    assert.ok(getOrderedBlocks(state).every((b) => b.turnId === "turn_a"));
    assert.equal(state.lastAppliedSeq, 5);
  });

  it("tracks turn_waiting on the turn and clears it on main-agent activity", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(THREAD_ID, makeBaseDetail());
    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "turn_waiting",
      turnId: TURN_ID,
      waitingOn: 2,
    });
    let turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.waitingOnTasks, 2);

    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "task_updated",
      turnId: TURN_ID,
      taskId: "task_1",
      liveActivity: "Read: a.go",
    });
    turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.waitingOnTasks, 2, "subagent activity keeps the waiting state");

    store.applyEvent(THREAD_ID, 4, "2026-12-09T10:00:03.000Z", {
      type: "text_delta",
      turnId: TURN_ID,
      blockId: "text-1",
      delta: "Back to work",
    });
    turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.waitingOnTasks, undefined);

    store.applyEvent(THREAD_ID, 5, "2026-12-09T10:00:04.000Z", {
      type: "turn_waiting",
      turnId: TURN_ID,
      waitingOn: 1,
    });
    store.applyEvent(THREAD_ID, 6, "2026-12-09T10:00:05.000Z", {
      type: "turn_waiting",
      turnId: TURN_ID,
      waitingOn: 0,
    });
    turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.waitingOnTasks, undefined);
    assert.equal(useThreadStreamStore.getState().threads[THREAD_ID]!.lastAppliedSeq, 6);
  });

  it("tracks turn_retrying on the turn and clears it once the model answers", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(THREAD_ID, makeBaseDetail());
    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "turn_started",
      turnId: TURN_ID,
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "turn_retrying",
      turnId: TURN_ID,
      attempt: 2,
      maxRetries: 10,
      errorStatus: 429,
      retryAfterMs: 30_000,
      message: "Rate limited by the model provider",
    });
    let turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.retrying?.attempt, 2);
    assert.equal(turn.retrying?.maxRetries, 10);
    assert.equal(turn.retrying?.errorStatus, 429);
    assert.equal(turn.retrying?.retryAt, "2026-12-09T10:00:31.000Z");

    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:40.000Z", {
      type: "thinking_delta",
      turnId: TURN_ID,
      blockId: "thinking-1",
      delta: "Picking up",
    });
    turn = useThreadStreamStore.getState().threads[THREAD_ID]!.turnsById[TURN_ID]!;
    assert.equal(turn.retrying, undefined);
  });

  it("merges task snapshot metadata (usage, agentId, prompt) from task events", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(THREAD_ID, makeBaseDetail());
    store.applyEvent(THREAD_ID, 1, "2026-12-09T10:00:00.000Z", {
      type: "task_started",
      turnId: TURN_ID,
      taskId: "call_ag",
      title: "Explore",
      task: { prompt: "Find it", subagentType: "Explore" },
    });
    store.applyEvent(THREAD_ID, 2, "2026-12-09T10:00:01.000Z", {
      type: "task_updated",
      turnId: TURN_ID,
      taskId: "call_ag",
      liveActivity: "Read: a.go",
      task: { agentId: "a77", usage: { inputTokens: 0, outputTokens: 0, totalTokens: 1000 } },
    });
    store.applyEvent(THREAD_ID, 3, "2026-12-09T10:00:02.000Z", {
      type: "task_completed",
      turnId: TURN_ID,
      taskId: "call_ag",
      status: "completed",
      task: { usage: { inputTokens: 0, outputTokens: 0, totalTokens: 5400 } },
    });
    const state = useThreadStreamStore.getState().threads[THREAD_ID]!;
    const block = state.blocksById["task-call_ag"] as TaskBlock;
    assert.equal(block.task.prompt, "Find it");
    assert.equal(block.task.subagentType, "Explore");
    assert.equal(block.task.agentId, "a77");
    assert.equal(block.task.usage?.totalTokens, 5400);
    assert.equal(block.task.status, "completed");
  });
});

describe("optimistic turns & merged steers", () => {
  it("replaces optimistic placeholder turn on turn_started and preserves attachments", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr-opt-test";
    store.addOptimisticTurn(tid, {
      id: "optimistic-1",
      threadId: tid,
      userMessage: "hello",
      attachments: [{ id: "img-1", kind: "image", name: "a.png", mimeType: "image/png" }],
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      status: "running",
      startedAt: "2026-12-10T10:00:00Z",
    });
    assert.deepEqual(useThreadStreamStore.getState().threads[tid]?.turnOrder, ["optimistic-1"]);

    store.applyEvent(tid, 1, "2026-12-10T10:00:01Z", {
      type: "turn_started",
      turnId: "turn-real-1",
      userMessage: "hello",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
    });
    const st = useThreadStreamStore.getState().threads[tid]!;
    assert.deepEqual(st.turnOrder, ["turn-real-1"]);
    assert.equal(st.turnsById["optimistic-1"], undefined);
    assert.equal(st.turnsById["turn-real-1"]?.attachments?.length, 1);
  });

  it("keeps mergedSteerIds on the steer block for turn_steered", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr-merge-steer";
    store.applyEvent(tid, 1, "2026-12-10T10:00:00Z", {
      type: "turn_started",
      turnId: "turn-1",
      userMessage: "go",
      harness: "claude-code",
    });
    store.applyEvent(tid, 2, "2026-12-10T10:00:02Z", {
      type: "turn_steered",
      turnId: "turn-1",
      steerId: "s2",
      mergedSteerIds: ["s1", "s2"],
      text: "one\n\ntwo",
      steerText: "one\n\ntwo",
    });
    const st = useThreadStreamStore.getState().threads[tid]!;
    const blk = st.blocksById["steer-s2"];
    assert.equal(blk?.kind, "steer");
    if (blk?.kind === "steer") {
      assert.deepEqual(blk.mergedSteerIds, ["s1", "s2"]);
    }
  });

  it("does not clobber a real live activeTurnId when adding/removing an optimistic turn", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr-opt-keep-live";
    store.applyEvent(tid, 1, "2026-12-11T10:00:00Z", {
      type: "turn_started",
      turnId: "turn-live",
      userMessage: "running",
      harness: "claude-code",
    });
    store.addOptimisticTurn(tid, {
      id: "optimistic-2",
      threadId: tid,
      userMessage: "steer text",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      status: "running",
      startedAt: "2026-12-11T10:00:05Z",
    });
    assert.equal(useThreadStreamStore.getState().threads[tid]?.activeTurnId, "turn-live");

    store.removeOptimisticTurn(tid, "optimistic-2", "turn-live");
    const st = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(st.activeTurnId, "turn-live");
    assert.equal(st.status, "running");
    assert.equal(st.turnsById["optimistic-2"], undefined);
  });

  it("a thread the server runs with no live stream events still shows running, then recovers (TON-138)", () => {
    // The turn runs on a draining old server after a hot reload: the client never saw
    // turn_started, only the detail (liveActive + activeTurnId) a hello-triggered refetch brings.
    const store = useThreadStreamStore.getState();
    const tid = "thr-draining";
    const base = makeBaseDetail({ thread: { ...makeBaseDetail().thread, id: tid } });
    store.hydrate(tid, base);
    assert.equal(useThreadStreamStore.getState().threads[tid]!.activeTurnId, null);

    const liveTurn = {
      id: "turn-on-peer",
      threadId: tid,
      userMessage: "[crew update] done",
      harness: "claude-code" as const,
      modelKey: "claude-opus-5-5",
      routeId: "",
      status: "running" as const,
      startedAt: "2026-12-15T03:40:03Z",
    };
    store.hydrate(tid, {
      ...base,
      thread: { ...base.thread, status: "idle" },
      turns: [liveTurn],
      latestSeq: 5,
      liveActive: true,
      activeTurnId: "turn-on-peer",
    });
    let st = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(st.activeTurnId, "turn-on-peer");
    assert.equal(st.status, "running");

    // The peer finishes: its turn_completed is relayed and the UI settles.
    store.applyEvent(tid, 6, "2026-12-15T03:46:52Z", {
      type: "turn_completed",
      turnId: "turn-on-peer",
      completedAt: "2026-12-15T03:46:52Z",
    });
    st = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(st.activeTurnId, null);
    assert.equal(st.turnsById["turn-on-peer"]?.status, "completed");
  });

  it("restores live turn status during hydrate when server confirms liveActive", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr-live-cancelled-db";
    store.hydrate(tid, {
      thread: {
        id: tid,
        workspaceId: "default",
        targetId: "local-target",
        cwd: "/tmp/repo",
        title: "Live thread",
        harness: "claude-code",
        modelKey: "claude-opus-5-5",
        routeId: "magpie",
        effort: "high",
        status: "running",
        lastActivityAt: "2026-12-11T10:00:00Z",
        createdAt: "2026-12-11T10:00:00Z",
        updatedAt: "2026-12-11T10:00:00Z",
      },
      turns: [
        {
          id: "turn-live-1",
          threadId: tid,
          userMessage: "go",
          harness: "claude-code",
          modelKey: "claude-opus-5-5",
          routeId: "magpie",
          status: "cancelled",
          startedAt: "2026-12-11T10:00:00Z",
          completedAt: "2026-12-11T10:05:00Z",
        },
      ],
      blocks: [],
      latestSeq: 10,
      liveActive: true,
      activeTurnId: "turn-live-1",
    });
    const st = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(st.activeTurnId, "turn-live-1");
    assert.equal(st.turnsById["turn-live-1"]?.status, "running");
    assert.equal(st.turnsById["turn-live-1"]?.completedAt, undefined);
  });

  it("applies batched WS events atomically and preserves unchanged turn/block references on re-hydrate", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr-batch-stable";
    store.applyEventsBatch(tid, [
      {
        seq: 1,
        ts: "2026-12-11T10:00:00Z",
        event: {
          type: "turn_started",
          turnId: "turn-1",
          userMessage: "hi",
          harness: "claude-code",
        },
      },
      {
        seq: 2,
        ts: "2026-12-11T10:00:01Z",
        event: {
          type: "text_delta",
          turnId: "turn-1",
          blockId: "txt-1",
          delta: "Hello ",
        },
      },
      {
        seq: 3,
        ts: "2026-12-11T10:00:02Z",
        event: {
          type: "text_delta",
          turnId: "turn-1",
          blockId: "txt-1",
          delta: "world",
        },
      },
      {
        seq: 4,
        ts: "2026-12-11T10:00:03Z",
        event: {
          type: "turn_completed",
          turnId: "turn-1",
        },
      },
    ]);

    const before = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(before.lastAppliedSeq, 4);
    const turnRef = before.turnsById["turn-1"]!;
    const blockRef = before.blocksById["txt-1"]!;
    assert.equal(blockRef.kind === "text" ? blockRef.content : "", "Hello world");

    // Re-hydrating with the same settled turn/block plus a new seq keeps existing object identities.
    store.hydrate(tid, {
      thread: {
        id: tid,
        workspaceId: "default",
        targetId: "local-target",
        cwd: "/tmp/repo",
        title: "Stable",
        harness: "claude-code",
        modelKey: "claude-opus-5-5",
        routeId: "default",
        effort: "high",
        status: "idle",
        lastActivityAt: "2026-12-11T10:00:03Z",
        createdAt: "2026-12-11T10:00:00Z",
        updatedAt: "2026-12-11T10:00:03Z",
      },
      turns: [{ ...turnRef }],
      blocks: [{ ...blockRef }],
      latestSeq: 5,
      liveActive: false,
    });
    const after = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(after.turnsById["turn-1"], turnRef);
    assert.equal(after.blocksById["txt-1"], blockRef);
  });

  it("prependHistory prepends older turns/blocks deduplicated without mutating active turn or pending gates", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr_history_prepend";

    // Hydrate tail window (turns 4..5 of 5) with an active turn and a pending approval.
    store.hydrate(tid, {
      thread: {
        id: tid,
        workspaceId: "default",
        targetId: "local-target",
        cwd: "/tmp/repo",
        title: "Paged",
        harness: "claude-code",
        modelKey: "claude-opus-4-6",
        routeId: "magpie",
        effort: "high",
        status: "awaiting_approval",
        lastActivityAt: "2026-12-12T10:05:00Z",
        createdAt: "2026-12-12T10:00:00Z",
        updatedAt: "2026-12-12T10:05:00Z",
      },
      turns: [
        {
          id: "turn-4",
          threadId: tid,
          turnIndex: 4,
          userMessage: "m4",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:04:00Z",
          completedAt: "2026-12-12T10:04:30Z",
        },
        {
          id: "turn-5",
          threadId: tid,
          turnIndex: 5,
          userMessage: "m5",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "running",
          startedAt: "2026-12-12T10:05:00Z",
        },
      ],
      blocks: [
        {
          id: "blk-4",
          turnId: "turn-4",
          seq: 40,
          kind: "text",
          content: "reply 4",
          streaming: false,
        },
        {
          id: "blk-app-5",
          turnId: "turn-5",
          seq: 50,
          kind: "approval",
          approvalId: "appr-5",
          toolName: "Bash",
          input: { command: "ls" },
          status: "pending",
        },
      ],
      liveActive: true,
      activeTurnId: "turn-5",
      latestSeq: 50,
      totalTurns: 5,
      hasMoreTurns: true,
      oldestTurnIndex: 4,
    });

    let state = useThreadStreamStore.getState().threads[tid]!;
    assert.equal(state.hasMoreTurns, true);
    assert.equal(state.oldestTurnIndex, 4);
    assert.equal(state.totalTurns, 5);
    assert.equal(state.activeTurnId, "turn-5");
    assert.ok(state.pendingApprovals["appr-5"]);

    // Prepend turns 2..3 (intentionally including duplicate turn-4 & blk-4 to verify dedup).
    store.prependHistory(tid, {
      turns: [
        {
          id: "turn-2",
          threadId: tid,
          turnIndex: 2,
          userMessage: "m2",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:02:00Z",
        },
        {
          id: "turn-3",
          threadId: tid,
          turnIndex: 3,
          userMessage: "m3",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:03:00Z",
        },
        {
          id: "turn-4",
          threadId: tid,
          turnIndex: 4,
          userMessage: "m4-dup",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:04:00Z",
        },
      ],
      blocks: [
        {
          id: "blk-3",
          turnId: "turn-3",
          seq: 30,
          kind: "text",
          content: "reply 3",
          streaming: true,
        },
        {
          id: "blk-2",
          turnId: "turn-2",
          seq: 20,
          kind: "text",
          content: "reply 2",
          streaming: false,
        },
        {
          id: "blk-4",
          turnId: "turn-4",
          seq: 40,
          kind: "text",
          content: "reply 4 dup",
          streaming: false,
        },
      ],
      totalTurns: 5,
      hasMoreTurns: true,
      oldestTurnIndex: 2,
    });

    state = useThreadStreamStore.getState().threads[tid]!;
    assert.deepEqual(state.turnOrder, ["turn-2", "turn-3", "turn-4", "turn-5"]);
    assert.deepEqual(state.blockOrder, ["blk-2", "blk-3", "blk-4", "blk-app-5"]);
    assert.equal(state.turnsById["turn-4"]!.userMessage, "m4");
    assert.equal(
      state.blocksById["blk-3"]!.kind === "text" && state.blocksById["blk-3"]!.streaming,
      false,
    );
    assert.equal(state.hasMoreTurns, true);
    assert.equal(state.oldestTurnIndex, 2);
    assert.equal(state.totalTurns, 5);
    assert.equal(state.activeTurnId, "turn-5");
    assert.equal(state.lastAppliedSeq, 50);
    assert.ok(state.pendingApprovals["appr-5"]);
  });

  it("hydrate preserves already-prepended older history turns on reconnect/refetch", () => {
    const store = useThreadStreamStore.getState();
    const tid = "thr_history_preserve";

    const baseThread = {
      id: tid,
      workspaceId: "default",
      targetId: "local-target",
      cwd: "/tmp/repo",
      title: "Preserved",
      harness: "claude-code" as const,
      modelKey: "claude-opus-4-6",
      routeId: "magpie",
      effort: "high" as const,
      status: "idle" as const,
      lastActivityAt: "2026-12-12T10:05:00Z",
      createdAt: "2026-12-12T10:00:00Z",
      updatedAt: "2026-12-12T10:05:00Z",
    };

    // Initial tail window: turns 4..5 of 5.
    store.hydrate(tid, {
      thread: baseThread,
      turns: [
        {
          id: "turn-4",
          threadId: tid,
          turnIndex: 4,
          userMessage: "m4",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:04:00Z",
        },
        {
          id: "turn-5",
          threadId: tid,
          turnIndex: 5,
          userMessage: "m5",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:05:00Z",
        },
      ],
      blocks: [
        { id: "blk-4", turnId: "turn-4", seq: 40, kind: "text", content: "r4", streaming: false },
        { id: "blk-5", turnId: "turn-5", seq: 50, kind: "text", content: "r5", streaming: false },
      ],
      liveActive: false,
      latestSeq: 50,
      totalTurns: 5,
      hasMoreTurns: true,
      oldestTurnIndex: 4,
    });

    // User scrolled up and loaded turns 1..3 (all remaining history).
    store.prependHistory(tid, {
      turns: [
        {
          id: "turn-1",
          threadId: tid,
          turnIndex: 1,
          userMessage: "m1",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:01:00Z",
        },
        {
          id: "turn-2",
          threadId: tid,
          turnIndex: 2,
          userMessage: "m2",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:02:00Z",
        },
        {
          id: "turn-3",
          threadId: tid,
          turnIndex: 3,
          userMessage: "m3",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:03:00Z",
        },
      ],
      blocks: [
        { id: "blk-1", turnId: "turn-1", seq: 10, kind: "text", content: "r1", streaming: false },
        { id: "blk-2", turnId: "turn-2", seq: 20, kind: "text", content: "r2", streaming: false },
        { id: "blk-3", turnId: "turn-3", seq: 30, kind: "text", content: "r3", streaming: false },
      ],
      totalTurns: 5,
      hasMoreTurns: false,
      oldestTurnIndex: 1,
    });

    // Background refetch / reconnect arrives with a newer tail window (turns 5..6 of 6).
    store.hydrate(tid, {
      thread: baseThread,
      turns: [
        {
          id: "turn-5",
          threadId: tid,
          turnIndex: 5,
          userMessage: "m5",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:05:00Z",
        },
        {
          id: "turn-6",
          threadId: tid,
          turnIndex: 6,
          userMessage: "m6",
          harness: "claude-code",
          modelKey: "claude-opus-4-6",
          routeId: "magpie",
          status: "completed",
          startedAt: "2026-12-12T10:06:00Z",
        },
      ],
      blocks: [
        { id: "blk-5", turnId: "turn-5", seq: 50, kind: "text", content: "r5", streaming: false },
        { id: "blk-6", turnId: "turn-6", seq: 60, kind: "text", content: "r6", streaming: false },
      ],
      liveActive: false,
      latestSeq: 60,
      totalTurns: 6,
      hasMoreTurns: true,
      oldestTurnIndex: 5,
    });

    const after = useThreadStreamStore.getState().threads[tid]!;
    assert.deepEqual(after.turnOrder, ["turn-1", "turn-2", "turn-3", "turn-4", "turn-5", "turn-6"]);
    assert.deepEqual(after.blockOrder, ["blk-1", "blk-2", "blk-3", "blk-4", "blk-5", "blk-6"]);
    assert.equal(after.oldestTurnIndex, 1);
    assert.equal(after.hasMoreTurns, false);
    assert.equal(after.totalTurns, 6);
    assert.equal(after.lastAppliedSeq, 60);
  });
});

describe("in-memory thread eviction", () => {
  beforeEach(() => {
    useThreadStreamStore.getState().reset();
  });

  const open = (id: string, status: "idle" | "running" = "idle") => {
    useThreadStreamStore.getState().setActiveThread(id);
    useThreadStreamStore.getState().hydrate(
      id,
      makeBaseDetail({
        thread: { ...makeBaseDetail().thread, id, status },
        turns:
          status === "running"
            ? [
                {
                  id: `${id}-turn`,
                  threadId: id,
                  userMessage: "go",
                  harness: "claude-code",
                  modelKey: "m",
                  routeId: "r",
                  status: "running",
                  startedAt: "2026-12-09T10:00:01.000Z",
                },
              ]
            : [],
        liveActive: status === "running",
        activeTurnId: status === "running" ? `${id}-turn` : undefined,
      }),
    );
  };

  it("keeps at most MAX_RETAINED_THREADS, dropping the least recently opened", () => {
    for (let i = 0; i < MAX_RETAINED_THREADS + 5; i += 1) open(`t${i}`);
    const ids = Object.keys(useThreadStreamStore.getState().threads);
    assert.equal(ids.length, MAX_RETAINED_THREADS);
    assert.ok(!ids.includes("t0"));
    assert.ok(!ids.includes("t4"));
    assert.ok(ids.includes("t5"));
    assert.ok(ids.includes(`t${MAX_RETAINED_THREADS + 4}`));
  });

  it("reopening a thread makes it recent again", () => {
    for (let i = 0; i < MAX_RETAINED_THREADS; i += 1) open(`t${i}`);
    useThreadStreamStore.getState().setActiveThread("t0");
    open("fresh");
    const ids = Object.keys(useThreadStreamStore.getState().threads);
    assert.ok(ids.includes("t0"));
    assert.ok(!ids.includes("t1"));
  });

  it("never evicts the active thread or one with a live turn", () => {
    open("live", "running");
    open("pinned");
    for (let i = 0; i < MAX_RETAINED_THREADS + 3; i += 1) {
      useThreadStreamStore.getState().hydrate(`bg${i}`, makeBaseDetail({ thread: { ...makeBaseDetail().thread, id: `bg${i}` } }));
    }
    const threads = useThreadStreamStore.getState().threads;
    assert.ok("live" in threads);
    assert.ok("pinned" in threads);
    assert.equal(useThreadStreamStore.getState().activeThreadId, "pinned");
    assert.equal(Object.keys(threads).length, MAX_RETAINED_THREADS);
  });

  it("evictRetainedThreads keeps everything when all candidates are busy", () => {
    open("a", "running");
    open("b", "running");
    open("c", "running");
    const { threads } = useThreadStreamStore.getState();
    const result = evictRetainedThreads(threads, ["a", "b", "c"], "c", 1);
    assert.deepEqual(Object.keys(result.threads).sort(), ["a", "b", "c"]);
  });
});
