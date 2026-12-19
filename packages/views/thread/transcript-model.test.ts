import { describe, expect, test } from "bun:test";
import type {
  BackgroundTask,
  ChatBlock,
  TaskBlock,
  ThreadStreamState,
  ToolCallBlock,
} from "@galaxia/core";
import { createEmptyThreadStreamState } from "@galaxia/core";
import {
  collectThreadTasks,
  computeTurnLineStats,
  deriveLiveActivity,
  estimateTokensFromBlocks,
  extractNativeTaskIds,
  nativeTaskIdsOf,
  getShellOutputTail,
  getTaskExitCode,
  getTaskResultText,
  parseSubagentReport,
  findThreadTask,
  getSubagentDisplayName,
  isAsyncAgentLaunchCall,
  normalizeToolInput,
  findFinalTextIndex,
  getSubagentWaveBoundaryMs,
  partitionTurnBlocks,
  resolveShellExitCode,
  resolveTaskBlocks,
  splitTurnIntoSegments,
  getSettledTaskStatus,
  SHELL_STALE_AFTER_MS,
  tailLines,
  taskStepsToBlocks,
  computeSubagentStats,
  countSubagentDescendants,
  deriveSubagentLiveLine,
  describePeerToolCall,
  describeSubagentPaneStatus,
  findTaskByRef,
  formatWaitingLabel,
  hasActiveSubagentDescendant,
  isGenericLiveActivity,
  isMainAgentStreaming,
  resolveThreadTaskEntry,
  selectWaitingHint,
  shouldShowWaitingHint,
  SUBAGENT_IDLE_AFTER_MS,
  isPhantomSubagentTask,
  type ThreadTaskEntry,
} from "./transcript-model";
import {
  acknowledgeSteers,
  findUndeliveredSteers,
  mergeQueuedSteers,
  shouldAutoFlushLocalSteers,
  type QueuedSteer,
} from "./steer-queue";
import { summarizeActivity } from "./activity-tray";

function toolCall(
  callId: string,
  toolName: string,
  category: ToolCallBlock["category"],
  extra: Partial<ToolCallBlock> = {},
): ToolCallBlock {
  return {
    kind: "tool_call",
    id: `tool-${callId}`,
    turnId: "t1",
    seq: 1,
    callId,
    toolName,
    category,
    status: "completed",
    input: {},
    startedAt: "2026-12-10T10:00:00.000Z",
    ...extra,
  };
}

function taskBlock(
  taskId: string,
  task: Partial<BackgroundTask> & { callId?: string } = {},
  seq = 2,
): TaskBlock {
  return {
    kind: "task",
    id: `task-${taskId}`,
    turnId: "t1",
    seq,
    task: {
      taskId,
      kind: "subagent",
      title: "List files",
      status: "running",
      startedAt: "2026-12-10T10:00:00.000Z",
      ...task,
    } as BackgroundTask,
  };
}

describe("partitionTurnBlocks", () => {
  test("task block wins over the Agent tool call with the same call id", () => {
    const blocks: ChatBlock[] = [
      toolCall("call_1", "Agent", "subagent", { input: { description: "List files", prompt: "ls" } }),
      taskBlock("call_1"),
      toolCall("call_2", "Read", "read"),
    ];
    const result = partitionTurnBlocks(blocks);
    expect(result.subagentTasks.map((t) => t.task.taskId)).toEqual(["call_1"]);
    expect(result.blocks.map((b) => b.id)).toEqual(["tool-call_2"]);
    expect(result.subagentToolCalls.call_1?.callId).toBe("call_1");
  });

  test("matches on task.callId as well as taskId", () => {
    const blocks: ChatBlock[] = [
      toolCall("toolu_9", "Task", "subagent"),
      taskBlock("native-task-id", { callId: "toolu_9" }),
    ];
    const result = partitionTurnBlocks(blocks);
    expect(result.subagentTasks).toHaveLength(1);
    expect(result.blocks).toHaveLength(0);
  });

  test("background shell task stays in the step flow and hides its Bash call", () => {
    const blocks: ChatBlock[] = [
      toolCall("bash_1", "Bash", "shell", { input: { command: "sleep 20", run_in_background: true } }),
      taskBlock("bash_1", { kind: "shell", title: "sleep 20", command: "sleep 20" }),
    ];
    const result = partitionTurnBlocks(blocks);
    expect(result.subagentTasks).toHaveLength(0);
    expect(result.blocks.map((b) => b.kind)).toEqual(["task"]);
  });

  test("orphan Agent tool calls become synthesized subagent tasks", () => {
    const blocks: ChatBlock[] = [
      toolCall("call_a", "Agent", "subagent", {
        input: {
          _partialInput:
            '{"description":"Survey ports","subagent_type":"general-purpose","prompt":"look',
        },
        status: "completed",
        completedAt: "2026-12-10T10:00:12.000Z",
      }),
    ];
    const result = partitionTurnBlocks(blocks);
    expect(result.blocks).toHaveLength(0);
    const task = result.subagentTasks[0]?.task;
    expect(task?.title).toBe("Survey ports");
    expect(task?.role).toBe("general-purpose");
    expect(task?.status).toBe("completed");
    expect(task?.durationMs).toBe(12_000);
  });

  test("background-launched Agent calls hide launch metadata and the 1s tool duration", () => {
    const blocks: ChatBlock[] = [
      toolCall("call_bg", "Agent", "subagent", {
        input: { description: "Explore", run_in_background: true },
        output: "Async agent launched successfully. agentId: abc (internal ID)",
        status: "completed",
        completedAt: "2026-12-10T10:00:01.000Z",
      }),
    ];
    const task = partitionTurnBlocks(blocks).subagentTasks[0]?.task;
    expect(task?.output).toBeUndefined();
    expect(task?.durationMs).toBeUndefined();
    expect(task?.completedAt).toBeUndefined();
    expect(isAsyncAgentLaunchCall(blocks[0] as ToolCallBlock)).toBe(true);
  });
});

describe("thread task lookup", () => {
  function streamWith(blocks: ChatBlock[]): ThreadStreamState {
    const state = createEmptyThreadStreamState("th");
    for (const block of blocks) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    return state;
  }

  test("collects real and synthesized tasks once, in order", () => {
    const stream = streamWith([
      toolCall("call_1", "Agent", "subagent"),
      taskBlock("call_1", { title: "A" }),
      toolCall("call_2", "Agent", "subagent", { input: { description: "B" } }),
      taskBlock("sh", { kind: "shell", command: "sleep 1" }, 5),
    ]);
    const tasks = collectThreadTasks(stream);
    expect(tasks.map((t) => t.task.taskId)).toEqual(["call_1", "call_2", "sh"]);
    expect(tasks[0]?.toolCall?.callId).toBe("call_1");
    expect(findThreadTask(stream, "call_2")?.task.title).toBe("B");
    expect(findThreadTask(stream, "missing")).toBeNull();
  });

  test("activity summary splits subagents and shells and counts active ones", () => {
    const stream = streamWith([
      taskBlock("a", { status: "running" }),
      taskBlock("b", { status: "completed" }, 3),
      taskBlock("s", { kind: "shell", status: "running" }, 4),
      taskBlock("m", { kind: "monitor" as BackgroundTask["kind"], status: "waiting" }, 5),
    ]);
    const summary = summarizeActivity(collectThreadTasks(stream));
    expect(summary.activeSubagents).toBe(1);
    expect(summary.activeShells).toBe(2);
    expect(summary.subagents.map((e) => e.task.taskId)).toEqual(["a", "b"]);
  });
});

describe("taskStepsToBlocks", () => {
  test("adapts wire steps and stops shimmering once the task settled", () => {
    const task = {
      taskId: "x",
      kind: "subagent",
      title: "x",
      status: "completed",
      startedAt: "",
      steps: [
        { id: "s1", kind: "thinking", content: "hmm", streaming: true },
        { id: "s2", kind: "tool_call", toolName: "Bash", status: "running", input: { command: "ls" } },
        { id: "s3", kind: "text", content: "done" },
        { id: "s4", kind: "text", content: "   " },
      ],
    } as unknown as BackgroundTask;
    const blocks = taskStepsToBlocks(task, "t1");
    expect(blocks.map((b) => b.kind)).toEqual(["thinking", "tool_call", "text"]);
    const thinking = blocks[0];
    expect(thinking?.kind === "thinking" && thinking.streaming).toBe(false);
    const tool = blocks[1];
    expect(tool?.kind === "tool_call" && tool.status).toBe("completed");
    expect(tool?.kind === "tool_call" && tool.category).toBe("shell");
  });
});

