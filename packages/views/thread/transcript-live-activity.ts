import {
  inferToolCategory,
  type BackgroundTask,
  type ChatBlock,
  type ToolCallBlock,
  type ToolCallStatus,
  type ToolCategory,
} from "@ton618/core";
import {
  formatShortShellCommand,
} from "@ton618/ui/components/glass/step-grouping";
import {
  str,
  parseTimeMs,
  getTaskFamily,
  isTaskActive,
  normalizeToolInput,
  isSubagentToolCall,
} from "./transcript-task-resolution";
import type {
  ThreadTaskEntry,
} from "./transcript-task-entries";

/** Mirrors `WorkGroupActivity` from @ton618/ui (kept structural to stay React-free). */
export interface LiveActivity {
  kind: "thinking" | "tool" | "waiting" | "planning";
  label: string;
  startedAtMs?: number;
}

export function basenameTail(path: string, segments = 2): string {
  return path.split("/").filter(Boolean).slice(-segments).join("/") || path;
}

function toolActivityLabel(block: ToolCallBlock): string | undefined {
  const input = normalizeToolInput(block.input);
  const lower = block.toolName.toLowerCase();
  switch (block.category) {
    case "shell": {
      const cmd = str(input.command) ?? str(input.cmd) ?? str(input.script);
      const short = formatShortShellCommand(cmd, 60);
      return short ? `Running ${short}` : "Running a command";
    }
    case "read": {
      const path = str(input.file_path) ?? str(input.filePath) ?? str(input.path);
      if (lower === "ls" || lower === "list_dir" || lower === "glob") {
        return path ? `Listing ${basenameTail(path)}` : "Listing files";
      }
      return path ? `Reading ${basenameTail(path)}` : "Reading files";
    }
    case "search": {
      const pattern = str(input.pattern) ?? str(input.query);
      return pattern ? `Searching ${pattern.slice(0, 48)}` : "Searching the codebase";
    }
    case "edit": {
      const path = str(input.file_path) ?? str(input.filePath) ?? str(input.path);
      return path ? `Editing ${basenameTail(path, 1)}` : "Editing files";
    }
    case "web": {
      const url = str(input.url);
      if (url) {
        try {
          return `Fetching ${new URL(url).host}`;
        } catch {
          return `Fetching ${url.slice(0, 48)}`;
        }
      }
      return str(input.query) ? "Searching the web" : "Browsing";
    }
    case "mcp": {
      const clean = block.toolName.replace(/^mcp__(?:[^_]+__)?/i, "").replace(/^mcp_/i, "");
      return `Calling ${clean}`;
    }
    case "subagent":
      return undefined;
    default:
      return `Running ${block.toolName}`;
  }
}

/** Short, header-like thinking titles only; anything else falls back to calm verbs. */
export function cleanThinkingTitle(title: string | undefined): string {
  const trimmed = title?.replace(/\s+/g, " ").trim() ?? "";
  if (!trimmed || trimmed.length > 48) return "";
  return trimmed.replace(/[.:…]+$/, "");
}

/**
 * The ONE live line for an active turn's WorkGroup. Returns undefined when the
 * moment is already represented elsewhere (final text streaming below, or the
 * "Waiting for N subagents" divider).
 */
export function deriveLiveActivity(
  blocks: readonly ChatBlock[],
  options: { runningSubagents?: number; planMode?: boolean } = {},
): LiveActivity | undefined {
  const runningSubagents = options.runningSubagents ?? 0;
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (!block) continue;
    if (block.kind === "approval" && block.status === "pending") {
      return { kind: "waiting", label: "Waiting for approval" };
    }
    if (block.kind === "question" && block.status === "pending") {
      return { kind: "waiting", label: "Waiting for your answer" };
    }
    if (block.kind === "plan" && block.status === "proposed") {
      return { kind: "waiting", label: "Waiting for plan review" };
    }
  }

  const last = blocks[blocks.length - 1];
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (block?.kind === "tool_call" && block.status === "running") {
      const label = toolActivityLabel(block);
      if (label) {
        return { kind: "tool", label, startedAtMs: parseTimeMs(block.startedAt) };
      }
    }
  }

  if (last?.kind === "thinking" && last.streaming) {
    return {
      kind: "thinking",
      label: cleanThinkingTitle(last.title),
      startedAtMs: parseTimeMs(last.createdAt),
    };
  }
  if (last?.kind === "text" && last.streaming) return undefined;
  // When the main agent launched subagents without its own work blocks, let the
  // subagent cards carry the live state; once the main agent is running tools or
  // thinking alongside them, keep the fallback thinking line so the live row
  // never pops in and out between main-agent steps.
  if (runningSubagents > 0 && blocks.length === 0) return undefined;

  let phaseStart: number | undefined;
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (!block) continue;
    if (block.kind === "tool_call") {
      phaseStart = parseTimeMs(block.completedAt) ?? parseTimeMs(block.updatedAt);
      break;
    }
    if (block.kind === "thinking" || block.kind === "text") {
      phaseStart = parseTimeMs(block.updatedAt);
      break;
    }
  }
  return {
    kind: "thinking",
    label: options.planMode && blocks.length === 0 ? "Planning" : "",
    startedAtMs: phaseStart,
  };
}

