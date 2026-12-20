import {
  inferToolCategory,
  type BackgroundTask,
  type ChatBlock,
  type ToolCallBlock,
  type ToolCategory,
} from "@ton618/core";
import {
  formatShortShellCommand,
} from "@ton618/ui/components/glass/step-grouping";
import {
  str,
  parseTimeMs,
  normalizeToolInput,
  ASYNC_AGENT_LAUNCH_RE,
  LAUNCH_METADATA_RE,
  taskOutputText,
} from "./transcript-task-resolution";
import {
  computeTurnLineStats,
} from "./transcript-task-entries";
import {
  basenameTail,
  cleanThinkingTitle,
  taskStepsToBlocks,
} from "./transcript-live-activity";

export interface SubagentReport {
  /** The subagent's own final message, without the harness frame. */
  report: string;
  tokens?: number;
  toolUses?: number;
  durationMs?: number;
}

const HANDBACK_RE = /^\s*\[Subagent hand-back\]/i;

const REPORT_FOLLOWS_RE = /The report follows:[^\S\n]*\n/i;

const AGENT_TRAILER_RE = /^agentId:\s/m;

const USAGE_BLOCK_RE = /<usage>([\s\S]*?)<\/usage>/i;

function usageNumber(usage: string, key: string): number | undefined {
  const match = new RegExp(`${key}:\\s*(\\d+)`, "i").exec(usage);
  return match?.[1] !== undefined ? Number(match[1]) : undefined;
}

/**
 * Claude Code wraps a finished subagent's result in a hand-back frame:
 * "[Subagent hand-back] … The report follows:\n  <indented report>\nagentId: …
 * <usage>subagent_tokens: N …</usage>". Returns the report and usage, or
 * undefined when the text isn't a subagent result.
 */
export function parseSubagentReport(text: string | undefined): SubagentReport | undefined {
  if (!text) return undefined;
  const framed = HANDBACK_RE.test(text);
  const hasTrailer = AGENT_TRAILER_RE.test(text) || USAGE_BLOCK_RE.test(text);
  if (!framed && !hasTrailer) return undefined;
  if (ASYNC_AGENT_LAUNCH_RE.test(text)) return undefined;

  let body = text;
  if (framed) {
    const follows = REPORT_FOLLOWS_RE.exec(body);
    body = follows ? body.slice(follows.index + follows[0].length) : "";
  }
  const usageMatch = USAGE_BLOCK_RE.exec(body);
  const usage = usageMatch?.[1] ?? "";
  const trailerAt = body.search(AGENT_TRAILER_RE);
  if (trailerAt >= 0) body = body.slice(0, trailerAt);
  body = body.replace(USAGE_BLOCK_RE, "");
  if (framed) {
    body = body
      .split("\n")
      .map((line) => line.replace(/^ {2}/, ""))
      .join("\n");
  }
  return {
    report: body.trim(),
    tokens: usageNumber(usage, "subagent_tokens") ?? usageNumber(usage, "total_tokens"),
    toolUses: usageNumber(usage, "tool_uses"),
    durationMs: usageNumber(usage, "duration_ms"),
  };
}

/**
 * The text to show as a task's result: a subagent's report without the
 * harness frame, or — when the launching tool call only returned launch
 * metadata — the `summary` that arrives later.
 */
export function getTaskResultText(task: BackgroundTask): string | undefined {
  const output = taskOutputText(task).trim();
  const summary = str((task as unknown as { summary?: unknown }).summary);
  const report = parseSubagentReport(output) ?? parseSubagentReport(summary);
  if (report) return report.report || undefined;
  if (!output || ASYNC_AGENT_LAUNCH_RE.test(output) || LAUNCH_METADATA_RE.test(output)) {
    return summary;
  }
  return output;
}

export interface SubagentStats {
  /** Unique files the subagent edited or wrote. */
  files: number;
  additions: number;
  deletions: number;
  /** Tokens the subagent used (harness usage, else the hand-back report). */
  tokens?: number;
  /** Subagents it launched itself. */
  children: number;
}

function editedFilePath(block: ToolCallBlock): string | undefined {
  const input = normalizeToolInput(block.input);
  const fromInput =
    str(input.file_path) ?? str(input.filePath) ?? str(input.path) ?? str(input.notebook_path);
  if (fromInput) return fromInput;
  const diff = block.diff;
  if (Array.isArray(diff)) return diff[0]?.path;
  if (diff && typeof diff === "object") return (diff as { path?: string }).path;
  return undefined;
}

