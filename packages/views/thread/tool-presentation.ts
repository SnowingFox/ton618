import type { ToolCallBlock } from "@ton618/core";

/**
 * How a harness tool call shows in the transcript, decided from the tool alone so every
 * harness (Claude Code, Codex, OpenCode) looks the same for the same kind of action.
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

/** Calls whose result already has its own card, or that only steer the harness itself. */
const HIDDEN = new Set([
  "exitplanmode", // plan card
  "askuserquestion", // question card
  "toolsearch", // loading deferred tool schemas
]);

export function presentToolCall(block: ToolCallBlock): ToolPresentation | undefined {
  const k = key(block.toolName);
  if (HIDDEN.has(k)) return { kind: "hidden" };
  const running = block.status === "running";
  const input = inputOf(block);
  switch (k) {
    case "enterplanmode":
      return { kind: "quiet", action: running ? "Entering plan mode" : "Entered plan mode", detail: "read-only" };
    case "skill":
      return { kind: "quiet", action: running ? "Loading skill" : "Used skill", detail: text(input.skill) ?? text(input.name) };
    case "contextcompaction":
      return { kind: "quiet", action: running ? "Compacting context" : "Compacted context" };
    case "imageview":
      return {
        kind: "quiet",
        action: running ? "Viewing image" : "Viewed image",
        detail: text(input.path) ?? text(input.file_path),
      };
    case "schedulewakeup":
      return {
        kind: "quiet",
        action: input.stop === true ? "Stopped the loop" : "Scheduled a check-in",
        detail: text(input.reason),
      };
    default:
      return undefined;
  }
}
