export type SlashCommandId = "plan" | "btw" | "compact" | "clear" | "fast";

export interface SlashCommandItem {
  id: SlashCommandId;
  command: string;
  label: string;
  description: string;
}

export const SLASH_COMMANDS: readonly SlashCommandItem[] = [
  {
    id: "plan",
    command: "/plan",
    label: "Toggle Plan Mode",
    description: "Ask the agent to propose a structured plan before editing files",
  },
  {
    id: "btw",
    command: "/btw",
    label: "Side Question",
    description: "Ask a side question without interrupting",
  },
  {
    id: "compact",
    command: "/compact",
    label: "Compact Context",
    description: "Summarize earlier conversation turns to reclaim context window",
  },
  {
    id: "fast",
    command: "/fast",
    label: "Toggle Fast Mode",
    description: "Prefer lower-latency inference when supported by the model",
  },
  {
    id: "clear",
    command: "/clear",
    label: "Clear Draft",
    description: "Clear the composer input and start fresh",
  },
];

/** `/plan ` typed at the very start of the input turns into the Plan chip. */
export const PLAN_PREFIX = /^\/plan\s/i;

/** `/btw ` typed at the very start of the input turns into the btw chip. */
export const BTW_PREFIX = /^\/btw\s/i;

export function getActiveMentionToken(
  text: string,
  caretPos: number,
): { start: number; query: string } | null {
  const before = text.slice(0, caretPos);
  const match = /(?:^|\s)@([^\s@]*)$/.exec(before);
  if (!match) return null;
  const query = match[1] ?? "";
  const start = caretPos - query.length - 1;
  return { start, query };
}

export function getActiveSlashToken(
  text: string,
  caretPos: number,
): { query: string } | null {
  const before = text.slice(0, caretPos);
  const match = /^\/([a-zA-Z]*)$/.exec(before);
  if (!match) return null;
  return { query: (match[1] ?? "").toLowerCase() };
}

export function filterSlashCommands(query: string): SlashCommandItem[] {
  const q = query.toLowerCase();
  return SLASH_COMMANDS.filter(
    (cmd) =>
      cmd.id.includes(q) ||
      cmd.label.toLowerCase().includes(q) ||
      cmd.description.toLowerCase().includes(q),
  );
}

export type ComposerSubmitAction =
  | { type: "none" }
  | { type: "slash"; command: SlashCommandItem }
  | { type: "btw"; question: string }
  | { type: "steer"; text: string }
  | { type: "submit"; text: string };

export type ComposerPrimaryControl = "stop" | "send";

/**
 * While streaming with an empty input, show only Stop; once the user enters
 * text (or attaches files outside `/btw` mode), swap directly to Send so both
 * buttons never appear side by side.
 */
export function resolveComposerPrimaryControl(params: {
  isStreaming: boolean;
  value: string;
  btwMode: boolean;
  hasAttachments: boolean;
}): ComposerPrimaryControl {
  const hasText = params.value.trim().length > 0;
  const hasInput = params.btwMode ? hasText : hasText || params.hasAttachments;
  return params.isStreaming && !hasInput ? "stop" : "send";
}

/**
 * Decide what Enter / Send should do given the current input, mode, and
 * streaming state. `/btw` always routes to `btw` (even while streaming) and
 * never falls through to `submit` or `steer`.
 */
export function resolveComposerSubmitAction(params: {
  value: string;
  btwMode: boolean;
  isStreaming: boolean;
  hasAttachments: boolean;
}): ComposerSubmitAction {
  const trimmed = params.value.trim();

  if (params.btwMode) {
    if (!trimmed) return { type: "none" };
    return { type: "btw", question: trimmed };
  }

  // Handle pasted or direct `/btw <question>` submission.
  if (BTW_PREFIX.test(trimmed)) {
    const question = trimmed.replace(BTW_PREFIX, "").trim();
    if (!question) return { type: "none" };
    return { type: "btw", question };
  }

  if (trimmed) {
    const exactSlash = SLASH_COMMANDS.find(
      (c) => c.command === trimmed.toLowerCase(),
    );
    if (exactSlash) {
      return { type: "slash", command: exactSlash };
    }
  }

  if (!trimmed && !params.hasAttachments) {
    return { type: "none" };
  }

  if (params.isStreaming) {
    return { type: "steer", text: trimmed };
  }

  return { type: "submit", text: trimmed };
}
