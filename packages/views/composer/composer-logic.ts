import {
  trimBlankLines,
  type PastedPart,
  type SkillEntry,
  type TurnAttachment,
  type TurnIntent,
} from "@ton618/core";
import {
  MENTION_ICON_SLOT,
  findMentions,
  mentionKeyMap,
  type MentionKeyMap,
} from "./mention-tokens";

export { pruneMentionAttachments } from "./mention-tokens";

export type SlashCommandId =
  | "plan"
  | "side"
  | "model"
  | "reasoning"
  | "new"
  | "compact"
  | "fast"
  | "clear"
  | "outcomes";

export interface SlashCommandItem {
  id: SlashCommandId;
  command: string;
  label: string;
  description: string;
  /** Other words that find this command in the slash menu (e.g. `btw` finds `/side`). */
  aliases?: readonly string[];
  /** Opens a nested list (models, reasoning levels) instead of running directly. */
  submenu?: boolean;
}

export type SlashMenuEntry =
  | { kind: "command"; command: SlashCommandItem }
  | { kind: "skill"; skill: SkillEntry };

export interface ComposerSubmitMeta {
  planMode: boolean;
  skills: SkillEntry[];
  /** Sent as a command (TON-176: `/outcomes new`); stored on the turn, never shown to the harness. */
  intent?: TurnIntent;
  /** Which parts of the message are pasted (TON-220). */
  pasted?: readonly PastedPart[];
}

export type ComposerTextSegment =
  | { kind: "text"; text: string; start: number; end: number }
  | { kind: "plan"; text: string; start: number; end: number }
  /** Leading `/side` (or its `/btw` alias) token. The kind keeps its old name for styling. */
  | { kind: "btw"; text: string; start: number; end: number }
  /** Leading `/outcomes new` (or `/outcomes`) command token (TON-176). */
  | { kind: "outcomes"; text: string; start: number; end: number }
  | {
      kind: "skill";
      text: string;
      skillName: string;
      start: number;
      end: number;
    }
  /**
   * An @-mention (TON-186): a composer chip (`@` + icon slot + name), a sent token
   * (`@captain:ton618`, or `@TH-74` before tokens), or a hand-typed `@kind:value`.
   */
  | {
      kind: "mention";
      text: string;
      mentionKind: string;
      /** The mention attachment it stands for; absent for a hand-typed token. */
      attachmentId?: string;
      start: number;
      end: number;
    }
  /** An inline large-paste clipboard token (TON-609). */
  | {
      kind: "paste";
      text: string;
      pasteId: string;
      number: number;
      label: string;
      lost?: boolean;
      lostOnReload?: boolean;
      start: number;
      end: number;
    };

export const SLASH_COMMANDS: readonly SlashCommandItem[] = [
  {
    id: "plan",
    command: "/plan",
    label: "Plan mode",
    description: "Propose a plan before editing files",
  },
  {
    id: "model",
    command: "/model",
    label: "Model",
    description: "Switch the model for this thread",
    submenu: true,
  },
  {
    id: "reasoning",
    command: "/reasoning",
    label: "Reasoning",
    description: "Change how hard the model thinks",
    aliases: ["effort", "think"],
    submenu: true,
  },
  {
    id: "new",
    command: "/new",
    label: "New thread",
    description: "Start a new thread",
  },
  {
    id: "side",
    command: "/side",
    label: "New side thread",
    description: "Ask on the side without interrupting",
    aliases: ["btw"],
  },
  {
    id: "outcomes",
    command: "/outcomes",
    label: "Outcomes",
    description: "This captain's measurable goals; /outcomes new <goal> starts one",
    aliases: ["goal", "outcome", "metric"],
  },
  {
    id: "compact",
    command: "/compact",
    label: "Compact",
    description: "Summarize earlier turns to free up context",
  },
  {
    id: "fast",
    command: "/fast",
    label: "Fast mode",
    description: "Prefer lower latency when the model supports it",
  },
  {
    id: "clear",
    command: "/clear",
    label: "Clear draft",
    description: "Clear the composer",
  },
];

/** Leading `/plan ` prefix with trailing whitespace. */
export const PLAN_PREFIX = /^\s*\/plan\s+/i;

/** The plain message `/outcomes new <goal>` sends (no leading slash: harnesses eat unknown commands). */
export function outcomeKickoffText(goal: string): string {
  return `New outcome: ${goal.trim()}`;
}