/** Unique files touched by edit/write tool calls (the same calls `computeTurnLineStats` sums). */
export function countEditedFiles(blocks: readonly ChatBlock[]): number {
  const paths = new Set<string>();
  let unnamed = 0;
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.category !== "edit") continue;
    if (block.status === "error" || block.status === "denied") continue;
    const path = editedFilePath(block);
    if (path) paths.add(path);
    else unnamed += 1;
  }
  return paths.size + unnamed;
}

export function getTaskTokens(task: BackgroundTask): number | undefined {
  const usage = task.usage;
  if (usage) {
    const total =
      usage.totalTokens ||
      (usage.inputTokens ?? 0) +
        (usage.outputTokens ?? 0) +
        (usage.cacheReadTokens ?? 0) +
        (usage.cacheWriteTokens ?? 0);
    if (total > 0) return total;
  }
  const reported =
    parseSubagentReport(taskOutputText(task))?.tokens ??
    parseSubagentReport(str((task as unknown as { summary?: unknown }).summary))?.tokens;
  return reported && reported > 0 ? reported : undefined;
}

/** Files changed, lines, tokens and child count for a subagent card. */
export function computeSubagentStats(task: BackgroundTask, children = 0): SubagentStats {
  const blocks = taskStepsToBlocks(task, "");
  const lines = computeTurnLineStats(blocks);
  return {
    files: countEditedFiles(blocks),
    additions: lines.additions,
    deletions: lines.deletions,
    tokens: getTaskTokens(task),
    children,
  };
}

const GENERIC_LIVE_ACTIVITY_RE =
  /^(?:thinking|planning(?: next moves)?|responding|working(?: in background)?|running in background|using [\w.:-]+)[.…]*$/i;

/** Placeholder activity labels that say nothing about what the subagent is doing. */
export function isGenericLiveActivity(text: string | undefined): boolean {
  const trimmed = text?.trim() ?? "";
  return trimmed === "" || GENERIC_LIVE_ACTIVITY_RE.test(trimmed);
}

function stepTimeMs(step: Record<string, unknown>): number | undefined {
  for (const key of ["completedAt", "startedAt", "updatedAt", "createdAt"]) {
    const ms = parseTimeMs(str(step[key]));
    if (ms !== undefined) return ms;
  }
  return undefined;
}

/** "Bash · grep -n foo", "Read · client.ts", "Grep · useThing" for one tool step. */
export function describeToolStep(toolName: string, input: Record<string, unknown>): string {
  const normalized = normalizeToolInput(input);
  const category = inferToolCategory(toolName);
  let detail: string | undefined;
  switch (category) {
    case "shell":
      detail = formatShortShellCommand(
        str(normalized.command) ?? str(normalized.cmd) ?? str(normalized.script),
        56,
      );
      break;
    case "read":
    case "edit": {
      const path =
        str(normalized.file_path) ??
        str(normalized.filePath) ??
        str(normalized.path) ??
        str(normalized.notebook_path);
      detail = path ? basenameTail(path, 1) : undefined;
      break;
    }
    case "search":
      detail = (str(normalized.pattern) ?? str(normalized.query))?.slice(0, 48);
      break;
    case "web": {
      const url = str(normalized.url);
      if (url) {
        try {
          detail = new URL(url).host;
        } catch {
          detail = url.slice(0, 48);
        }
      } else {
        detail = str(normalized.query)?.slice(0, 48);
      }
      break;
    }
    default:
      detail = str(normalized.description)?.slice(0, 56);
  }
  const name = toolName.replace(/^mcp__(?:[^_]+__)?/i, "");
  return detail ? `${name} · ${detail}` : name;
}

export interface SubagentLiveLine {
  text: string;
  /** Set when nothing new has happened for over a minute. */
  idleMs?: number;
}

export const SUBAGENT_IDLE_AFTER_MS = 60_000;

/**
 * What a subagent is doing right now, read from its streamed steps: the running
 * tool call ("Bash · grep -n …"), the thinking or text it is streaming, else
 * "Thinking" (between steps, a finished command is not the current one).
 * Undefined when it has no steps.
 */