describe("deriveLiveActivity", () => {
  test("running command wins and formats as a compact label", () => {
    const activity = deriveLiveActivity([
      toolCall("c", "Bash", "shell", { status: "running", input: { command: "cd /x && npm test" } }),
    ]);
    expect(activity).toEqual({
      kind: "tool",
      label: "Running npm test",
      startedAtMs: Date.parse("2026-12-10T10:00:00.000Z"),
    });
  });

  test("hidden while subagents run without main work or the final answer streams, but stays steady between main-agent steps", () => {
    expect(deriveLiveActivity([], { runningSubagents: 2 })).toBeUndefined();
    expect(
      deriveLiveActivity([toolCall("r1", "Read", "read", { status: "completed" })], {
        runningSubagents: 2,
      })?.kind,
    ).toBe("thinking");
    expect(
      deriveLiveActivity([
        { kind: "text", id: "x", turnId: "t1", seq: 1, content: "hi", streaming: true },
      ]),
    ).toBeUndefined();
  });

  test("pending approval reads as waiting", () => {
    expect(
      deriveLiveActivity([
        {
          kind: "approval",
          id: "a",
          turnId: "t1",
          seq: 1,
          approvalId: "a",
          toolName: "Bash",
          input: {},
          status: "pending",
        },
      ])?.label,
    ).toBe("Waiting for approval");
  });

  test("long thinking titles fall back to calm verbs", () => {
    const activity = deriveLiveActivity([
      {
        kind: "thinking",
        id: "th",
        turnId: "t1",
        seq: 1,
        content: "",
        title: "A very long sentence that is clearly not a short header for the line",
        streaming: true,
      },
    ]);
    expect(activity?.kind).toBe("thinking");
    expect(activity?.label).toBe("");
  });
});

describe("helpers", () => {
  test("tailLines keeps the last lines without ANSI noise", () => {
    expect(tailLines("a\nb\nc\nd\ne\nf\n", 3)).toBe("d\ne\nf");
    expect(tailLines("\u001b[32mok\u001b[0m\n")).toBe("ok");
    expect(tailLines(undefined)).toBe("");
  });

  test("estimates tokens from streamed content", () => {
    expect(
      estimateTokensFromBlocks([
        { kind: "text", id: "x", turnId: "t", seq: 1, content: "x".repeat(400) },
      ]),
    ).toBe(100);
  });

  test("generic subagent titles are never numbered", () => {
    expect(getSubagentDisplayName(taskBlock("a", { title: "Subagent" }).task, 1)).toBe(
      "Subagent",
    );
    expect(
      getSubagentDisplayName(taskBlock("a", { title: "Agent", subagentType: "Explore" }).task, 1),
    ).toBe("Explore");
    expect(getSubagentDisplayName(taskBlock("a", { title: "Count lines" }).task, 0)).toBe(
      "Count lines",
    );
  });

  test("normalizeToolInput parses complete partial input", () => {
    expect(normalizeToolInput({ _partialInput: '{"description":"x"}' })).toEqual({
      description: "x",
    });
  });
});

describe("steer queue", () => {
  const base: QueuedSteer = {
    id: "q1",
    text: "also check README",
    turnId: "t1",
    baseline: 0,
    steerId: "s1",
    status: "queued",
    createdAt: 0,
  };

  test("delivered when turn_steered lands", () => {
    const next = acknowledgeSteers([base], () => ["also check README"], 50);
    expect(next?.[0]?.acknowledgedAt).toBe(50);
    expect(next?.[0]?.status).toBe("delivered");
  });

  test("a receipt that says delivered leaves the queue right away", () => {
    const next = acknowledgeSteers([{ ...base, status: "delivered" }], () => [], 60);
    expect(next?.[0]?.acknowledgedAt).toBe(60);
  });

  test("stays queued until then, and respects earlier identical steers", () => {
    expect(acknowledgeSteers([base], () => [], 50)).toBeNull();
    expect(
      acknowledgeSteers([{ ...base, baseline: 1 }], () => ["also check README"], 50),
    ).toBeNull();
  });

  test("delivered immediately when steerId matches deliveredSteerIds even for repeated text", () => {
    const next = acknowledgeSteers(
      [{ ...base, baseline: 1, steerId: "s-repeat" }],
      () => ["also check README"],
      75,
      new Set(["s-repeat"]),
    );
    expect(next?.[0]?.acknowledgedAt).toBe(75);
    expect(next?.[0]?.status).toBe("delivered");
  });

  test("splitTurnIntoSegments places pre-steer work above steer bubble and post-steer work below it", () => {
    const preTool = toolCall("c1", "Read", "read", { seq: 2 });
    const steer: ChatBlock = {
      kind: "steer",
      id: "steer-s1",
      turnId: "t1",
      seq: 5,
      steerId: "s1",
      text: "不要大改，微调即可",
      createdAt: "2026-12-10T10:02:00.000Z",
    };
    const postTool = toolCall("c2", "Edit", "edit", { seq: 8, status: "running" });
    const finalText: ChatBlock = {
      kind: "text",
      id: "txt-1",
      turnId: "t1",
      seq: 9,
      content: "Done with small tweak.",
    };

    const part = partitionTurnBlocks([preTool, steer, postTool, finalText]);
    const segments = splitTurnIntoSegments(
      part,
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:05:00.000Z"),
    );

    expect(segments).toHaveLength(2);
    expect(segments[0]?.workBlocks.map((b) => b.id)).toEqual(["tool-c1"]);
    expect(segments[0]?.steerAfter?.text).toBe("不要大改，微调即可");
    expect(segments[0]?.durationMs).toBe(120_000);

    expect(segments[1]?.workBlocks.map((b) => b.id)).toEqual(["tool-c2"]);
    expect(segments[1]?.finalTextBlock?.content).toBe("Done with small tweak.");
    expect(segments[1]?.steerAfter).toBeUndefined();
    expect(segments[1]?.durationMs).toBe(180_000);
  });

  test("undelivered steers of an ended turn go back to the composer", () => {
    expect(findUndeliveredSteers([base], "t1")).toHaveLength(0);
    expect(findUndeliveredSteers([base], null, "t1")).toHaveLength(0);
    expect(findUndeliveredSteers([base], null).map((q) => q.id)).toEqual(["q1"]);
    expect(findUndeliveredSteers([{ ...base, status: "sending" }], null)).toHaveLength(0);
    expect(findUndeliveredSteers([{ ...base, acknowledgedAt: 1 }], null)).toHaveLength(0);
  });

  test("localOnly steers wait until streaming ends instead of polling mid-turn", () => {
    const local: QueuedSteer = { ...base, localOnly: true, steerId: undefined };
    expect(shouldAutoFlushLocalSteers([local], { ready: false, isStreaming: false })).toBe(false);
    expect(shouldAutoFlushLocalSteers([local], { ready: true, isStreaming: true })).toBe(false);
    expect(shouldAutoFlushLocalSteers([{ ...local, busy: true }], { ready: true, isStreaming: false })).toBe(false);
    expect(shouldAutoFlushLocalSteers([base], { ready: true, isStreaming: false })).toBe(false);
    expect(shouldAutoFlushLocalSteers([local], { ready: true, isStreaming: false })).toBe(true);
  });
});

