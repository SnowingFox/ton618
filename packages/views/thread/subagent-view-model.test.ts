import { describe, expect, test } from "bun:test";
import type { BackgroundTask, ChatBlock, SubagentMessage, ThreadStreamState } from "@galaxia/core";
import {
  buildSubagentTimeline,
  collapseSubagentLineages,
  collectSubagentMessages,
  describePaneTab,
  findStepChildEntry,
  getPromptPreview,
  getHiddenTimelineCount,
  getLiveStepRunKey,
  getStepCallId,
  getSubagentChildren,
  getSubagentPaneActions,
  resolvePaneEntry,
} from "./subagent-view-model";
import type { ThreadTaskEntry } from "./transcript-model";

const task = (taskId: string, extra: Partial<BackgroundTask> = {}): BackgroundTask => ({
  taskId,
  kind: "subagent",
  title: `Task ${taskId}`,
  status: "running",
  startedAt: "2026-12-10T10:00:00.000Z",
  ...extra,
});

const entry = (taskId: string, extra: Partial<ThreadTaskEntry> = {}, t?: Partial<BackgroundTask>): ThreadTaskEntry => ({
  task: task(taskId, t),
  turnId: "t1",
  blockId: `task-${taskId}`,
  seq: 1,
  ...extra,
});

const toolStep = (id: string, at: string, extra: Record<string, unknown> = {}): ChatBlock =>
  ({
    kind: "tool_call",
    id,
    turnId: "t1",
    seq: 0,
    callId: id,
    toolName: "Read",
    category: "read",
    status: "completed",
    input: {},
    startedAt: at,
    ...extra,
  }) as ChatBlock;

const message = (id: string, ts: string | undefined, extra: Partial<SubagentMessage> = {}): SubagentMessage => ({
  id,
  direction: "to_subagent",
  kind: "send_message",
  text: `message ${id}`,
  ts,
  ...extra,
});

describe("buildSubagentTimeline", () => {
  test("interleaves messages between step runs in time order", () => {
    const steps = [
      toolStep("s1", "2026-12-10T10:00:01.000Z"),
      toolStep("s2", "2026-12-10T10:00:02.000Z"),
      toolStep("s3", "2026-12-10T10:00:05.000Z"),
    ];
    const items = buildSubagentTimeline(steps, [
      message("m1", "2026-12-10T10:00:03.000Z"),
      message("m2", undefined),
    ]);
    expect(items.map((i) => (i.kind === "steps" ? i.blocks.map((b) => b.id).join("+") : i.key))).toEqual([
      "s1+s2",
      "msg-m1",
      "s3",
      "msg-m2",
    ]);
  });

  test("drops prompt and result copies that have their own sections", () => {
    const items = buildSubagentTimeline([], [
      message("p", "2026-12-10T10:00:00.000Z", { kind: "prompt", text: "Do  the\\nthing" }),
      message("r", "2026-12-10T10:00:09.000Z", { kind: "result", direction: "from_subagent", text: "Done." }),
      message("n", "2026-12-10T10:00:04.000Z", { kind: "notification", direction: "from_subagent", text: "Progress" }),
    ], { prompt: "Do  the\\nthing", result: "Done." });
    expect(items.map((i) => i.key)).toEqual(["msg-n"]);
  });

  test("a launch step becomes its child's row", () => {
    const child = entry("toolu_child");
    const steps = [
      toolStep("s1", "2026-12-10T10:00:01.000Z"),
      toolStep("toolu_child", "2026-12-10T10:00:02.000Z", { toolName: "Agent", category: "subagent" }),
      toolStep("s3", "2026-12-10T10:00:03.000Z"),
    ];
    const items = buildSubagentTimeline(steps, [], {
      childForStep: (block) => {
        const callId = getStepCallId(block);
        return callId ? findStepChildEntry([child], callId) : undefined;
      },
    });
    expect(items.map((i) => i.kind)).toEqual(["steps", "child", "steps"]);
  });
});

describe("getPromptPreview", () => {
  test("keeps the first three lines", () => {
    expect(getPromptPreview("a\nb\nc\nd")).toEqual({ preview: "a\nb\nc", truncated: true });
    expect(getPromptPreview("a\nb")).toEqual({ preview: "a\nb", truncated: false });
  });

  test("caps very long single lines", () => {
    const { preview, truncated } = getPromptPreview("x".repeat(500));
    expect(truncated).toBe(true);
    expect(preview.endsWith("…")).toBe(true);
  });
});