/** Leading `/outcomes` (or `/outcome`) with its arguments. */
export const OUTCOMES_PREFIX = /^\/outcomes?(?:\s+([\s\S]*))?$/i;

/** Leading `/side ` (or `/btw `, its alias) prefix with trailing whitespace. */
export const SIDE_PREFIX = /^\s*\/(?:side|btw)\s+/i;

const LEADING_PLAN_TOKEN_RE = /^(\s*)(\/plan)(?=\s|$)/i;
/** `/btw` is kept as an alias of `/side` so muscle memory still opens a side chat. */
const LEADING_SIDE_TOKEN_RE = /^(\s*)(\/(?:side|btw))(?=\s|$)/i;
/** `/outcomes new` (or `/outcome`, or bare `/outcomes`): the command part, not the goal. */
const LEADING_OUTCOMES_TOKEN_RE = /^(\s*)(\/outcomes?(?:\s+new)?)(?=\s|$)/i;
const SLASH_WORD_RE = /(^|\s)(\/([a-zA-Z0-9_.:-]+))(?=\s|$)/g;

export function hasLeadingPlanToken(text: string): boolean {
  return LEADING_PLAN_TOKEN_RE.test(text);
}

export function hasLeadingSideToken(text: string): boolean {
  return LEADING_SIDE_TOKEN_RE.test(text);
}

/** Where a command that opens the message ends (`/plan`, `/side`, `/outcomes`), or 0. */
export function commandEnd(text: string): number {
  const commands = [LEADING_PLAN_TOKEN_RE, LEADING_SIDE_TOKEN_RE, LEADING_OUTCOMES_TOKEN_RE];
  return Math.max(...commands.map((re) => re.exec(text)?.[0].length ?? 0));
}

export function stripLeadingPlanToken(text: string): string {
  return text.replace(/^\s*\/plan(?:\s+|$)/i, "");
}

export function stripLeadingSideToken(text: string): string {
  return text.replace(/^\s*\/(?:side|btw)(?:\s+|$)/i, "");
}

export function prependLeadingPlanToken(text: string): string {
  if (hasLeadingPlanToken(text)) return text;
  const trimmedStart = text.trimStart();
  return trimmedStart ? `/plan ${trimmedStart}` : "/plan ";
}

export function getActiveMentionToken(
  text: string,
  caretPos: number,
): { start: number; query: string } | null {
  // The caret sits just after a chip's `@` (its icon slot follows): that is not a new mention.
  if (text[caretPos] === MENTION_ICON_SLOT) return null;
  const before = text.slice(0, caretPos);
  // A new mention starts after a real space, not after the no-break spaces inside a chip's name
  // (a thread titled "Reply to @bob" must not reopen the menu at the chip's end).
  const match = /(?:^|[^\S\u00a0\u2007])@([^\s@]*)$/.exec(before);
  if (!match) return null;
  const query = match[1] ?? "";
  const start = caretPos - query.length - 1;
  return { start, query };
}

/**
 * Detect an active `/...` token at the caret.
 * - At the start of the input (`isAtStart: true`), shows Commands + Skills.
 * - After whitespace later in the input (`isAtStart: false`), shows Skills.
 * - Never triggers inside URLs (`https://...`), Unix paths (`/Users/foo`), or
 *   when the caret sits in the middle of an already-typed word.
 */
export function getActiveSlashToken(
  text: string,
  caretPos: number,
): { start: number; query: string; isAtStart: boolean } | null {
  const nextChar = text[caretPos];
  if (nextChar !== undefined && !/\s/.test(nextChar)) {
    return null;
  }
  const before = text.slice(0, caretPos);
  const match = /(?:^|\s)\/([a-zA-Z0-9_.:-]*)$/.exec(before);
  if (!match) return null;
  const query = (match[1] ?? "").toLowerCase();
  const start = caretPos - query.length - 1;
  const isAtStart = text.slice(0, start).trim().length === 0;
  return { start, query, isAtStart };
}

export function filterSlashCommands(query: string): SlashCommandItem[] {
  const q = query.toLowerCase();
  return SLASH_COMMANDS.filter(
    (cmd) =>
      cmd.id.includes(q) ||
      cmd.label.toLowerCase().includes(q) ||
      cmd.description.toLowerCase().includes(q) ||
      (cmd.aliases ?? []).some((alias) => alias.includes(q)),
  );
}