describe("Claude Code native task records", () => {
  // Shape captured from a real claude-code run: every background job arrives
  // once keyed by its launching call id and once by its native SDK task id.
  function realRunBlocks(): ChatBlock[] {
    return [
      taskBlock("call_a", {
        callId: "call_a",
        title: "Sleep then list files",
        role: "general-purpose",
        status: "completed",
        output: "Async agent launched successfully.\nagentId: a40f4f97f56f4633d (internal ID)",
        summary: "Listed 3 files",
        steps: ([
          {
            id: "step-1",
            callId: "call_sub_bash",
            kind: "tool_call",
            toolName: "Bash",
            output: "Command running in background with ID: b2om12erm. Output is being written to: /tmp/x",
          },
          { id: "step-2", callId: "chatcmpl-tool-0a65", kind: "tool_call", toolName: "Bash", output: "total 24" },
        ] as unknown as BackgroundTask["steps"]),
      } as Partial<BackgroundTask>, 2),
      taskBlock("call_sh", {
        callId: "call_sh",
        kind: "shell",
        title: "Print done after a 20 second wait",
        command: "sleep 20 && echo done",
        status: "completed",
        output: "Command running in background with ID: b1duag6iw. Output is being written to: /tmp/b1duag6iw.output",
        summary: 'Background command "Print done after a 20 second wait" completed (exit code 0)',
      } as Partial<BackgroundTask>, 3),
      taskBlock("call_mon", {
        callId: "call_mon",
        kind: "monitor" as BackgroundTask["kind"],
        title: "output of the backgrounded sleep 20 && echo done command",
        status: "completed",
        output: "Monitor started (task b4mdt2bgq, expires in 3m unless the source ends first)",
      } as Partial<BackgroundTask>, 4),
      taskBlock("a40f4f97f56f4633d", { title: "Sleep then list files", status: "running" }, 5),
      taskBlock("b1duag6iw", { kind: "shell", title: "Print done after a 20 second wait" }, 6),
      taskBlock("b4mdt2bgq", { kind: "shell", title: "output of the backgrounded sleep 20 && echo done command" }, 7),
      taskBlock("b2om12erm", { kind: "shell", title: "Wait twelve seconds", status: "completed" }, 8),
      taskBlock("chatcmpl-tool-0a65", {
        callId: "chatcmpl-tool-0a65",
        kind: "shell",
        title: "Wait for the sleep, then list",
        status: "completed",
      } as Partial<BackgroundTask>, 9),
    ];
  }

  test("extracts native ids from launch results", () => {
    expect(extractNativeTaskIds("Async agent launched successfully.\nagentId: a774c3536c7458e19 (x)")).toEqual([
      "a774c3536c7458e19",
    ]);
    expect(extractNativeTaskIds("Command running in background with ID: b1duag6iw. Output")).toEqual(["b1duag6iw"]);
    expect(extractNativeTaskIds("Monitor started (task b4mdt2bgq, expires in 3m")).toEqual(["b4mdt2bgq"]);
    expect(extractNativeTaskIds("total 24")).toEqual([]);
  });

  test("memoizes native ids per holder and rescans only a changed output", () => {
    const holder = { output: "Async agent launched successfully.\nagentId: a774c3536c7458e19" };
    const first = nativeTaskIdsOf(holder);
    expect(first).toEqual(["a774c3536c7458e19"]);
    // Same object, same output: the cached array comes back
    expect(nativeTaskIdsOf(holder)).toBe(first);
    // An equal copy is a different holder and gets its own (equal) result
    expect(nativeTaskIdsOf({ ...holder })).toEqual(first);
    // A changed output on the same object is never served stale
    holder.output = "Command running in background with ID: b1duag6iw.";
    expect(nativeTaskIdsOf(holder)).toEqual(["b1duag6iw"]);
    expect(nativeTaskIdsOf({ output: [{ type: "text", text: "Monitor started (task b4mdt2bgq," }] })).toEqual([
      "b4mdt2bgq",
    ]);
    expect(nativeTaskIdsOf({})).toEqual([]);
  });

  test("memoized task resolution matches a fresh scan after block updates", () => {
    const blocks = realRunBlocks();
    const toState = (list: ChatBlock[]) => {
      const state = createEmptyThreadStreamState("th");
      for (const block of list) {
        state.blocksById[block.id] = block;
        state.blockOrder.push(block.id);
      }
      return state;
    };
    const fresh = () => structuredClone(blocks);
    // Warm the caches with the original objects, then compare against never-seen clones
    const warm = collectThreadTasks(toState(blocks));
    expect(collectThreadTasks(toState(blocks))).toEqual(warm);
    expect(collectThreadTasks(toState(fresh()))).toEqual(warm);
    expect(resolveTaskBlocks(blocks)).toEqual(resolveTaskBlocks(fresh()));

    // Replace one block immutably (as the store does) with a new launch result
    const updated = blocks.map((block) =>
      block.kind === "task" && block.task.taskId === "call_sh"
        ? { ...block, task: { ...block.task, output: "Command running in background with ID: b2om12erm." } }
        : block,
    );
    const afterUpdate = resolveTaskBlocks(updated);
    expect(afterUpdate).toEqual(resolveTaskBlocks(structuredClone(updated)));
    expect(afterUpdate.shadowOf.get("task-b1duag6iw")).not.toBe("task-call_sh");
    expect(collectThreadTasks(toState(updated))).toEqual(collectThreadTasks(toState(structuredClone(updated))));
  });

  test("drops native duplicates and jobs started inside subagents", () => {
    const blocks = realRunBlocks();
    const resolution = resolveTaskBlocks(blocks);
    expect(resolution.shadowOf.get("task-a40f4f97f56f4633d")).toBe("task-call_a");
    expect(resolution.shadowOf.get("task-b1duag6iw")).toBe("task-call_sh");
    expect(resolution.shadowOf.get("task-b4mdt2bgq")).toBe("task-call_mon");
    expect(resolution.nestedIn.get("task-b2om12erm")).toBe("task-call_a");
    expect(resolution.nestedIn.get("task-chatcmpl-tool-0a65")).toBe("task-call_a");

    const result = partitionTurnBlocks(blocks);
    expect(result.subagentTasks.map((t) => t.task.taskId)).toEqual(["call_a"]);
    expect(
      result.blocks.filter((b) => b.kind === "task").map((b) => (b as TaskBlock).task.taskId),
    ).toEqual(["call_sh", "call_mon"]);

    const state = createEmptyThreadStreamState("th");
    for (const block of blocks) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    const entries = collectThreadTasks(state);
    expect(entries.map((e) => e.task.taskId)).toEqual([
      "call_a",
      "call_sh",
      "call_mon",
      "b2om12erm",
      "chatcmpl-tool-0a65",
    ]);
    expect(entries.find((e) => e.task.taskId === "b2om12erm")?.parentBlockId).toBe("task-call_a");
    // No stale "running" duplicates left for the Working / Shell pills
    expect(entries.filter((e) => e.task.status === "running")).toHaveLength(0);
  });

  test("joins by title before the launch result lands", () => {
    const blocks: ChatBlock[] = [
      taskBlock("call_b", { callId: "call_b", title: "Count README lines" } as Partial<BackgroundTask>, 2),
      taskBlock("a774c3536c7458e19", { title: "Count README lines" }, 3),
    ];
    expect(resolveTaskBlocks(blocks).shadowOf.get("task-a774c3536c7458e19")).toBe("task-call_b");
    expect(partitionTurnBlocks(blocks).subagentTasks).toHaveLength(1);
  });

  test("live store records without a callId field still join", () => {
    // The stream store builds tasks from events and drops `callId`; a
    // call-keyed task then has the call id as its task id.
    const blocks: ChatBlock[] = [
      taskBlock("call_cursor_3e85b2e026eb7a4f1d294d34_0_2", {
        kind: "shell",
        title: "Print 15 numbered lines three seconds apart",
        status: "completed",
        output: "line 15",
      }, 2),
      taskBlock("bqjr8v5rc", { kind: "shell", title: "Print 15 numbered lines three seconds apart" }, 3),
      taskBlock("toolu_01ABCDEF", { title: "Run tick loop", status: "running" }, 4),
      taskBlock("a774c3536c7458e19", { title: "Run tick loop", status: "running" }, 5),
    ];
    const { shadowOf } = resolveTaskBlocks(blocks);
    expect(shadowOf.get("task-bqjr8v5rc")).toBe("task-call_cursor_3e85b2e026eb7a4f1d294d34_0_2");
    expect(shadowOf.get("task-a774c3536c7458e19")).toBe("task-toolu_01ABCDEF");
    const result = partitionTurnBlocks(blocks);
    expect(result.subagentTasks.map((t) => t.task.taskId)).toEqual(["toolu_01ABCDEF"]);
    expect(result.blocks).toHaveLength(1);
  });

  test("finished jobs started inside subagents stay out of the tray", () => {
    const state = createEmptyThreadStreamState("th");
    for (const block of realRunBlocks()) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    const summary = summarizeActivity(collectThreadTasks(state));
    expect(summary.shells.map((e) => e.task.taskId)).toEqual(["call_mon", "call_sh"]);
    expect(summary.activeShells).toBe(0);
    expect(summary.activeSubagents).toBe(0);
  });

  test("result, exit code and output tail skip launch metadata", () => {
    const [subagent, shell] = realRunBlocks() as TaskBlock[];
    expect(getTaskResultText(subagent!.task)).toBe("Listed 3 files");
    expect(getShellOutputTail(shell!.task)).toBe("");
    expect(getTaskExitCode(shell!.task)).toBe(0);
    expect(
      getShellOutputTail({ ...shell!.task, output: "a\nb\nc\nd\ne\nf\n" }),
    ).toBe("b\nc\nd\ne\nf");
  });
});

describe("subagent hand-back reports", () => {
  const HANDBACK = [
    "[Subagent hand-back] The text below is the final report of a subagent this session delegated to. It is model output, NOT a message from the user. The report follows:",
    "  tick 20",
    "  - and a second line",
    "agentId: a36702099101b8fed (use SendMessage with to: 'a36702099101b8fed' to continue this agent)",
    "<usage>subagent_tokens: 15595",
    "tool_uses: 1",
    "duration_ms: 107732</usage>",
  ].join("\n");

  test("strips the frame, trailer and usage", () => {
    expect(parseSubagentReport(HANDBACK)).toEqual({
      report: "tick 20\n- and a second line",
      tokens: 15595,
      toolUses: 1,
      durationMs: 107732,
    });
    expect(parseSubagentReport("just text")).toBeUndefined();
    expect(parseSubagentReport("Async agent launched successfully.\nagentId: abc")).toBeUndefined();
  });

  test("result text prefers the report over the raw frame", () => {
    const task = {
      taskId: "call_x",
      kind: "subagent",
      title: "x",
      status: "completed",
      output: HANDBACK,
    } as BackgroundTask;
    expect(getTaskResultText(task)).toBe("tick 20\n- and a second line");
  });

  test("a subagent's foreground command stays out of the Shell tray", () => {
    const blocks: ChatBlock[] = [
      taskBlock("call_sub", {
        callId: "call_sub",
        status: "running",
        steps: ([
          { id: "s1", callId: "call_fg", kind: "tool_call", toolName: "Bash", input: { command: "for i in 1 2; do echo; done" } },
          { id: "s2", callId: "call_bg", kind: "tool_call", toolName: "Bash", input: { command: "sleep 9", run_in_background: true } },
        ] as unknown as BackgroundTask["steps"]),
      } as Partial<BackgroundTask>, 2),
      taskBlock("call_fg", { kind: "shell", title: "loop", status: "running" }, 3),
      taskBlock("call_bg", { kind: "shell", title: "sleep", status: "running" }, 4),
    ];
    const state = createEmptyThreadStreamState("th");
    for (const block of blocks) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    const summary = summarizeActivity(collectThreadTasks(state));
    expect(summary.shells.map((e) => e.task.taskId)).toEqual(["call_bg"]);
    expect(summary.activeSubagents).toBe(1);
  });
});