function stepStatusToToolStatus(
  status: unknown,
  taskActive: boolean,
): ToolCallStatus {
  switch (status) {
    case "completed":
    case "error":
    case "denied":
    case "cancelled":
      return status;
    case "running":
    case "pending":
      return taskActive ? "running" : "completed";
    default:
      return taskActive ? "running" : "completed";
  }
}

/**
 * Adapt `task.steps` (ChatBlock-shaped on the wire) into ChatBlocks so the side
 * view reuses the transcript renderers. Steps never shimmer once the task settled.
 */
export function taskStepsToBlocks(task: BackgroundTask, turnId: string): ChatBlock[] {
  const steps = Array.isArray(task.steps) ? task.steps : [];
  const active = isTaskActive(task);
  const blocks: ChatBlock[] = [];
  steps.forEach((rawStep, index) => {
    const step = rawStep as unknown as Record<string, unknown>;
    const id = str(step.id) ?? `${task.taskId}-step-${index}`;
    const seq = typeof step.seq === "number" ? step.seq : index;
    const base = {
      id,
      turnId,
      seq,
      createdAt: str(step.createdAt),
      updatedAt: str(step.updatedAt),
    };
    const streaming = active && step.streaming === true;
    const kind = str(step.kind) ?? "text";
    if (kind === "thinking") {
      blocks.push({
        ...base,
        kind: "thinking",
        content: typeof step.content === "string" ? step.content : "",
        title: str(step.title),
        durationMs: typeof step.durationMs === "number" ? step.durationMs : undefined,
        streaming,
      });
    } else if (kind === "tool_call") {
      const toolName = str(step.toolName) ?? "Tool";
      const category = (str(step.category) as ToolCategory | undefined) ?? inferToolCategory(toolName);
      const input =
        step.input && typeof step.input === "object"
          ? (step.input as Record<string, unknown>)
          : {};
      blocks.push({
        ...base,
        kind: "tool_call",
        callId: str(step.callId) ?? id,
        toolName,
        category,
        status: stepStatusToToolStatus(step.status, active),
        input,
        output: step.output,
        error: str(step.error),
        startedAt: str(step.startedAt) ?? str(step.createdAt) ?? "",
        completedAt: str(step.completedAt),
        diff: step.diff as ToolCallBlock["diff"],
      });
    } else if (kind === "error") {
      blocks.push({
        ...base,
        kind: "error",
        code: str(step.code) ?? "error",
        message: str(step.message) ?? str(step.content) ?? str(step.error) ?? "Error",
      });
    } else {
      const content = typeof step.content === "string" ? step.content : "";
      if (!content.trim()) return;
      blocks.push({ ...base, kind: "text", content, streaming });
    }
  });
  return blocks;
}

export interface WaitingHint {
  /** The newest turn: the hint renders after its last block. */
  turnId: string;
  /** Running top-level subagents and background shells. */
  subagents: number;
  shells: number;
}

/**
 * Background work the thread is still waiting on. Running subagents and shells
 * stay in the turn that launched them; the newest turn only gets a one-line
 * "Waiting for N subagents" hint (see `shouldShowWaitingHint`).
 */
export function selectWaitingHint(
  turnOrder: readonly string[],
  entries: readonly ThreadTaskEntry[],
): WaitingHint | null {
  const turnId = turnOrder[turnOrder.length - 1];
  if (!turnId) return null;
  const running = entries.filter(
    (entry) => isTaskActive(entry.task) && !entry.parentBlockId && !entry.nestedForeground,
  );
  if (running.length === 0) return null;
  const subagents = running.filter((e) => getTaskFamily(e.task) === "subagent").length;
  return { turnId, subagents, shells: running.length - subagents };
}

