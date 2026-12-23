import type { TurnAttachment } from "@ton618/core";

/**
 * @-mention tokens (TON-186).
 *
 * A mention has three written forms:
 * - wire: what the message carries and the agent reads, `@captain:ton618`, `@thread:TH-74`,
 *   `@issue:TON-57`, `@pr:37`, `@person:ada`, `@file:src/app.ts`. The prefix tells the model
 *   what the token is; the attachment's `token` field holds it (without `@`).
 * - display: what the composer's text holds while drafting, `@` + a figure space + the name
 *   (`@ ton618`). The figure space keeps room for the avatar or icon drawn over it, and names
 *   use no-break spaces, so the token never wraps and the prefix is never shown.
 * - legacy: messages sent before TON-186 wrote `@TH-74`, `@Ada-Lovelace`, `@src/app.ts`.
 */

/** Holds the icon's room in the composer text: a non-breaking space as wide as a digit. */
export const MENTION_ICON_SLOT = " ";
const NBSP = " ";
const DISPLAY_TITLE_MAX = 32;

/** Kinds written with a `kind:` prefix, keyed by the prefix (`file` is the `mention` kind). */
export const MENTION_PREFIX_KINDS: Readonly<Record<string, string>> = {
  captain: "captain",
  thread: "thread",
  issue: "issue",
  pr: "pr",
  person: "person",
  file: "mention",
  device: "device",
  subagent: "subagent",
};

/**
 * Attachment kinds that are @-mentions (files, threads, captains, people...): they live inline
 * in the text and never render as an attachment card. Only real files and images are cards.
 */
export function isMentionAttachmentKind(kind: string): boolean {
  switch (kind) {
    case "mention":
    case "thread":
    case "issue":
    case "pr":
    case "captain":
    case "person":
    case "device":
    case "subagent":
    case "flow":
    case "outcome":
      return true;
  }
  return false;
}

/** True for attachments shown as a file card above a message (not images, skills or mentions). */
export function isFileCardAttachment(att: TurnAttachment): boolean {
  if (att.kind === "clipboard" || att.kind === "quote" || att.kind === "drive" || att.kind === "skill" || isMentionAttachmentKind(att.kind)) return false;
  return !(att.kind === "image" && att.dataUrl);
}

/** Lowercase, readable slug of a name: letters and digits kept (any script), the rest dashed. */
export function mentionSlug(name: string): string {
  return name
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, "-")
    .replace(/^-+|-+$/g, "");
}

/** `https://github.com/o/r/pull/37` → 37. */
export function prNumberFromUrl(url: string | undefined): number | undefined {
  const m = /\/pull\/(\d+)/.exec(url ?? "");
  return m ? Number(m[1]) : undefined;
}

/** The entity id an attachment id carries (`captain:<id>` → `<id>`). */
export function mentionEntityId(att: Pick<TurnAttachment, "id">): string | undefined {
  const i = att.id.indexOf(":");
  return i > 0 && i < att.id.length - 1 ? att.id.slice(i + 1) : undefined;
}

/** Wire token (without `@`) for a mention attachment: its `token`, or one derived from it. */
export function mentionWireToken(att: TurnAttachment): string {
  const own = att.token?.trim();
  if (own) return own;
  const ref = (att.ref ?? "").trim();
  const name = (att.name ?? "").trim();
  switch (att.kind) {
    case "captain":
      return `captain:${mentionSlug(name) || ref || "captain"}`;
    case "thread":
      return `thread:${ref || mentionSlug(name) || "thread"}`;
    case "issue":
      return `issue:${ref || mentionSlug(name) || "issue"}`;
    case "pr": {
      const n = prNumberFromUrl(ref) ?? /#(\d+)$/.exec(name)?.[1];
      return `pr:${n ?? (name.replace(/\s+/g, "") || "pr")}`;
    }
    case "person": {
      const local = ref.includes("@") ? ref.slice(0, ref.indexOf("@")) : ref;
      return `person:${local || mentionSlug(name) || "someone"}`;
    }
    case "mention":
      return `file:${(att.path || name).trim()}`;
    case "device":
      return `device:${mentionSlug(name) || ref || "device"}`;
    case "subagent":
      return `subagent:${mentionSlug(name) || ref || "subagent"}`;
  }
  return name.replace(/\s+/g, "-");
}

/** The attachment with its wire token filled in. */
export function withMentionToken(att: TurnAttachment): TurnAttachment {
  return { ...att, token: mentionWireToken(att) };
}

/** The `@token` an attachment was inserted as before TON-186 (file path, code or dashed name). */
export function legacyMentionToken(att: TurnAttachment): string {
  if (att.kind === "mention") return (att.path || att.name || "").trim();
  if (att.kind === "pr") return (att.name || "").replace(/\s+/g, "");
  if (att.kind === "thread" || att.kind === "captain" || att.kind === "issue") {
    const ref = (att.ref || "").trim();
    if (/^[A-Z][A-Z0-9]*-\d+$/i.test(ref)) return ref;
  }
  return (att.name || "").trim().replace(/\s+/g, "-");
}