describe("stale running tasks", () => {
  const now = Date.parse("2026-12-10T12:00:00.000Z");
  const running = { taskId: "t", kind: "subagent", title: "x", status: "running" } as BackgroundTask;
  const shell = { ...running, kind: "shell" } as BackgroundTask;

  test("subagents settle once their turn has ended", () => {
    expect(getSettledTaskStatus(running, now, { turnActive: true, turnStatus: "running", nowMs: now })).toBe("running");
    expect(getSettledTaskStatus(running, now, { turnActive: false, turnStatus: "completed", nowMs: now })).toBe("completed");
    expect(getSettledTaskStatus(running, now, { turnActive: false, turnStatus: "cancelled", nowMs: now })).toBe("stopped");
  });

  test("background shells outlive the turn only while they report recently", () => {
    const ctx = { turnActive: false, turnStatus: "completed", nowMs: now };
    expect(getSettledTaskStatus(shell, now - 60_000, ctx)).toBe("running");
    expect(getSettledTaskStatus(shell, now - SHELL_STALE_AFTER_MS - 1, ctx)).toBe("completed");
  });

  test("the tray and the transcript drop stale running work", () => {
    const state = createEmptyThreadStreamState("th");
    state.turnsById.t1 = { id: "t1", status: "completed" } as ThreadStreamState["turnsById"][string];
    state.turnOrder.push("t1");
    const stale = taskBlock("toolu_stale", { status: "running" }, 2);
    stale.updatedAt = "2026-12-10T10:00:00.000Z";
    state.blocksById[stale.id] = stale;
    state.blockOrder.push(stale.id);
    const entries = collectThreadTasks(state, now);
    expect(entries[0]?.task.status).toBe("completed");
    expect(summarizeActivity(entries).activeSubagents).toBe(0);
    const partition = partitionTurnBlocks([stale], { turnActive: false, turnStatus: "completed", nowMs: now });
    expect(partition.subagentTasks[0]?.task.status).toBe("completed");
  });
});

describe("turn line stats", () => {
  test("sums edit/write tool calls from inputs and diffs", () => {
    const blocks: ChatBlock[] = [
      toolCall("e1", "Edit", "edit", { input: { old_string: "a\nb", new_string: "a\nb\nc" } }),
      toolCall("e2", "Write", "edit", { input: { content: "x\ny\nz\n" } }),
      toolCall("e3", "MultiEdit", "edit", {
        input: { edits: [{ old_string: "q", new_string: "r\ns" }] },
      }),
      toolCall("e4", "Edit", "edit", {
        diff: [{ path: "f", status: "modified", additions: 10, deletions: 4, patch: "" }],
      }),
      toolCall("e5", "Edit", "edit", { status: "error", input: { new_string: "nope" } }),
      toolCall("r1", "Read", "read", { input: { file_path: "x" } }),
    ];
    expect(computeTurnLineStats(blocks)).toEqual({ additions: 3 + 3 + 2 + 10, deletions: 2 + 1 + 4 });
  });

  test("a git diff block wins over tool-call estimates", () => {
    const blocks: ChatBlock[] = [
      toolCall("e1", "Edit", "edit", { input: { old_string: "a", new_string: "b" } }),
      {
        kind: "diff",
        id: "d1",
        turnId: "t1",
        seq: 9,
        files: [],
        totalAdditions: 1204,
        totalDeletions: 87,
      } as ChatBlock,
    ];
    expect(computeTurnLineStats(blocks)).toEqual({ additions: 1204, deletions: 87 });
  });
});

describe("subagent stats", () => {
  test("counts unique edited files, line stats and tokens", () => {
    const task = {
      taskId: "a1",
      kind: "subagent",
      title: "Fix it",
      status: "completed",
      startedAt: "2026-12-10T10:00:00.000Z",
      usage: { inputTokens: 0, outputTokens: 0, totalTokens: 45_200 },
      steps: [
        { id: "s1", kind: "tool_call", toolName: "Edit", category: "edit", status: "completed", input: { file_path: "/r/a.ts", old_string: "x", new_string: "y\nz" } },
        { id: "s2", kind: "tool_call", toolName: "Write", category: "edit", status: "completed", input: { file_path: "/r/b.ts", content: "1\n2\n3" } },
        { id: "s3", kind: "tool_call", toolName: "Edit", category: "edit", status: "completed", input: { file_path: "/r/a.ts", old_string: "q", new_string: "r" } },
        { id: "s4", kind: "tool_call", toolName: "Edit", category: "edit", status: "error", input: { file_path: "/r/c.ts", old_string: "q", new_string: "r" } },
        { id: "s5", kind: "tool_call", toolName: "Bash", category: "shell", status: "completed", input: { command: "ls" } },
      ],
    } as unknown as BackgroundTask;
    expect(computeSubagentStats(task, 1)).toEqual({
      files: 2,
      additions: 6,
      deletions: 2,
      tokens: 45_200,
      children: 1,
    });
  });

  test("falls back to the hand-back report for tokens", () => {
    const task = {
      taskId: "a2",
      kind: "subagent",
      title: "x",
      status: "completed",
      startedAt: "",
      output: "Done.\nagentId: abc123\n<usage>subagent_tokens: 1200</usage>",
    } as BackgroundTask;
    expect(computeSubagentStats(task).tokens).toBe(1200);
    expect(computeSubagentStats({ ...task, output: "" }).tokens).toBeUndefined();
  });
});

describe("deriveSubagentLiveLine", () => {
  const now = Date.parse("2026-12-10T12:00:00.000Z");
  const base = {
    taskId: "a1",
    kind: "subagent",
    title: "x",
    status: "running",
    startedAt: "2026-12-10T11:00:00.000Z",
  } as BackgroundTask;

  test("generic labels are replaced by the newest step", () => {
    expect(isGenericLiveActivity("Planning next moves")).toBe(true);
    expect(isGenericLiveActivity("Using Agent")).toBe(true);
    expect(isGenericLiveActivity("Thinking")).toBe(true);
    expect(isGenericLiveActivity("Reading client.ts")).toBe(false);
    const task = {
      ...base,
      liveActivity: "Planning next moves",
      steps: [
        { id: "s1", kind: "tool_call", toolName: "Read", status: "completed", input: { file_path: "/x/features_test.go" }, completedAt: "2026-12-10T11:59:50.000Z" },
        { id: "s2", kind: "tool_call", toolName: "Bash", status: "running", input: { command: "grep -n useQuestionComposerRouting packages" }, startedAt: "2026-12-10T11:59:58.000Z" },
      ],
    } as unknown as BackgroundTask;
    expect(deriveSubagentLiveLine(task, now)).toEqual({
      text: "Bash · grep -n useQuestionComposerRouting packages",
      idleMs: undefined,
    });
  });

  test("a specific harness activity is kept", () => {
    const task = { ...base, liveActivity: "Reading coordinator.go" } as BackgroundTask;
    expect(deriveSubagentLiveLine(task, now).text).toBe("Reading coordinator.go");
  });

  test("a finished command is never the live line, even when the harness still reports it", () => {
    // The harness keeps its last tool line after the tool result ("Bash: cat …")
    const task = {
      ...base,
      liveActivity: "Bash: cat packages/ui/components/glass/work-group.tsx",
      steps: [
        { id: "s1", kind: "tool_call", toolName: "Bash", status: "completed", input: { command: "cat packages/ui/components/glass/work-group.tsx" }, completedAt: "2026-12-10T11:59:50.000Z" },
      ],
    } as unknown as BackgroundTask;
    expect(deriveSubagentLiveLine(task, now).text).toBe("Thinking");
  });

  test("streamed thinking and text read as what the subagent is doing", () => {
    const thinking = {
      ...base,
      steps: [{ id: "t1", kind: "thinking", title: "Checking the config", streaming: true }],
    } as unknown as BackgroundTask;
    expect(deriveSubagentLiveLine(thinking, now).text).toBe("Checking the config");
    const writing = {
      ...base,
      steps: [{ id: "x1", kind: "text", content: "So far", streaming: true }],
    } as unknown as BackgroundTask;
    expect(deriveSubagentLiveLine(writing, now).text).toBe("Writing response");
  });

  test("a long-running command is not idle", () => {
    const task = {
      ...base,
      steps: [
        { id: "s1", kind: "tool_call", toolName: "Bash", status: "running", input: { command: "bun run build" }, startedAt: "2026-12-10T11:50:00.000Z" },
      ],
    } as unknown as BackgroundTask;
    expect(deriveSubagentLiveLine(task, now)).toEqual({ text: "Bash · bun run build", idleMs: undefined });
  });

  test("falls back to Working… and reports idleness after a minute", () => {
    const line = deriveSubagentLiveLine(base, now);
    expect(line.text).toBe("Working…");
    expect(line.idleMs).toBe(3_600_000);
    const fresh = deriveSubagentLiveLine(base, Date.parse(base.startedAt) + SUBAGENT_IDLE_AFTER_MS - 1);
    expect(fresh.idleMs).toBeUndefined();
  });
});