function skillMatchRank(skill: SkillEntry, q: string): number {
  const name = skill.name.toLowerCase();
  if (name === q) return 0;
  if (name.startsWith(q)) return 1;
  const segments = name.split(/[-_.:]+/);
  if (segments.some((seg) => seg.startsWith(q))) return 2;
  if (name.includes(q)) return 3;
  if (skill.description.toLowerCase().includes(q)) return 4;
  return -1;
}

export function filterSkills(
  skills: readonly SkillEntry[],
  query: string,
): SkillEntry[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...skills];

  return skills
    .map((skill, index) => ({
      skill,
      index,
      rank: skillMatchRank(skill, q),
    }))
    .filter((item) => item.rank >= 0)
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map((item) => item.skill);
}

/**
 * Split composer or transcript text into plain text and inline highlighted
 * slash tokens (`/plan`, `/side`, and any known `/<skill>`).
 * Preserves the original string byte-for-byte so backdrop overlays align
 * identically with `<textarea>` glyph positions.
 */
export function tokenizeComposerText(
  text: string,
  knownSkillNames: ReadonlySet<string>,
): ComposerTextSegment[] {
  if (!text) return [];

  const segments: ComposerTextSegment[] = [];
  let cursor = 0;

  // 1. Check leading `/plan`, `/side` or `/outcomes new` token.
  const planMatch = LEADING_PLAN_TOKEN_RE.exec(text);
  const sideMatch = !planMatch ? LEADING_SIDE_TOKEN_RE.exec(text) : null;
  const outcomesMatch = !planMatch && !sideMatch ? LEADING_OUTCOMES_TOKEN_RE.exec(text) : null;
  if (outcomesMatch) {
    const ws = outcomesMatch[1] ?? "";
    const tok = outcomesMatch[2] ?? "/outcomes";
    if (ws.length > 0) {
      segments.push({ kind: "text", text: ws, start: 0, end: ws.length });
    }
    segments.push({
      kind: "outcomes",
      text: tok,
      start: ws.length,
      end: ws.length + tok.length,
    });
    cursor = ws.length + tok.length;
  } else if (planMatch) {
    const ws = planMatch[1] ?? "";
    const tok = planMatch[2] ?? "/plan";
    if (ws.length > 0) {
      segments.push({ kind: "text", text: ws, start: 0, end: ws.length });
    }
    segments.push({
      kind: "plan",
      text: tok,
      start: ws.length,
      end: ws.length + tok.length,
    });
    cursor = ws.length + tok.length;
  } else if (sideMatch) {
    const ws = sideMatch[1] ?? "";
    const tok = sideMatch[2] ?? "/side";
    if (ws.length > 0) {
      segments.push({ kind: "text", text: ws, start: 0, end: ws.length });
    }
    segments.push({
      kind: "btw",
      text: tok,
      start: ws.length,
      end: ws.length + tok.length,
    });
    cursor = ws.length + tok.length;
  }

  // 2. Scan remaining text for known `/<skill>` tokens (outside `/side` questions and goals).
  if (!sideMatch && !outcomesMatch && knownSkillNames.size > 0 && cursor < text.length) {
    const rest = text.slice(cursor);
    SLASH_WORD_RE.lastIndex = 0;
    let lastEmit = 0;
    let m: RegExpExecArray | null;
    while ((m = SLASH_WORD_RE.exec(rest)) !== null) {
      const leadWs = m[1] ?? "";
      const fullTok = m[2] ?? "";
      const rawName = m[3] ?? "";
      if (!knownSkillNames.has(rawName.toLowerCase())) {
        continue;
      }
      const tokStartInRest = m.index + leadWs.length;
      const tokEndInRest = tokStartInRest + fullTok.length;
      if (tokStartInRest > lastEmit) {
        segments.push({
          kind: "text",
          text: rest.slice(lastEmit, tokStartInRest),
          start: cursor + lastEmit,
          end: cursor + tokStartInRest,
        });
      }
      segments.push({
        kind: "skill",
        text: fullTok,
        skillName: rawName,
        start: cursor + tokStartInRest,
        end: cursor + tokEndInRest,
      });
      lastEmit = tokEndInRest;
    }
    if (lastEmit < rest.length) {
      segments.push({
        kind: "text",
        text: rest.slice(lastEmit),
        start: cursor + lastEmit,
        end: text.length,
      });
    }
  } else if (cursor < text.length) {
    segments.push({
      kind: "text",
      text: text.slice(cursor),
      start: cursor,
      end: text.length,
    });
  }

  return segments;
}