function noBreak(text: string): string {
  return text.trim().replace(/\s+/g, NBSP);
}

function capTitle(title: string): string {
  const t = title.trim();
  return t.length > DISPLAY_TITLE_MAX ? `${t.slice(0, DISPLAY_TITLE_MAX - 1).trimEnd()}…` : t;
}

/** What the composer shows after the icon: the name (a thread: its code, then its title). */
export function mentionDisplayLabel(att: TurnAttachment): string {
  const ref = (att.ref ?? "").trim();
  const name = (att.name ?? "").trim();
  switch (att.kind) {
    case "thread": {
      const title = name && name !== ref ? noBreak(capTitle(name)) : "";
      if (!ref) return title || "Thread";
      return title ? `${ref}${NBSP}${title}` : ref;
    }
    case "issue":
      return ref || noBreak(name) || "Issue";
    case "pr":
      return name.replace(/\s+/g, "") || `#${prNumberFromUrl(ref) ?? ""}`;
    case "mention":
      return (att.path || name).trim().replace(/\s+/g, NBSP);
  }
  return noBreak(name) || mentionWireToken(att).replace(/^[a-z]+:/, "");
}

/** The composer form of a mention: `@`, the icon slot, then the label. */
export function mentionDisplayText(att: TurnAttachment): string {
  return `@${MENTION_ICON_SLOT}${mentionDisplayLabel(att)}`;
}

/** A known mention string (`@...`) and what it points at. */
export interface MentionKeyInfo {
  kind: string;
  attachmentId?: string;
}

/**
 * Mention strings and what they point at. Two mentions can read the same ("Ops" the captain and
 * "Ops" the person): such a string lists every attachment, in the order they were added, and
 * its occurrences in the text map to them in that order.
 */
export type MentionKeyMap = ReadonlyMap<string, readonly MentionKeyInfo[]>;

function addKey(map: Map<string, MentionKeyInfo[]>, key: string, info: MentionKeyInfo): void {
  const list = map.get(key);
  if (!list) map.set(key, [info]);
  else if (!list.some((x) => x.attachmentId === info.attachmentId)) list.push(info);
}

/**
 * Mention strings to recognize in text, keyed by the full text including `@`:
 * - `message`: the wire form, and the legacy form for attachments sent before tokens existed;
 * - `composer`: the display form only (what the composer draws as a chip);
 * - `any`: all three (to tell whether a mention is still in the text).
 */
export function mentionKeyMap(
  attachments: readonly TurnAttachment[] | undefined,
  mode: "message" | "composer" | "any",
): Map<string, MentionKeyInfo[]> {
  const map = new Map<string, MentionKeyInfo[]>();
  for (const att of attachments ?? []) {
    if (!isMentionAttachmentKind(att.kind)) continue;
    const info: MentionKeyInfo = { kind: att.kind, attachmentId: att.id };
    if (mode !== "composer") {
      addKey(map, `@${mentionWireToken(att)}`, info);
      if (!att.token || mode === "any") {
        const legacy = legacyMentionToken(att);
        if (legacy) addKey(map, `@${legacy}`, info);
      }
    }
    if (mode !== "message") addKey(map, mentionDisplayText(att), info);
  }
  return map;
}

/** One recognized mention in a string. */
export interface MentionMatch {
  start: number;
  end: number;
  text: string;
  kind: string;
  attachmentId?: string;
}

/** `@` starts a mention unless it sits inside a word or an email (`a@b.com`). */
function isMentionStart(text: string, at: number): boolean {
  if (at === 0) return true;
  return !/[A-Za-z0-9_.+-]/.test(text[at - 1] ?? "");
}

/** A composer chip (`@` + icon slot + name): one unit, whatever is typed right after it. */
function isChipKey(key: string): boolean {
  return key.startsWith(`@${MENTION_ICON_SLOT}`);
}

/**
 * A mention ends at the end, or before anything that would extend an ASCII token. A chip needs
 * no boundary: typing `-` right after it must not turn it back into text and drop the mention.
 */
function isMentionEnd(text: string, end: number, key: string): boolean {
  if (end >= text.length || isChipKey(key)) return true;
  return !/[A-Za-z0-9_\-/]/.test(text[end] ?? "");
}

const TYPED_RE = /@(captain|thread|issue|pr|person|file|device|subagent):([^\s@]+)/y;
const TRAILING_PUNCT_RE = /[.,!?;:)\]}'"…。，！？；：、）】」』]+$/u;

/**
 * Finds mentions in `text`: the longest known key at each `@`, and with `typed` also any
 * `@kind:value` written by hand (no attachment; trailing punctuation is not part of it).
 */