describe("describeSubagentPaneStatus", () => {
  const now = Date.parse("2026-12-10T12:00:00.000Z");
  const recent = "2026-12-10T11:59:58.000Z";
  const base = {
    taskId: "a1",
    kind: "subagent",
    title: "x",
    status: "running",
    startedAt: "2026-12-10T11:58:00.000Z",
  } as BackgroundTask;
  const withSteps = (steps: Record<string, unknown>[]) =>
    ({ ...base, steps }) as unknown as BackgroundTask;

  test("names the kind of step, never the command (that is a row in the list)", () => {
    const running = withSteps([
      { id: "s1", kind: "tool_call", toolName: "Bash", status: "running", input: { command: "git show HEAD:config.go" }, startedAt: recent },
    ]);
    expect(describeSubagentPaneStatus(running, "running", now)).toEqual({ label: "Running" });
    const reading = withSteps([
      { id: "s1", kind: "tool_call", toolName: "Read", status: "running", input: { file_path: "/x/a.ts" }, startedAt: recent },
    ]);
    expect(describeSubagentPaneStatus(reading, "running", now).label).toBe("Exploring");
  });

  test("between steps it is thinking, not the last command", () => {
    const settled = withSteps([
      { id: "s1", kind: "tool_call", toolName: "Bash", status: "completed", input: { command: "ls" }, completedAt: recent },
    ]);
    expect(describeSubagentPaneStatus(settled, "running", now).label).toBe("Thinking");
    expect(describeSubagentPaneStatus({ ...base, startedAt: recent }, "running", now).label).toBe("Starting");
  });

  test("streaming text reads as writing", () => {
    const writing = withSteps([{ id: "x1", kind: "text", content: "Hi", streaming: true }]);
    expect(describeSubagentPaneStatus(writing, "running", now).label).toBe("Writing");
  });

  test("quiet only after a minute with nothing running or streaming", () => {
    const stale = "2026-12-10T11:56:50.000Z";
    const idle = withSteps([
      { id: "s1", kind: "tool_call", toolName: "Bash", status: "completed", input: {}, completedAt: stale },
    ]);
    expect(describeSubagentPaneStatus(idle, "running", now)).toEqual({ label: "Quiet", quietMs: 190_000 });
    // A newer event on the block (a streamed delta) keeps it from reading as quiet
    expect(describeSubagentPaneStatus(idle, "running", now, Date.parse(recent)).label).toBe("Thinking");
    const longCommand = withSteps([
      { id: "s1", kind: "tool_call", toolName: "Bash", status: "running", input: {}, startedAt: stale },
    ]);
    expect(describeSubagentPaneStatus(longCommand, "running", now).label).toBe("Running");
  });

  test("waiting wins", () => {
    expect(describeSubagentPaneStatus(base, "waiting", now)).toEqual({ label: "Waiting" });
  });
});

function entry(
  taskId: string,
  turnId: string,
  seq: number,
  task: Partial<BackgroundTask> = {},
  extra: Partial<ThreadTaskEntry> = {},
): ThreadTaskEntry {
  return {
    task: {
      taskId,
      kind: "subagent",
      title: taskId,
      status: "running",
      startedAt: "2026-12-10T10:00:00.000Z",
      ...task,
    } as BackgroundTask,
    turnId,
    blockId: `task-${taskId}`,
    seq,
    ...extra,
  };
}

describe("selectWaitingHint", () => {
  test("counts running work from any turn and pins the hint to the newest turn", () => {
    const entries = [
      entry("a", "t1", 3),
      entry("b", "t1", 4, { status: "completed" }),
      entry("sh", "t2", 8, { kind: "shell", startedAt: "2026-12-10T10:05:00.000Z" }),
    ];
    const hint = selectWaitingHint(["t1", "t2", "t3"], entries);
    expect(hint).toEqual({ turnId: "t3", subagents: 1, shells: 1 });
  });

  test("nested children and foreground jobs are not counted", () => {
    const entries = [
      entry("a", "t1", 3),
      entry("child", "t1", 4, {}, { parentBlockId: "task-a" }),
      entry("fg", "t1", 5, { kind: "shell" }, { nestedForeground: true }),
    ];
    expect(selectWaitingHint(["t1"], entries)).toEqual({ turnId: "t1", subagents: 1, shells: 0 });
  });

  test("nothing running, no hint", () => {
    expect(selectWaitingHint(["t1"], [entry("a", "t1", 1, { status: "completed" })])).toBeNull();
    expect(selectWaitingHint([], [entry("a", "t1", 1)])).toBeNull();
  });

  test("shows only while the main agent idles or the server reports waiting", () => {
    const hint = { turnId: "t1", subagents: 2, shells: 0 };
    expect(shouldShowWaitingHint(hint, { mainAgentBusy: true })).toBe(false);
    expect(shouldShowWaitingHint(hint, { mainAgentBusy: false })).toBe(true);
    expect(shouldShowWaitingHint(hint, { mainAgentBusy: true, waitingOnTasks: 2 })).toBe(true);
    expect(shouldShowWaitingHint(null, { mainAgentBusy: false })).toBe(false);
  });

  test("waiting label", () => {
    expect(formatWaitingLabel(1, 0)).toBe("Waiting for 1 subagent");
    expect(formatWaitingLabel(3, 1)).toBe("Waiting for 3 subagents and 1 shell");
  });
});

describe("main agent idleness", () => {
  test("idle when the last block settled and only an Agent call is open", () => {
    const blocks: ChatBlock[] = [
      toolCall("c1", "Read", "read"),
      toolCall("c2", "Agent", "subagent", { status: "running" }),
    ];
    expect(isMainAgentStreaming(blocks)).toBe(false);
    expect(isMainAgentStreaming([...blocks, toolCall("c3", "Bash", "shell", { status: "running" })])).toBe(true);
    expect(
      isMainAgentStreaming([{ kind: "text", id: "x", turnId: "t1", seq: 4, content: "hi", streaming: true }]),
    ).toBe(true);
  });
});

describe("peer tools", () => {
  test("SendMessage resolves its target by native agent id", () => {
    const call = toolCall("c9", "SendMessage", "other", {
      input: { to: "ae3f58b8d7659a730", message: "please also check router.go" },
    });
    const peer = describePeerToolCall(call);
    expect(peer).toEqual({
      kind: "send_message",
      targetRef: "ae3f58b8d7659a730",
      message: "please also check router.go",
    });
    const blocks = [
      taskBlock("toolu_x", { title: "Fix harness", agentId: "ae3f58b8d7659a730" }),
    ];
    expect(findTaskByRef(blocks, peer?.targetRef)?.title).toBe("Fix harness");
    expect(findTaskByRef(blocks, "Fix harness")?.taskId).toBe("toolu_x");
    expect(describePeerToolCall(toolCall("c10", "Read", "read"))).toBeUndefined();
  });
});

describe("nested subagents", () => {
  test("children nest under their parent, never as top-level cards", () => {
    const parent = taskBlock("toolu_parent", { title: "Parent", agentId: "agentP" }, 2);
    const child = taskBlock("toolu_child", { title: "Child", parentTaskId: "agentP" }, 3);
    const partition = partitionTurnBlocks([parent, child]);
    expect(partition.subagentTasks.map((b) => b.task.taskId)).toEqual(["toolu_parent"]);
    expect(partition.subagentChildren[parent.id]?.map((b) => b.task.taskId)).toEqual(["toolu_child"]);

    const state = createEmptyThreadStreamState("th");
    state.turnsById.t1 = { id: "t1", status: "running" } as ThreadStreamState["turnsById"][string];
    state.turnOrder.push("t1");
    state.activeTurnId = "t1";
    for (const block of [parent, child]) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    const entries = collectThreadTasks(state);
    expect(entries.find((e) => e.task.taskId === "toolu_child")?.parentBlockId).toBe(parent.id);
    expect(resolveThreadTaskEntry(entries, "agentP")?.task.taskId).toBe("toolu_parent");
  });
});

describe("tasks that outlive their turn", () => {
  test("a subagent still reporting after a completed turn stays running", () => {
    const now = Date.parse("2026-12-10T12:00:00.000Z");
    const ctx = {
      turnActive: false,
      turnStatus: "completed",
      turnEndedAtMs: now - 120_000,
      nowMs: now,
    };
    const running = { taskId: "t", kind: "subagent", title: "x", status: "running" } as BackgroundTask;
    expect(getSettledTaskStatus(running, now - 5_000, ctx)).toBe("running");
    expect(getSettledTaskStatus(running, now - 200_000, ctx)).toBe("completed");
  });
});