/**
 * Splits plain-text segments on the mentions in `keys` (see `mentionKeyMap`), and with `typed`
 * also on hand-typed `@kind:value` tokens. Plan/side/skill segments are kept as they are.
 */
export function splitMentionSegments(
  segments: readonly ComposerTextSegment[],
  keys: MentionKeyMap,
  options?: { typed?: boolean },
): ComposerTextSegment[] {
  if (keys.size === 0 && !options?.typed) return [...segments];
  const out: ComposerTextSegment[] = [];
  for (const seg of segments) {
    if (seg.kind !== "text") {
      out.push(seg);
      continue;
    }
    const matches = findMentions(seg.text, keys, options);
    if (matches.length === 0) {
      out.push(seg);
      continue;
    }
    let last = 0;
    for (const m of matches) {
      if (m.start > last) {
        out.push({ kind: "text", text: seg.text.slice(last, m.start), start: seg.start + last, end: seg.start + m.start });
      }
      out.push({
        kind: "mention",
        text: m.text,
        mentionKind: m.kind,
        attachmentId: m.attachmentId,
        start: seg.start + m.start,
        end: seg.start + m.end,
      });
      last = m.end;
    }
    if (last < seg.text.length) {
      out.push({ kind: "text", text: seg.text.slice(last), start: seg.start + last, end: seg.end });
    }
  }
  return out;
}

/**
 * Mention strings to find for the mention attachments of a draft (`composer`: its chips) or of
 * a sent message (`message`: `@captain:ton618`, or the old `@TH-74` form).
 */
export function mentionTokensFromAttachments(
  attachments: readonly TurnAttachment[] | undefined,
  mode: "message" | "composer" = "message",
): MentionKeyMap {
  return mentionKeyMap(attachments, mode);
}

/**
 * Extract unique discovered skills referenced via `/<skill>` anywhere in `text`.
 */
export function extractSkillMentions(
  text: string,
  availableSkills: readonly SkillEntry[],
): SkillEntry[] {
  if (!text || availableSkills.length === 0) return [];
  const byName = new Map<string, SkillEntry>();
  for (const sk of availableSkills) {
    byName.set(sk.name.toLowerCase(), sk);
  }
  const knownNames = new Set(byName.keys());
  const segments = tokenizeComposerText(text, knownNames);
  const seen = new Set<string>();
  const matched: SkillEntry[] = [];
  for (const seg of segments) {
    if (seg.kind !== "skill") continue;
    const key = seg.skillName.toLowerCase();
    if (seen.has(key)) continue;
    const found = byName.get(key);
    if (found) {
      seen.add(key);
      matched.push(found);
    }
  }
  return matched;
}

/**
 * Collect lowercase skill names attached to a TurnRecord (or steer block) for
 * highlighting `/<skill>` tokens in sent transcript bubbles.
 */
export function getSkillNamesFromAttachments(
  attachments?: readonly TurnAttachment[],
): Set<string> {
  const names = new Set<string>();
  if (!attachments) return names;
  for (const att of attachments) {
    if (att.kind === "skill" && att.name.trim()) {
      names.add(att.name.trim().toLowerCase());
    }
  }
  return names;
}

export type ComposerSubmitAction =
  | { type: "none" }
  | { type: "slash"; command: SlashCommandItem }
  | { type: "side"; question: string }
  /** `/outcomes` alone opens the captain's Outcomes; `/outcomes new <goal>` asks the captain. */
  | { type: "outcomes"; goal: string }
  | { type: "steer"; text: string; planMode: boolean; skills: SkillEntry[]; intent?: TurnIntent }
  | { type: "submit"; text: string; planMode: boolean; skills: SkillEntry[]; intent?: TurnIntent };

export type ComposerPrimaryControl = "stop" | "send";

/**
 * While streaming with no sendable input, show only Stop; once the user enters
 * sendable text (or attaches files outside `/side`), the primary control becomes
 * Send (a steer that never interrupts). The running state itself never leaves:
 * see `shouldShowComposerRunningIndicator`.
 */
