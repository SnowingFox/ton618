import type { ToolCallBlock, ToolDisplay, ToolKind } from "@ton618/core";

/**
 * How a harness tool call shows in the transcript. The server's tool table (protocol
 * DescribeTool) stamps every tool call with a harness-neutral `toolKind` and `display`, so
 * Claude Code, Codex and OpenCode look the same for the same action. The name table here is
 * only the fallback for blocks from a server older than that table.
 *
 * - `hidden`: the harness's own plumbing, or a call that already has its own card (plan,
 *   question). Its raw tool result is never shown.
 * - `quiet`: one muted line ("Entered plan mode", "Used skill my-lark"); never the raw output
 *   the CLI wrote for the model.
 * - undefined: the regular views (shell card, edit card, compact row).
 */
export type ToolPresentation =
  | { kind: "hidden" }
  | { kind: "quiet"; action: string; detail?: string };

function inputOf(block: ToolCallBlock): Record<string, unknown> {
  const raw = block.input;
  if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw as Record<string, unknown>;
  return {};
}

function text(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

/** Tool names compared without case, `_` or `-` (Codex camelCase, OpenCode snake_case). */
function key(name: string): string {
  return name.trim().toLowerCase().replace(/[_-]/g, "");
}

/** Fallback for blocks without a server-stamped kind (older servers / stored events). */
const FALLBACK: Record<string, { kind: ToolKind; display: ToolDisplay }> = {
  exitplanmode: { kind: "plan_exit", display: "hidden" },
  askuserquestion: { kind: "question", display: "hidden" },
  toolsearch: { kind: "tool_search", display: "hidden" },
  todowrite: { kind: "todo", display: "hidden" },
  enterplanmode: { kind: "plan_enter", display: "quiet" },
  skill: { kind: "skill", display: "quiet" },
  contextcompaction: { kind: "compaction", display: "quiet" },
  ton618carryover: { kind: "carryover", display: "quiet" },
  ton618runtimecli: { kind: "runtime_cli", display: "hidden" },
  imageview: { kind: "image_view", display: "quiet" },
  schedulewakeup: { kind: "schedule", display: "quiet" },
  ton618crewreply: { kind: "crew_reply", display: "hidden" },
  ton618forowner: { kind: "for_owner", display: "hidden" },
};

/** The block's harness-neutral kind and display (server-stamped, or the name fallback). */
export function toolKindOf(block: ToolCallBlock): { kind?: ToolKind; display?: ToolDisplay } {
  if (block.toolKind || block.display) return { kind: block.toolKind, display: block.display };
  const fb = FALLBACK[key(block.toolName)];
  return fb ? { kind: fb.kind, display: fb.display } : {};
}

function quietLine(kind: ToolKind | undefined, block: ToolCallBlock): ToolPresentation {
  const running = block.status === "running";
  const input = inputOf(block);
  switch (kind) {
    case "plan_enter":
      return { kind: "quiet", action: running ? "Entering plan mode" : "Entered plan mode", detail: "read-only" };
    case "skill":
      return { kind: "quiet", action: running ? "Loading skill" : "Used skill", detail: text(input.skill) ?? text(input.name) };
    case "compaction":
      return compactionLine(input, block, running);
    case "carryover":
      return carryoverLine(input, running);
    case "image_view":
      return {
        kind: "quiet",
        action: running ? "Viewing image" : "Viewed image",
        detail: text(input.path) ?? text(input.file_path),
      };
    case "schedule":
      return {
        kind: "quiet",
        action: input.stop === true ? "Stopped the loop" : "Scheduled a check-in",
        detail: text(input.reason),
      };
    default:
      // A quiet tool this client doesn't know yet: its name, never its raw output.
      return { kind: "quiet", action: block.toolName };
  }
}

/** Token counts as "930k" / "1.2M" for the compaction line. */
function tokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${Math.round(n / 1_000)}k`;
  return String(n);
}

/**
 * The harness compacting its own context. ton618 compacts a nearly full Claude Code session
 * before the turn starts (TON-329, input.trigger "before_turn"): "Compacted context before this
 * turn · 930k → 41k", or "Compacting context before this turn" while it runs (it can take
 * minutes on a full session).
 */
function compactionLine(input: Record<string, unknown>, block: ToolCallBlock, running: boolean): ToolPresentation {
  if (text(input.trigger) !== "before_turn") {
    return { kind: "quiet", action: running ? "Compacting context" : "Compacted context" };
  }
  if (running) return { kind: "quiet", action: "Compacting context before this turn" };
  if (block.status === "error") return { kind: "quiet", action: "Couldn't compact context", detail: "turn ran anyway" };
  if (block.status === "cancelled") return { kind: "quiet", action: "Stopped compacting context" };
  const out = block.output && typeof block.output === "object" ? (block.output as Record<string, unknown>) : {};
  const pre = count(out.preTokens);
  const post = count(out.postTokens);
  const detail = pre && post ? `${tokens(pre)} → ${tokens(post)}` : undefined;
  return { kind: "quiet", action: "Compacted context before this turn", detail };
}

function count(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

function turnsLabel(n: number): string {
  return n === 1 ? "1 earlier turn" : `${n} earlier turns`;
}

/**
 * The quiet line ton618 writes when a turn starts a new native session and the conversation
 * comes along (TON-141): "Carried over 42 earlier turns · 30 summarized", or "Moved session
 * from MacBook" when the harness's own session file moved with the thread.
 */
function carryoverLine(input: Record<string, unknown>, running: boolean): ToolPresentation {
  const mode = text(input.mode);
  if (mode === "session_moved") {
    const from = text(input.from);
    return { kind: "quiet", action: running ? "Moving session" : "Moved session", detail: from ? `from ${from}` : undefined };
  }
  const turns = count(input.turns);
  if (mode === "caught_up") {
    return { kind: "quiet", action: running ? "Catching up" : turns ? `Caught up on ${turnsLabel(turns)}` : "Caught up" };
  }
  const action = running ? "Carrying over conversation" : turns ? `Carried over ${turnsLabel(turns)}` : "Carried over conversation";
  const summarized = count(input.summarized);
  const omitted = count(input.omitted);
  if (mode === "compacted" && summarized) return { kind: "quiet", action, detail: `${summarized} summarized` };
  if (mode === "trimmed" && omitted) return { kind: "quiet", action, detail: `${omitted} oldest left out` };
  return { kind: "quiet", action };
}

export function presentToolCall(block: ToolCallBlock): ToolPresentation | undefined {
  const { kind, display } = toolKindOf(block);
  if (display === "hidden") return { kind: "hidden" };
  if (display === "quiet") return quietLine(kind, block);
  return undefined;
}