/**
 * The hint shows only while the turn is idle and waiting: the server reports
 * `waitingOnTasks`, or the main agent itself has gone quiet. While the main
 * agent works, its own "Working for …" header carries the live state.
 */
export function shouldShowWaitingHint(
  hint: WaitingHint | null | undefined,
  options: { mainAgentBusy: boolean; waitingOnTasks?: number },
): boolean {
  if (!hint) return false;
  if ((options.waitingOnTasks ?? 0) > 0) return true;
  return !options.mainAgentBusy;
}

/** "Waiting for 2 subagents", "Waiting for 1 subagent and 1 shell". */
export function formatWaitingLabel(subagents: number, shells: number): string {
  const parts: string[] = [];
  if (subagents > 0) parts.push(`${subagents} ${subagents === 1 ? "subagent" : "subagents"}`);
  if (shells > 0) parts.push(`${shells} ${shells === 1 ? "shell" : "shells"}`);
  return parts.length > 0 ? `Waiting for ${parts.join(" and ")}` : "Waiting";
}

/**
 * Is the main agent producing anything right now? False when its last block is
 * settled and no tool call is running (it is only waiting on background work).
 */
export function isMainAgentStreaming(blocks: readonly ChatBlock[]): boolean {
  for (const block of blocks) {
    if ((block.kind === "text" || block.kind === "thinking") && block.streaming) return true;
    if (block.kind === "tool_call" && block.status === "running") {
      // A foreground Agent call is the main agent waiting on its subagent
      if (isSubagentToolCall(block)) continue;
      return true;
    }
  }
  return false;
}

/** Last time the main agent itself produced output in these blocks. */
export function lastMainAgentActivityMs(blocks: readonly ChatBlock[]): number | undefined {
  let last: number | undefined;
  for (const block of blocks) {
    if (block.kind === "task") continue;
    const ms =
      parseTimeMs(block.updatedAt) ??
      (block.kind === "tool_call"
        ? (parseTimeMs(block.completedAt) ?? parseTimeMs(block.startedAt))
        : undefined) ??
      parseTimeMs(block.createdAt);
    if (ms !== undefined && (last === undefined || ms > last)) last = ms;
  }
  return last;
}

export type PeerToolKind = "send_message" | "list_agents" | "stop_task" | "task_output";

const PEER_TOOL_KINDS: Record<string, PeerToolKind> = {
  sendmessage: "send_message",
  send_message: "send_message",
  listagents: "list_agents",
  list_agents: "list_agents",
  taskstop: "stop_task",
  task_stop: "stop_task",
  killshell: "stop_task",
  kill_shell: "stop_task",
  stoptask: "stop_task",
  taskoutput: "task_output",
  task_output: "task_output",
  bashoutput: "task_output",
};

export function getPeerToolKind(toolName: string): PeerToolKind | undefined {
  return PEER_TOOL_KINDS[toolName.trim().toLowerCase()];
}

export interface PeerToolCall {
  kind: PeerToolKind;
  /** The agent/task the call addresses (raw id or name from the input). */
  targetRef?: string;
  /** Message text for SendMessage. */
  message?: string;
}

/** Server tool kinds that are agent-to-agent or background-task actions. */
const PEER_KIND_BY_TOOL_KIND: Partial<Record<NonNullable<ToolCallBlock["toolKind"]>, PeerToolKind>> = {
  peer_message: "send_message",
  peer_list: "list_agents",
  task_stop: "stop_task",
  task_output: "task_output",
};

export function describePeerToolCall(block: ToolCallBlock): PeerToolCall | undefined {
  // The server's tool table names the action for every harness; the name table below is
  // the fallback for blocks from older servers.
  const kind = block.toolKind ? PEER_KIND_BY_TOOL_KIND[block.toolKind] : getPeerToolKind(block.toolName);
  if (!kind) return undefined;
  const input = normalizeToolInput(block.input);
  const targetRef =
    str(input.to) ??
    str(input.agentId) ??
    str(input.agent_id) ??
    str(input.recipient) ??
    str(input.task_id) ??
    str(input.taskId) ??
    str(input.shell_id) ??
    str(input.bash_id);
  const message = str(input.message) ?? str(input.content) ?? str(input.text) ?? str(input.prompt);
  return { kind, targetRef, message };
}