export function describeSubagentCurrentStep(
  steps: readonly Record<string, unknown>[],
): string | undefined {
  if (steps.length === 0) return undefined;
  for (let i = steps.length - 1; i >= 0; i -= 1) {
    const step = steps[i]!;
    if (str(step.kind) === "tool_call" && str(step.status) === "running") {
      return describeToolStep(
        str(step.toolName) ?? "Tool",
        step.input && typeof step.input === "object"
          ? (step.input as Record<string, unknown>)
          : {},
      );
    }
  }
  const newest = steps[steps.length - 1]!;
  const kind = str(newest.kind) ?? "text";
  if (kind === "thinking") return cleanThinkingTitle(str(newest.title)) || "Thinking";
  if (kind === "text" && newest.streaming === true) return "Writing response";
  return "Thinking";
}

/**
 * The one live line under a running subagent. Its streamed steps win when it has
 * any: the harness keeps its last tool line ("Bash: cat …") after that tool
 * finished, so read on its own it would show a finished command as the current
 * one until the next step. Without steps: the harness's activity when specific,
 * else "Working…".
 */
export function deriveSubagentLiveLine(
  task: BackgroundTask,
  nowMs: number = Date.now(),
  lastEventMs?: number,
): SubagentLiveLine {
  const steps = Array.isArray(task.steps)
    ? (task.steps as unknown as Record<string, unknown>[])
    : [];
  const live = task.liveActivity?.trim();
  const text =
    describeSubagentCurrentStep(steps) ??
    (live && !isGenericLiveActivity(live) ? live : undefined);

  // A step still running or streaming is activity, however long it takes (a slow
  // build is not "idle"); only a gap with nothing in flight counts
  const inFlight = steps.some(
    (step) =>
      (str(step.kind) === "tool_call" && str(step.status) === "running") ||
      step.streaming === true,
  );
  let lastMs = lastEventMs;
  for (const step of steps) {
    const ms = stepTimeMs(step);
    if (ms !== undefined && (lastMs === undefined || ms > lastMs)) lastMs = ms;
  }
  if (lastMs === undefined) lastMs = parseTimeMs(task.startedAt);
  const idleMs = !inFlight && lastMs !== undefined ? nowMs - lastMs : undefined;

  return {
    text: text || "Working…",
    idleMs: idleMs !== undefined && idleMs > SUBAGENT_IDLE_AFTER_MS ? idleMs : undefined,
  };
}

/** Every status a running subagent's pane header can show (sizes its fixed slot). */
export const SUBAGENT_PANE_STATUS_LABELS = [
  "Starting",
  "Thinking",
  "Exploring",
  "Running",
  "Editing",
  "Writing",
  "Waiting",
  "Quiet",
] as const;

export type SubagentPaneStatusLabel = (typeof SUBAGENT_PANE_STATUS_LABELS)[number];

/**
 * Short status under a running subagent's pane title: what kind of step it is on
 * ("Thinking", "Exploring", "Running", "Writing"), "Waiting", or "Quiet"
 * when it has had no step running and no event for over a minute (`quietMs` says
 * how long). The command itself shows once, as its own row in the step list, so
 * the header never repeats it, and the label only changes at step boundaries.
 */
export function describeSubagentPaneStatus(
  task: BackgroundTask,
  status: string,
  nowMs: number = Date.now(),
  /** Newest event for this task (its block's `updatedAt`): streamed deltas carry no time. */
  lastEventMs?: number,
): { label: SubagentPaneStatusLabel; quietMs?: number } {
  if (status === "waiting") return { label: "Waiting" };
  const steps = Array.isArray(task.steps)
    ? (task.steps as unknown as Record<string, unknown>[])
    : [];
  for (let i = steps.length - 1; i >= 0; i -= 1) {
    const step = steps[i]!;
    if (str(step.kind) !== "tool_call" || str(step.status) !== "running") continue;
    const toolName = str(step.toolName) ?? "";
    const category = (str(step.category) as ToolCategory | undefined) ?? inferToolCategory(toolName);
    switch (category) {
      case "read":
      case "search":
      case "web":
        return { label: "Exploring" };
      case "edit":
        return { label: "Editing" };
      default:
        return { label: "Running" };
    }
  }
  const newest = steps[steps.length - 1];
  if (newest?.streaming === true) {
    return { label: str(newest.kind) === "text" ? "Writing" : "Thinking" };
  }
  // Nothing in flight: quiet once the last event is over a minute old
  const quietMs = deriveSubagentLiveLine(task, nowMs, lastEventMs).idleMs;
  if (quietMs !== undefined) return { label: "Quiet", quietMs };
  return { label: steps.length === 0 ? "Starting" : "Thinking" };
}