describe("legacy phantom subagents", () => {
  const phantom = (taskId: string, extra: Partial<BackgroundTask> = {}) =>
    taskBlock(taskId, {
      title: "Subagent",
      status: "completed",
      startedAt: "2026-12-10T10:00:00.000Z",
      completedAt: "2026-12-10T10:00:00.010Z",
      ...extra,
    });

  test("generic, instant, empty finished tasks are phantoms", () => {
    expect(isPhantomSubagentTask(phantom("toolu_p1").task)).toBe(true);
    expect(isPhantomSubagentTask(phantom("toolu_p2", { title: "Build CLI" }).task)).toBe(false);
    expect(isPhantomSubagentTask(phantom("toolu_p3", { status: "running" }).task)).toBe(false);
    expect(isPhantomSubagentTask(phantom("toolu_p4", { prompt: "do it" }).task)).toBe(false);
    expect(
      isPhantomSubagentTask(phantom("toolu_p5", { completedAt: "2026-12-10T10:00:05.000Z" }).task),
    ).toBe(false);
  });

  test("phantoms are hidden from the transcript and the thread task list", () => {
    const real = taskBlock("toolu_real", { title: "Fix harness" }, 2);
    const ghost = phantom("toolu_ghost");
    ghost.seq = 3;
    expect(partitionTurnBlocks([real, ghost]).subagentTasks.map((b) => b.task.taskId)).toEqual([
      "toolu_real",
    ]);
    const state = createEmptyThreadStreamState("th");
    state.turnsById.t1 = { id: "t1", status: "running" } as ThreadStreamState["turnsById"][string];
    state.turnOrder.push("t1");
    state.activeTurnId = "t1";
    for (const block of [real, ghost]) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    expect(collectThreadTasks(state).map((e) => e.task.taskId)).toEqual(["toolu_real"]);
  });
});

describe("subagent nesting is exact", () => {
  const agentStep = (callId: string) => ({
    id: `tool-${callId}`,
    kind: "tool_call",
    toolName: "Agent",
    category: "subagent",
    callId,
    status: "completed",
    input: { description: "child" },
  });

  test("a child linked from one parent's Agent step nests under that parent only", () => {
    const parentA = taskBlock("toolu_A", { title: "Git/worktree", steps: [agentStep("toolu_child")] as never }, 2);
    const parentB = taskBlock("toolu_B", { title: "Polish UI" }, 3);
    const child = taskBlock("toolu_child", { title: "Build ton CLI", status: "completed" }, 4);
    const partition = partitionTurnBlocks([parentA, parentB, child]);
    expect(partition.subagentTasks.map((b) => b.task.taskId)).toEqual(["toolu_A", "toolu_B"]);
    expect(partition.subagentChildren[parentA.id]?.map((b) => b.task.taskId)).toEqual(["toolu_child"]);
    expect(partition.subagentChildren[parentB.id]).toBeUndefined();
  });

  test("a task linked from two parents attaches to neither", () => {
    const parentA = taskBlock("toolu_A", { title: "A", steps: [agentStep("toolu_child")] as never }, 2);
    const parentB = taskBlock("toolu_B", { title: "B", steps: [agentStep("toolu_child")] as never }, 3);
    const child = taskBlock("toolu_child", { title: "Shared", status: "completed" }, 4);
    const partition = partitionTurnBlocks([parentA, parentB, child]);
    expect(partition.subagentChildren).toEqual({});
    expect(partition.subagentTasks.map((b) => b.task.taskId)).toEqual(["toolu_A", "toolu_B", "toolu_child"]);
  });

  test("a non-Agent step (e.g. Bash) never makes a subagent a child", () => {
    const parentA = taskBlock(
      "toolu_A",
      {
        title: "A",
        steps: [{ id: "tool-toolu_x", kind: "tool_call", toolName: "Bash", category: "shell", callId: "toolu_x", status: "completed", input: {} }] as never,
      },
      2,
    );
    const leaked = taskBlock("toolu_x", { title: "Run tests", status: "completed" }, 3);
    expect(partitionTurnBlocks([parentA, leaked]).subagentChildren).toEqual({});
  });
});

describe("stale proposed plans", () => {
  test("render in the transcript once a later turn exists", () => {
    const plan: ChatBlock = {
      kind: "plan",
      id: "plan-1",
      turnId: "t1",
      seq: 2,
      planId: "p1",
      markdown: "# Plan",
      status: "proposed",
    };
    const partition = partitionTurnBlocks([plan]);
    const live = splitTurnIntoSegments(partition);
    expect(live[0]?.pureTextBlocks.length ?? 0).toBe(0);
    expect(live[0]?.workBlocks.some((b) => b.kind === "plan")).toBe(false);
    const stale = splitTurnIntoSegments(partition, undefined, undefined, true);
    expect(stale[0]?.workBlocks.some((b) => b.kind === "plan")).toBe(true);
  });
});

describe("mergeQueuedSteers", () => {
  test("joins texts with blank lines and concatenates attachments", () => {
    const merged = mergeQueuedSteers([
      { text: "first note", attachments: [{ id: "a1", kind: "image", name: "1.png" }] },
      { text: "  ", attachments: [{ id: "a2", kind: "image", name: "2.png" }] },
      { text: "second note" },
    ]);
    expect(merged.text).toBe("first note\n\nsecond note");
    expect(merged.attachments?.map((a) => a.id)).toEqual(["a1", "a2"]);
  });
});

describe("findFinalTextIndex", () => {
  const text = (id: string, content: string, extra: Partial<ChatBlock> = {}): ChatBlock =>
    ({ kind: "text", id, turnId: "t1", seq: 1, content, ...extra }) as ChatBlock;
  const report = `I've built the site.\n\n![Home](/tmp/site/home.png)\n\n${"Details. ".repeat(10)}`;

  test("a trailing text block is the answer", () => {
    expect(findFinalTextIndex([toolCall("a", "Bash", "shell"), text("x", "Done.")])).toBe(1);
  });

  test("an ended turn lifts its last report even when tool calls follow it", () => {
    const blocks = [
      toolCall("a", "Bash", "shell"),
      text("report", report),
      text("note", "Restarting the dev server."),
      toolCall("b", "Bash", "shell"),
    ];
    expect(findFinalTextIndex(blocks)).toBe(1);
  });

  test("short narration followed by more work stays in the group", () => {
    expect(
      findFinalTextIndex([text("n", "Running the tests."), toolCall("a", "Bash", "shell")]),
    ).toBe(-1);
  });

  test("a live turn only lifts a trailing text block, so nothing jumps mid-turn", () => {
    const blocks = [text("report", report), toolCall("b", "Bash", "shell", { status: "running" })];
    expect(findFinalTextIndex(blocks, true)).toBe(-1);
  });

  test("splitTurnIntoSegments moves the lifted report out of the work blocks", () => {
    const blocks = [
      toolCall("a", "Bash", "shell", { seq: 1 }),
      text("report", report, { seq: 2 }),
      toolCall("b", "Bash", "shell", { seq: 3 }),
    ];
    const segments = splitTurnIntoSegments(
      partitionTurnBlocks(blocks),
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:05:00.000Z"),
    );
    expect(segments[0]?.finalTextBlock?.id).toBe("report");
    expect(segments[0]?.workBlocks.map((b) => b.id)).toEqual(["tool-a", "tool-b"]);
  });

  test("an ended segment shows every earlier message with an image, not just the answer", () => {
    const shot = (id: string, seq: number): ChatBlock =>
      text(id, "Here it is.\n\n![Shot](/tmp/shot.png)", { seq });
    const blocks = [
      toolCall("a", "Bash", "shell", { seq: 1 }),
      shot("shot-1", 2),
      toolCall("b", "Bash", "shell", { seq: 3 }),
      text("answer", "All done.", { seq: 4 }),
    ];
    const ended = splitTurnIntoSegments(
      partitionTurnBlocks(blocks),
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:05:00.000Z"),
    );
    expect(ended[0]?.finalTextBlock?.id).toBe("answer");
    expect(ended[0]?.liftedTextBlocks.map((b) => b.id)).toEqual(["shot-1"]);
    expect(ended[0]?.workBlocks.map((b) => b.id)).toEqual(["tool-a", "tool-b"]);

    const live = splitTurnIntoSegments(partitionTurnBlocks(blocks), Date.parse("2026-12-10T10:00:00.000Z"));
    expect(live[0]?.liftedTextBlocks).toEqual([]);
  });
});