export function findMentions(
  text: string,
  keys: MentionKeyMap,
  options?: { typed?: boolean },
): MentionMatch[] {
  if (!text.includes("@")) return [];
  const sorted = [...keys.keys()].sort((a, b) => b.length - a.length);
  const seen = new Map<string, number>();
  const out: MentionMatch[] = [];
  let i = text.indexOf("@");
  while (i >= 0) {
    let next = i + 1;
    if (isMentionStart(text, i)) {
      const key = sorted.find((k) => text.startsWith(k, i) && isMentionEnd(text, i + k.length, k));
      if (key) {
        // The n-th occurrence of a shared string is the n-th attachment written that way.
        const infos = keys.get(key)!;
        const n = seen.get(key) ?? 0;
        seen.set(key, n + 1);
        const info = infos[Math.min(n, infos.length - 1)]!;
        out.push({ start: i, end: i + key.length, text: key, kind: info.kind, attachmentId: info.attachmentId });
        next = i + key.length;
      } else if (options?.typed) {
        TYPED_RE.lastIndex = i;
        const m = TYPED_RE.exec(text);
        if (m) {
          const value = (m[2] ?? "").replace(TRAILING_PUNCT_RE, "");
          if (value) {
            const whole = `@${m[1]}:${value}`;
            out.push({ start: i, end: i + whole.length, text: whole, kind: MENTION_PREFIX_KINDS[m[1]!]! });
            next = i + whole.length;
          }
        }
      }
    }
    i = text.indexOf("@", next);
  }
  return out;
}

/** The value after a typed prefix (`@captain:ton618` → `ton618`), or after `@` for other forms. */
export function mentionValue(text: string): string {
  const m = /^@([a-z]+):(.+)$/.exec(text);
  if (m && MENTION_PREFIX_KINDS[m[1]!]) return m[2]!;
  return text.replace(/^@/, "").replace(new RegExp(`^${MENTION_ICON_SLOT}`), "");
}

function replaceMentions(
  text: string,
  matches: readonly MentionMatch[],
  replacement: (m: MentionMatch) => string,
): string {
  if (matches.length === 0) return text;
  let out = "";
  let last = 0;
  for (const m of matches) {
    out += text.slice(last, m.start) + replacement(m);
    last = m.end;
  }
  return out + text.slice(last);
}

/**
 * Composer text → message text: every chip becomes its wire token (`@captain:ton618`). An icon
 * slot left behind by a chip whose attachment is gone (a reloaded draft) is dropped.
 */
export function toWireText(text: string, attachments: readonly TurnAttachment[] | undefined): string {
  const byId = new Map((attachments ?? []).map((a) => [a.id, a]));
  const matches = findMentions(text, mentionKeyMap(attachments, "composer"));
  const wire = replaceMentions(text, matches, (m) => {
    const att = m.attachmentId ? byId.get(m.attachmentId) : undefined;
    if (!att) return m.text;
    // `ton618` + a typed `-` would read as `@captain:ton618-`: keep the token whole.
    const glued = m.end < text.length && /[A-Za-z0-9_\-/]/.test(text[m.end] ?? "");
    return `@${mentionWireToken(att)}${glued ? " " : ""}`;
  });
  return wire.split(`@${MENTION_ICON_SLOT}`).join("@");
}

/**
 * Message text → composer text (a rewound or restored message): the wire tokens of its
 * attachments, and the old unprefixed tokens of attachments sent before tokens, become chips.
 * Chips already in the text are kept as they are (an `@TH-2` inside a chip's title is not a
 * mention), so running it again changes nothing.
 */
export function toDisplayText(text: string, attachments: readonly TurnAttachment[] | undefined): string {
  if (!text.includes("@")) return text;
  const byId = new Map((attachments ?? []).map((a) => [a.id, a]));
  const keys = mentionKeyMap(attachments, "message");
  const chips = mentionKeyMap(attachments, "composer");
  for (const [key, infos] of chips) keys.set(key, infos);
  const matches = findMentions(text, keys);
  return replaceMentions(text, matches, (m) => {
    if (isChipKey(m.text)) return m.text;
    const att = m.attachmentId ? byId.get(m.attachmentId) : undefined;
    return att ? mentionDisplayText(att) : m.text;
  });
}

/**
 * Drops mention attachments that no longer appear in `text` in any form (the user deleted them).
 * `removedId` names the chip just deleted: when another mention reads the same, that one stays.
 */
export function pruneMentionAttachments(
  text: string,
  attachments: readonly TurnAttachment[],
  removedId?: string,
): TurnAttachment[] {
  const ordered = removedId
    ? [...attachments.filter((a) => a.id !== removedId), ...attachments.filter((a) => a.id === removedId)]
    : attachments;
  const present = new Set(
    findMentions(text, mentionKeyMap(ordered, "any")).map((m) => m.attachmentId),
  );
  return attachments.filter((att) => !isMentionAttachmentKind(att.kind) || present.has(att.id));
}