export function resolveComposerPrimaryControl(params: {
  isStreaming: boolean;
  value: string;
  hasAttachments: boolean;
}): ComposerPrimaryControl {
  const trimmed = params.value.trim();
  let hasInput = false;
  if (hasLeadingSideToken(trimmed)) {
    hasInput = stripLeadingSideToken(trimmed).trim().length > 0;
  } else if (hasLeadingPlanToken(trimmed)) {
    hasInput =
      stripLeadingPlanToken(trimmed).trim().length > 0 || params.hasAttachments;
  } else {
    hasInput = trimmed.length > 0 || params.hasAttachments;
  }
  return params.isStreaming && !hasInput ? "stop" : "send";
}

/**
 * A turn is running and the primary control is Send (the user is typing a steer): the pixel
 * loader sits beside Send, so the composer always shows the turn is live (TON-138: with text
 * typed it used to look idle). Clearing the input brings Stop back.
 */
export function shouldShowComposerRunningIndicator(params: {
  isStreaming: boolean;
  primaryControl: ComposerPrimaryControl;
}): boolean {
  return params.isStreaming && params.primaryControl === "send";
}

/**
 * Decide what Enter / Send should do directly from the editable text.
 * `/side <question>` (or `/btw <question>`) always routes to `side`, opening a side chat
 * (even while streaming).
 * `/plan <prompt>` routes to `submit` (or `steer`) with `planMode: true` and
 * the clean prompt body.
 * Immediate commands (`/compact`, `/fast`, `/clear`) execute on exact match.
 * `value` is the whole message, pasted texts included. They keep the indentation of their first line.
 */
export function resolveComposerSubmitAction(params: {
  value: string;
  isStreaming: boolean;
  hasAttachments: boolean;
  availableSkills?: readonly SkillEntry[];
}): ComposerSubmitAction {
  const trimmed = params.value.trim();
  const availableSkills = params.availableSkills ?? [];
  const text = trimBlankLines(params.value);
  const after = (command: RegExp) => {
    const rest = text.replace(command, "");
    return /^[^\S\n]*\n/.test(rest) ? trimBlankLines(rest) : rest.trimStart();
  };

  if (hasLeadingSideToken(trimmed)) {
    const question = after(LEADING_SIDE_TOKEN_RE);
    if (!question) return { type: "none" };
    return { type: "side", question };
  }

  const outcomes = OUTCOMES_PREFIX.exec(trimmed);
  if (outcomes) {
    const rest = (outcomes[1] ?? "").trim();
    // `/outcomes new <goal>` (or `/outcomes <goal>`) goes to the captain as a message: it runs
    // the guided creation. `/outcomes` alone (or `list`) opens the Outcomes tab.
    if (!rest || /^(list|ls)$/i.test(rest)) return { type: "outcomes", goal: "" };
    const goal = rest.replace(/^new\s+/i, "").trim();
    if (!goal) return { type: "outcomes", goal: "" };
    // Marked as a command (TON-176): the transcript shows the `/outcomes new` token, the
    // captain still reads the plain "New outcome: <goal>" text.
    const kickoff = outcomeKickoffText(goal);
    const intent = "outcome_new" as const;
    if (params.isStreaming) return { type: "steer", text: kickoff, planMode: false, skills: [], intent };
    return { type: "submit", text: kickoff, planMode: false, skills: [], intent };
  }

  if (hasLeadingPlanToken(trimmed)) {
    const rest = after(LEADING_PLAN_TOKEN_RE);
    if (!rest && !params.hasAttachments) {
      return { type: "none" };
    }
    const skills = extractSkillMentions(rest, availableSkills);
    if (params.isStreaming) {
      return { type: "steer", text: rest, planMode: true, skills };
    }
    return { type: "submit", text: rest, planMode: true, skills };
  }

  if (trimmed) {
    const exactSlash = SLASH_COMMANDS.find(
      (c) =>
        c.id !== "plan" &&
        c.id !== "side" &&
        c.command === trimmed.toLowerCase(),
    );
    if (exactSlash) {
      return { type: "slash", command: exactSlash };
    }
  }

  if (!trimmed && !params.hasAttachments) {
    return { type: "none" };
  }

  const skills = extractSkillMentions(trimmed, availableSkills);
  if (params.isStreaming) {
    return { type: "steer", text, planMode: false, skills };
  }

  return { type: "submit", text, planMode: false, skills };
}