describe("getSubagentPaneActions", () => {
  test("stop while running, resume when interrupted and resumable", () => {
    expect(getSubagentPaneActions(task("a"), { synthesized: false, running: true })).toEqual({
      canStop: true,
      canResume: false,
    });
    expect(
      getSubagentPaneActions(task("a", { status: "stopped", resumable: true }), {
        synthesized: false,
        running: false,
      }),
    ).toEqual({ canStop: false, canResume: true });
    expect(
      getSubagentPaneActions(task("a", { status: "error", interrupted: true, agentId: "ag1" }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(true);
    expect(
      getSubagentPaneActions(task("a", { status: "error", agentId: "ag1" }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(true);
    expect(
      getSubagentPaneActions(task("a", { status: "stopped", agentId: "ag1" }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(true);
    expect(
      getSubagentPaneActions(task("a", { status: "stopped", agentId: "ag1", harness: "codex" }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(false);
    expect(
      getSubagentPaneActions(task("a", { status: "error" }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(false);
    expect(
      getSubagentPaneActions(task("a", { status: "completed", resumable: true }), {
        synthesized: false,
        running: false,
      }).canResume,
    ).toBe(false);
    expect(getSubagentPaneActions(task("a"), { synthesized: true, running: true })).toEqual({
      canStop: false,
      canResume: false,
    });
  });
});

describe("pane tabs", () => {
  test("resolve tabs from older turns via aliases and keep the last known entry", () => {
    const older = entry("toolu_old", { turnId: "t0", aliases: ["native-1"] });
    const entries = [older, entry("toolu_new", { turnId: "t2" })];
    expect(resolvePaneEntry(entries, "toolu_old", new Map())?.entry).toBe(older);
    expect(resolvePaneEntry(entries, "native-1", new Map())?.entry).toBe(older);
    const cache = new Map([["gone", older]]);
    expect(resolvePaneEntry(entries, "gone", cache)).toEqual({ entry: older, stale: true });
    expect(resolvePaneEntry(entries, "missing", new Map())).toBeNull();
  });

  test("children are only explicit links", () => {
    const parent = entry("p");
    const child = entry("c", { parentBlockId: parent.blockId });
    const unrelated = entry("u");
    expect(getSubagentChildren([parent, child, unrelated], parent)).toEqual([child]);
  });

  test("tab tooltip carries type and model", () => {
    expect(describePaneTab("Fix harness", task("a", { subagentType: "general-purpose", model: "opus" }))).toBe(
      "Fix harness · general-purpose · opus",
    );
    expect(describePaneTab("Fix harness", task("a"))).toBe("Fix harness");
  });
});

describe("getHiddenTimelineCount", () => {
  const base = { running: false, watchedLive: false, expanded: false, itemCount: 6, hasResult: true };

  test("a settled log opened later folds all but the newest items", () => {
    expect(getHiddenTimelineCount(base)).toBe(4);
    expect(getHiddenTimelineCount({ ...base, itemCount: 3 })).toBe(0);
  });

  test("a log the reader watched live never folds when it finishes", () => {
    expect(getHiddenTimelineCount({ ...base, watchedLive: true })).toBe(0);
  });

  test("nothing folds while running, once expanded, or without a result", () => {
    expect(getHiddenTimelineCount({ ...base, running: true })).toBe(0);
    expect(getHiddenTimelineCount({ ...base, expanded: true })).toBe(0);
    expect(getHiddenTimelineCount({ ...base, hasResult: false })).toBe(0);
  });
});

describe("getLiveStepRunKey", () => {
  const steps = (key: string) => ({ kind: "steps" as const, key, blocks: [] });

  test("the trailing step run of a running subagent is the live one", () => {
    expect(getLiveStepRunKey([steps("steps-a"), steps("steps-b")], true)).toBe("steps-b");
  });

  test("none once a message follows the run, or after it settled", () => {
    const msg = { kind: "message" as const, key: "msg-1", message: message("m1", undefined) };
    expect(getLiveStepRunKey([steps("steps-a"), msg], true)).toBeUndefined();
    expect(getLiveStepRunKey([steps("steps-a")], false)).toBeUndefined();
  });
});

describe("collectSubagentMessages", () => {
  const sendCall = (
    callId: string,
    to: string,
    msgText: string,
    startedAt: string,
    output?: unknown,
  ): ChatBlock =>
    ({
      kind: "tool_call",
      id: `tool-${callId}`,
      turnId: "t2",
      seq: 10,
      callId,
      toolName: "SendMessage",
      category: "other",
      status: "completed",
      input: { to, message: msgText },
      output,
      startedAt,
    }) as ChatBlock;

  const streamOf = (blocks: ChatBlock[]): ThreadStreamState =>
    ({
      blockOrder: blocks.map((b) => b.id),
      blocksById: Object.fromEntries(blocks.map((b) => [b.id, b])),
    }) as unknown as ThreadStreamState;

  test("pulls SendMessage tool calls addressed to this subagent from any turn and deduplicates", () => {
    const sub = entry("toolu_W12", {}, {
      agentId: "a0a84725a9a5aa202",
      messages: [
        message("send-call_1", "2026-12-11T12:43:00.000Z", { text: "Already recorded on task" }),
      ],
    });
    const stream = streamOf([
      sendCall("call_1", "a0a84725a9a5aa202", "Already recorded on task", "2026-12-11T12:43:00.000Z"),
      sendCall("call_2", "a0a84725a9a5aa202", "Resume and commit in small steps", "2026-12-11T14:02:00.000Z"),
      sendCall("call_3", "a0a84725", "Short prefix follow-up", "2026-12-11T14:09:00.000Z"),
      sendCall("call_other", "afcdf174eb7193715", "For W14, not W12", "2026-12-11T14:03:00.000Z"),
      sendCall(
        "call_by_resumed",
        "W12",
        "Matched via resumedAgentId receipt",
        "2026-12-11T14:10:00.000Z",
        '{"success":true,"resumedAgentId":"a0a84725a9a5aa202"}',
      ),
    ]);

    const merged = collectSubagentMessages(sub, stream);
    expect(merged.map((m) => m.id)).toEqual([
      "send-call_1",
      "send-call_2",
      "send-call_3",
      "send-call_by_resumed",
    ]);
    expect(merged[1]?.text).toBe("Resume and commit in small steps");
    expect(merged[1]?.direction).toBe("to_subagent");
    expect(merged[1]?.ts).toBe("2026-12-11T14:02:00.000Z");
  });
});

describe("collapseSubagentLineages & resolvePaneEntry", () => {
  test("merges interrupted earlier run with active resumed run and always resolves to running state", () => {
    const run1 = entry(
      "toolu_W14",
      { turnId: "t1", seq: 10 },
      {
        title: "W14 GitHub App",
        agentId: "afcdf174eb7193715",
        prompt: "You are W14",
        status: "stopped",
        interrupted: true,
        resumable: true,
        output: "Didn't finish before the session ended",
        steps: [
          {
            id: "s1",
            kind: "tool_call",
            toolName: "Read",
            category: "read",
            status: "completed",
            startedAt: "2026-12-11T10:37:00.000Z",
          },
        ],
        usage: { inputTokens: 0, outputTokens: 0, totalTokens: 213_400 },
      },
    );
    const run2 = entry(
      "afcdf174eb7193715",
      { turnId: "t11", seq: 90 },
      {
        title: "W14 GitHub App",
        status: "running",
        liveActivity: "Seed fake app into smoke DB",
        startedAt: "2026-12-11T14:49:58.000Z",
        usage: { inputTokens: 0, outputTokens: 0, totalTokens: 411_500 },
      },
    );
    const other = entry("toolu_other", { turnId: "t1", seq: 12 }, { status: "completed" });

    // Uncollapsed resolvePaneEntry prefers exact taskId & newer run over older agentId match
    expect(resolvePaneEntry([run1, run2], "afcdf174eb7193715", new Map())?.entry).toBe(run2);

    const collapsed = collapseSubagentLineages([run1, other, run2]);
    expect(collapsed).toHaveLength(2);
    const mergedW14 = collapsed[0]!;
    expect(mergedW14.blockId).toBe("task-afcdf174eb7193715");
    expect(mergedW14.task.status).toBe("running");
    expect(mergedW14.task.interrupted).toBeUndefined();
    expect(mergedW14.task.prompt).toBe("You are W14");
    expect(mergedW14.task.agentId).toBe("afcdf174eb7193715");
    expect(mergedW14.task.usage?.totalTokens).toBe(411_500);
    expect(mergedW14.task.steps?.map((s) => s.id)).toEqual(["s1"]);
    expect(mergedW14.task.output).toBeUndefined();

    // Both the original card id and the resumed card id resolve to the same live lineage entry
    expect(resolvePaneEntry(collapsed, "toolu_W14", new Map())?.entry).toBe(mergedW14);
    expect(resolvePaneEntry(collapsed, "afcdf174eb7193715", new Map())?.entry).toBe(mergedW14);
  });
});