describe("resolveTaskBlocks across resumed turns", () => {
  test("does not shadow a resumed subagent in a later turn under the earlier turn's stopped block", () => {
    const earlier: TaskBlock = {
      kind: "task",
      id: "task-toolu_W14",
      turnId: "turn-1",
      seq: 10,
      task: {
        taskId: "toolu_W14",
        callId: "toolu_W14",
        kind: "subagent",
        title: "W14 GitHub App",
        status: "stopped",
        interrupted: true,
        agentId: "afcdf174eb7193715",
        output: "Async agent launched successfully.\nagentId: afcdf174eb7193715",
        startedAt: "2026-12-11T03:46:52.000Z",
      },
    };
    const resumed: TaskBlock = {
      kind: "task",
      id: "task-afcdf174eb7193715",
      turnId: "turn-11",
      seq: 90,
      task: {
        taskId: "afcdf174eb7193715",
        kind: "subagent",
        title: "W14 GitHub App",
        status: "running",
        liveActivity: "Running tests",
        startedAt: "2026-12-11T06:49:57.000Z",
      },
    };

    const resolution = resolveTaskBlocks([earlier, resumed]);
    expect(resolution.shadowOf.has(resumed.id)).toBe(false);

    const state = createEmptyThreadStreamState("th");
    state.activeTurnId = "turn-11";
    for (const block of [earlier, resumed]) {
      state.blocksById[block.id] = block;
      state.blockOrder.push(block.id);
    }
    const entries = collectThreadTasks(state);
    expect(entries.map((e) => `${e.turnId}:${e.task.taskId}:${e.task.status}`)).toEqual([
      "turn-1:toolu_W14:stopped",
      "turn-11:afcdf174eb7193715:running",
    ]);
  });

  test("partitions multi-level nested subagents (parent -> child -> grandchild) and counts descendants", () => {
    const l1: TaskBlock = {
      kind: "task",
      id: "task-l1",
      turnId: "t1",
      seq: 1,
      task: {
        taskId: "l1",
        callId: "l1",
        kind: "subagent",
        title: "Reproduce race",
        status: "completed",
        startedAt: "2026-12-11T01:00:00Z",
      },
    };
    const l2: TaskBlock = {
      kind: "task",
      id: "task-l2",
      turnId: "t1",
      seq: 2,
      task: {
        taskId: "l2",
        callId: "l2",
        kind: "subagent",
        title: "Bisect order",
        status: "completed",
        parentTaskId: "l1",
        startedAt: "2026-12-11T01:01:00Z",
      },
    };
    const l3: TaskBlock = {
      kind: "task",
      id: "task-l3",
      turnId: "t1",
      seq: 3,
      task: {
        taskId: "l3",
        callId: "l3",
        kind: "subagent",
        title: "Capture trace",
        status: "running",
        parentTaskId: "l2",
        startedAt: "2026-12-11T01:02:00Z",
      },
    };
    const part = partitionTurnBlocks([l1, l2, l3]);
    expect(part.subagentTasks.map((b) => b.id)).toEqual(["task-l1"]);
    expect(part.subagentChildren["task-l1"]?.map((b) => b.id)).toEqual(["task-l2"]);
    expect(part.subagentChildren["task-l2"]?.map((b) => b.id)).toEqual(["task-l3"]);
    expect(countSubagentDescendants("task-l1", part.subagentChildren)).toBe(2);
    expect(countSubagentDescendants("task-l2", part.subagentChildren)).toBe(1);
    expect(hasActiveSubagentDescendant("task-l1", part.subagentChildren)).toBe(true);
    expect(hasActiveSubagentDescendant("task-l1", part.subagentChildren, true)).toBe(false);
  });
});

describe("chronological subagent placement in TurnSegment.chunks", () => {
  const thinking = (
    id: string,
    seq: number,
    extra: Partial<Extract<ChatBlock, { kind: "thinking" }>> = {},
  ): ChatBlock => ({
    kind: "thinking",
    id,
    turnId: "t1",
    seq,
    content: "thinking",
    ...extra,
  });

  const text = (
    id: string,
    seq: number,
    content: string,
    extra: Partial<Extract<ChatBlock, { kind: "text" }>> = {},
  ): ChatBlock => ({
    kind: "text",
    id,
    turnId: "t1",
    seq,
    content,
    ...extra,
  });

  test("places post-subagent work in a new work chunk below the subagent wave with separate durations and line stats", () => {
    const turnStart = Date.parse("2026-12-10T10:00:00.000Z");
    const turnEnd = Date.parse("2026-12-10T10:17:00.000Z");
    const blocks: ChatBlock[] = [
      thinking("th-1", 1, { createdAt: "2026-12-10T10:00:02.000Z", updatedAt: "2026-12-10T10:00:04.000Z" }),
      toolCall("e1", "Edit", "edit", {
        seq: 2,
        startedAt: "2026-12-10T10:00:05.000Z",
        completedAt: "2026-12-10T10:00:08.000Z",
        input: { file_path: "/a.ts", old_string: "a", new_string: "a\nb\nc" },
      }),
      toolCall("ws5", "Agent", "subagent", {
        seq: 3,
        startedAt: "2026-12-10T10:00:15.000Z",
      }),
      taskBlock(
        "ws5",
        {
          callId: "ws5",
          title: "WS-5",
          status: "completed",
          startedAt: "2026-12-10T10:00:15.000Z",
          completedAt: "2026-12-10T10:05:00.000Z",
        },
        4,
      ),
      thinking("th-2", 5, { createdAt: "2026-12-10T10:05:10.000Z", updatedAt: "2026-12-10T10:05:15.000Z" }),
      toolCall("e2", "Edit", "edit", {
        seq: 6,
        startedAt: "2026-12-10T10:05:20.000Z",
        completedAt: "2026-12-10T10:05:25.000Z",
        input: { file_path: "/b.ts", old_string: "x\ny", new_string: "z" },
      }),
      thinking("th-3", 7, { streaming: true, createdAt: "2026-12-10T10:16:50.000Z" }),
    ];

    const part = partitionTurnBlocks(blocks);
    // Live turn (no turnEnd)
    const liveSeg = splitTurnIntoSegments(part, turnStart)[0]!;
    expect(liveSeg.chunks.map((c) => c.kind)).toEqual(["work", "subagents", "work"]);
    expect(liveSeg.workBlocks.map((b) => b.id)).toEqual(["th-1", "tool-e1", "th-2", "tool-e2", "th-3"]);
    expect(liveSeg.subagentTasks.map((t) => t.task.taskId)).toEqual(["ws5"]);

    const preWork = liveSeg.chunks[0]!;
    const subWave = liveSeg.chunks[1]!;
    const postWork = liveSeg.chunks[2]!;
    expect(preWork.kind === "work" && preWork.blocks.map((b) => b.id)).toEqual(["th-1", "tool-e1"]);
    expect(preWork.kind === "work" && preWork.durationMs).toBe(15_000);
    expect(subWave.kind === "subagents" && subWave.tasks.map((t) => t.task.taskId)).toEqual(["ws5"]);
    expect(postWork.kind === "work" && postWork.blocks.map((b) => b.id)).toEqual(["th-2", "tool-e2", "th-3"]);
    // Starts cleanly at WS-5 completion so the live timer never jumps backwards
    expect(postWork.kind === "work" && postWork.startedAtMs).toBe(Date.parse("2026-12-10T10:05:00.000Z"));
    expect(postWork.kind === "work" && postWork.endedAtMs).toBeUndefined();
    expect(postWork.kind === "work" && postWork.durationMs).toBeUndefined();

    // Per-chunk line stats do not double-count across chunks
    expect(preWork.kind === "work" && computeTurnLineStats(preWork.blocks)).toEqual({ additions: 3, deletions: 1 });
    expect(postWork.kind === "work" && computeTurnLineStats(postWork.blocks)).toEqual({ additions: 1, deletions: 2 });

    // Ended turn settles the trailing work chunk's duration
    const endedSeg = splitTurnIntoSegments(part, turnStart, turnEnd)[0]!;
    const endedPost = endedSeg.chunks[2]!;
    expect(endedPost.kind === "work" && endedPost.durationMs).toBe(12 * 60_000);
  });

  test("keeps parallel subagents in one wave even when separated by brief thinking or narration", () => {
    const blocks: ChatBlock[] = [
      thinking("th-0", 1),
      toolCall("r1", "Read", "read", { seq: 2 }),
      toolCall("a1", "Agent", "subagent", { seq: 3 }),
      taskBlock("a1", { callId: "a1", title: "WS-1", status: "running" }, 4),
      thinking("th-mid", 5),
      text("narration", 6, "Spawning WS-2 now."),
      toolCall("a2", "Agent", "subagent", { seq: 7 }),
      taskBlock("a2", { callId: "a2", title: "WS-2", status: "running" }, 8),
      toolCall("a3", "Agent", "subagent", { seq: 9 }),
      taskBlock("a3", { callId: "a3", title: "WS-3", status: "running" }, 10),
    ];

    const seg = splitTurnIntoSegments(partitionTurnBlocks(blocks))[0]!;
    expect(seg.chunks.map((c) => c.kind)).toEqual(["work", "subagents"]);
    expect(seg.chunks[0]?.kind === "work" && seg.chunks[0].blocks.map((b) => b.id)).toEqual([
      "th-0",
      "tool-r1",
      "th-mid",
      "narration",
    ]);
    expect(
      seg.chunks[1]?.kind === "subagents" && seg.chunks[1].tasks.map((t) => t.task.title),
    ).toEqual(["WS-1", "WS-2", "WS-3"]);
    // Short narration emitted before later subagents stays inside work, never lifted as a final answer
    expect(seg.finalTextBlock).toBeNull();
  });

  test("short text before a subagent stays in work while text after the subagent becomes finalTextBlock", () => {
    const preOnly: ChatBlock[] = [
      text("pre", 1, "Launching WS-1."),
      taskBlock("a1", { title: "WS-1", status: "running" }, 2),
    ];
    const segPre = splitTurnIntoSegments(partitionTurnBlocks(preOnly))[0]!;
    expect(segPre.finalTextBlock).toBeNull();
    expect(segPre.chunks.map((c) => c.kind)).toEqual(["work", "subagents"]);

    const withPost: ChatBlock[] = [
      ...preOnly,
      text("post", 3, "Kicked off WS-1 in the background."),
    ];
    const segPost = splitTurnIntoSegments(partitionTurnBlocks(withPost))[0]!;
    expect(segPost.finalTextBlock?.id).toBe("post");
    expect(segPost.chunks.map((c) => c.kind)).toEqual(["work", "subagents"]);
  });

  test("folds inter-wave filler before the subagents chunk even when no earlier work chunk existed", () => {
    const blocks: ChatBlock[] = [
      taskBlock("a1", { title: "WS-1" }, 1),
      thinking("th-mid", 2),
      taskBlock("a2", { title: "WS-2" }, 3),
    ];

    const seg = splitTurnIntoSegments(partitionTurnBlocks(blocks))[0]!;
    expect(seg.chunks.map((c) => c.kind)).toEqual(["work", "subagents"]);
    expect(seg.chunks[0]?.kind === "work" && seg.chunks[0].blocks.map((b) => b.id)).toEqual(["th-mid"]);
    expect(
      seg.chunks[1]?.kind === "subagents" && seg.chunks[1].tasks.map((t) => t.task.title),
    ).toEqual(["WS-1", "WS-2"]);
  });

  test("substantive main-agent work splits two subagent waves cleanly", () => {
    const blocks: ChatBlock[] = [
      toolCall("r1", "Read", "read", { seq: 1 }),
      taskBlock("a1", { title: "WS-1", status: "completed" }, 2),
      taskBlock("a2", { title: "WS-2", status: "completed" }, 3),
      thinking("th-between", 4),
      toolCall("e1", "Edit", "edit", { seq: 5 }),
      taskBlock("a3", { title: "WS-3", status: "running" }, 6),
      toolCall("b1", "Bash", "shell", { seq: 7 }),
      text("final", 8, "All done."),
    ];

    const seg = splitTurnIntoSegments(
      partitionTurnBlocks(blocks),
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:10:00.000Z"),
    )[0]!;

    expect(seg.chunks.map((c) => c.kind)).toEqual([
      "work",
      "subagents",
      "work",
      "subagents",
      "work",
    ]);
    expect(seg.chunks[0]?.kind === "work" && seg.chunks[0].blocks.map((b) => b.id)).toEqual(["tool-r1"]);
    expect(
      seg.chunks[1]?.kind === "subagents" && seg.chunks[1].tasks.map((t) => t.task.title),
    ).toEqual(["WS-1", "WS-2"]);
    expect(seg.chunks[2]?.kind === "work" && seg.chunks[2].blocks.map((b) => b.id)).toEqual([
      "th-between",
      "tool-e1",
    ]);
    expect(
      seg.chunks[3]?.kind === "subagents" && seg.chunks[3].tasks.map((t) => t.task.title),
    ).toEqual(["WS-3"]);
    expect(seg.chunks[4]?.kind === "work" && seg.chunks[4].blocks.map((b) => b.id)).toEqual(["tool-b1"]);
    expect(seg.finalTextBlock?.id).toBe("final");
  });

  test("trailing thinking after a subagent starts a new post-subagent work chunk", () => {
    const blocks: ChatBlock[] = [
      toolCall("r1", "Read", "read", { seq: 1 }),
      taskBlock("ws5", { title: "WS-5", status: "completed" }, 2),
      thinking("th-after", 3, { streaming: true }),
    ];

    const seg = splitTurnIntoSegments(partitionTurnBlocks(blocks))[0]!;
    expect(seg.chunks.map((c) => c.kind)).toEqual(["work", "subagents", "work"]);
    expect(seg.chunks[2]?.kind === "work" && seg.chunks[2].blocks.map((b) => b.id)).toEqual([
      "th-after",
    ]);
  });

  test("subagent-only segment emits a single subagents chunk", () => {
    const blocks: ChatBlock[] = [
      taskBlock("a1", { title: "WS-1", status: "running" }, 1),
      taskBlock("a2", { title: "WS-2", status: "running" }, 2),
    ];

    const seg = splitTurnIntoSegments(partitionTurnBlocks(blocks))[0]!;
    expect(seg.chunks.map((c) => c.kind)).toEqual(["subagents"]);
    expect(
      seg.chunks[0]?.kind === "subagents" && seg.chunks[0].tasks.map((t) => t.task.title),
    ).toEqual(["WS-1", "WS-2"]);
  });

  test("preserves chronological chunks on both sides of a mid-turn steer", () => {
    const blocks: ChatBlock[] = [
      toolCall("r1", "Read", "read", { seq: 1, startedAt: "2026-12-10T10:00:01.000Z" }),
      taskBlock("a1", { title: "WS-1", status: "completed", startedAt: "2026-12-10T10:00:10.000Z", completedAt: "2026-12-10T10:01:00.000Z" }, 2),
      toolCall("e1", "Edit", "edit", { seq: 3, startedAt: "2026-12-10T10:01:05.000Z" }),
      {
        kind: "steer",
        id: "steer-1",
        turnId: "t1",
        seq: 4,
        steerId: "s1",
        text: "Also check tests",
        createdAt: "2026-12-10T10:02:00.000Z",
      },
      toolCall("r2", "Read", "read", { seq: 5, startedAt: "2026-12-10T10:02:05.000Z" }),
      taskBlock("a2", { title: "WS-2", status: "completed", startedAt: "2026-12-10T10:02:15.000Z", completedAt: "2026-12-10T10:03:00.000Z" }, 6),
      toolCall("e2", "Edit", "edit", { seq: 7, startedAt: "2026-12-10T10:03:10.000Z" }),
      text("done", 8, "Finished."),
    ];

    const segments = splitTurnIntoSegments(
      partitionTurnBlocks(blocks),
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:04:00.000Z"),
    );

    expect(segments).toHaveLength(2);
    expect(segments[0]!.chunks.map((c) => c.kind)).toEqual(["work", "subagents", "work"]);
    expect(segments[0]!.chunks[0]?.kind === "work" && segments[0]!.chunks[0].durationMs).toBe(10_000);
    expect(segments[0]!.chunks[2]?.kind === "work" && segments[0]!.chunks[2].durationMs).toBe(60_000);

    expect(segments[1]!.chunks.map((c) => c.kind)).toEqual(["work", "subagents", "work"]);
    expect(segments[1]!.chunks[0]?.kind === "work" && segments[1]!.chunks[0].durationMs).toBe(15_000);
    expect(segments[1]!.chunks[2]?.kind === "work" && segments[1]!.chunks[2].durationMs).toBe(60_000);
    expect(segments[1]!.finalTextBlock?.id).toBe("done");
  });

  test("async post-subagent work that starts before subagent completion keeps its own start time", () => {
    const blocks: ChatBlock[] = [
      taskBlock(
        "ws1",
        {
          title: "WS-1",
          status: "completed",
          startedAt: "2026-12-10T10:00:15.000Z",
          completedAt: "2026-12-10T10:05:00.000Z",
        },
        1,
      ),
      toolCall("r1", "Read", "read", {
        seq: 2,
        startedAt: "2026-12-10T10:00:25.000Z",
        completedAt: "2026-12-10T10:00:30.000Z",
      }),
    ];

    const seg = splitTurnIntoSegments(
      partitionTurnBlocks(blocks),
      Date.parse("2026-12-10T10:00:00.000Z"),
      Date.parse("2026-12-10T10:06:00.000Z"),
    )[0]!;
    expect(seg.chunks[1]?.kind === "work" && seg.chunks[1].startedAtMs).toBe(
      Date.parse("2026-12-10T10:00:25.000Z"),
    );
  });

  test("getSubagentWaveBoundaryMs uses latest launch while running and latest completion once settled", () => {
    const running = [
      taskBlock("a", { status: "completed", startedAt: "2026-12-10T10:00:10.000Z", completedAt: "2026-12-10T10:01:00.000Z" }, 1),
      taskBlock("b", { status: "running", startedAt: "2026-12-10T10:00:15.000Z" }, 2),
    ];
    expect(getSubagentWaveBoundaryMs(running)).toBe(Date.parse("2026-12-10T10:00:15.000Z"));

    const settled = [
      taskBlock("a", { status: "completed", startedAt: "2026-12-10T10:00:10.000Z", completedAt: "2026-12-10T10:01:00.000Z" }, 1),
      taskBlock("b", { status: "completed", startedAt: "2026-12-10T10:00:15.000Z", completedAt: "2026-12-10T10:02:30.000Z" }, 2),
    ];
    expect(getSubagentWaveBoundaryMs(settled)).toBe(Date.parse("2026-12-10T10:02:30.000Z"));
  });
});



describe("resolveShellExitCode", () => {
  test("explicit exit codes win", () => {
    expect(resolveShellExitCode(toolCall("s1", "Bash", "shell", { output: { exitCode: 3 } }))).toBe(3);
    expect(resolveShellExitCode(toolCall("s2", "Bash", "shell", { output: { exit_code: 0 } }))).toBe(0);
  });

  test("a completed foreground command exited 0", () => {
    expect(resolveShellExitCode(toolCall("s3", "Bash", "shell", { output: "ok" }))).toBe(0);
  });

  test("failed, running and background launches have no inferred code", () => {
    expect(
      resolveShellExitCode(toolCall("s4", "Bash", "shell", { status: "error", output: "Exit code 1\nx" })),
    ).toBeUndefined();
    expect(resolveShellExitCode(toolCall("s5", "Bash", "shell", { status: "running" }))).toBeUndefined();
    expect(
      resolveShellExitCode(
        toolCall("s6", "Bash", "shell", { input: { command: "sleep 9", run_in_background: true } }),
      ),
    ).toBeUndefined();
  });
});
