import { newId } from "../platform/new-id";

/**
 * A large paste shown as a card in the composer (TON-220). The pasted text is an ordinary part of
 * the draft's text, at the place where it was pasted, and this marks that part. The text box shows
 * the rest: what was typed.
 */
export interface PastedPart {
  id: string;
  start: number;
  length: number;
  /** The text was too large to be stored, and the part says so. This recognizes it when pasted again. */
  lost?: string;
}

export interface Draft {
  text: string;
  pasted: readonly PastedPart[];
}

export const NO_PASTED: readonly PastedPart[] = [];

/** Safari gives the whole app about 2.5 million characters of localStorage; both fit in there. */
export const MAX_STORED_DRAFT_CHARS = 1_000_000;
export const MAX_STORED_QUEUE_CHARS = 500_000;

/** A pasted part with its text, and its place in the text box. */
export interface PastedCard {
  id: string;
  at: number;
  text: string;
  lost?: string;
}

/** A draft as the composer shows it: the text box, and the cards. */
export function boxOf({ text, pasted }: Draft): { typed: string; cards: PastedCard[] } {
  let typed = "";
  let end = 0;
  const cards = pasted.map(({ id, start, length, lost }) => {
    typed += text.slice(end, start);
    end = start + length;
    return { id, at: typed.length, text: text.slice(start, end), lost };
  });
  return { typed: typed + text.slice(end), cards };
}

const lostText = (chars: number) =>
  `[A pasted text of ${chars.toLocaleString("en-US")} characters was not kept]`;

function draftFrom(typed: string, cards: readonly PastedCard[]): Draft {
  let text = "";
  let end = 0;
  const pasted = cards.map(({ id, at, text: part, lost }): PastedPart => {
    text += typed.slice(end, at);
    end = at;
    const start = text.length;
    text += part;
    return { id, start, length: part.length, ...(lost && { lost }) };
  });
  return { text: text + typed.slice(end), pasted };
}

/**
 * The one place where two texts differ: `[from, to)` of `before` became `[from, end)` of `after`. The
 * texts alone can leave it open where that was; nothing behind `caret` in `after` was changed.
 */
function changeBetween(before: string, after: string, caret?: number) {
  const shorter = Math.min(before.length, after.length);
  let same = 0;
  const matchEnd = (most: number) => {
    while (same < most && before.charCodeAt(before.length - 1 - same) === after.charCodeAt(after.length - 1 - same)) same += 1;
  };
  if (caret !== undefined) matchEnd(Math.min(shorter, after.length - caret));
  let from = 0;
  while (from < shorter - same && before.charCodeAt(from) === after.charCodeAt(from)) from += 1;
  if (caret === undefined) matchEnd(shorter - from);
  return { from, to: before.length - same, end: after.length - same };
}

/** The draft after its text box changed. Text typed right where a card sits goes in front of it. */
export function typeInDraft(draft: Draft, typed: string, caret?: number): Draft {
  if (draft.pasted.length === 0) return { text: typed, pasted: NO_PASTED };
  const box = boxOf(draft);
  const { from, to, end } = changeBetween(box.typed, typed, caret);
  const move = (at: number) => (at < from ? at : at >= to ? at + end - to : end);
  return draftFrom(typed, box.cards.map((card) => ({ ...card, at: move(card.at) })));
}

/** The marks of `draft` after its whole text was changed to `text` in one place. */
export function movePasted(draft: Draft, text: string, caret?: number): readonly PastedPart[] {
  if (draft.pasted.length === 0) return NO_PASTED;
  const { from, to, end } = changeBetween(draft.text, text, caret);
  return draft.pasted.flatMap((part) => {
    const stop = part.start + part.length;
    const start = part.start < from ? part.start : part.start >= to ? part.start + end - to : end;
    const length = (stop <= from ? stop : stop > to ? stop + end - to : from) - start;
    return length > 0 ? [{ ...part, start, length }] : [];
  });
}

/** The draft with all of its typed text rewritten by `change` (e.g. mentions in their sent form). */
export function mapTyped(draft: Draft, change: (typed: string) => string): Draft {
  if (draft.pasted.length === 0) return { text: change(draft.text), pasted: NO_PASTED };
  const { typed, cards } = boxOf(draft);
  return draftFrom(
    change(typed),
    cards.map((card) => ({ ...card, at: change(typed.slice(0, card.at)).length })),
  );
}

/** Adds a card at `at` in the text box. The same text pasted again fills the place it is missing. */
export function pasteInDraft(draft: Draft, at: number, text: string): Draft {
  const { typed, cards } = boxOf(draft);
  const print = cards.some((card) => card.lost) && fingerprint(text);
  const missing = cards.find((card) => card.lost && card.lost === print);
  if (missing) {
    return draftFrom(typed, cards.map((card) => (card === missing ? { ...card, text, lost: undefined } : card)));
  }
  const next = cards.findIndex((card) => card.at > at);
  cards.splice(next === -1 ? cards.length : next, 0, { id: newId(), at, text });
  return draftFrom(typed, cards);
}

export function removePasted(draft: Draft, id: string): Draft {
  const { typed, cards } = boxOf(draft);
  return draftFrom(typed, cards.filter((card) => card.id !== id));
}

/** Moves cards that sit in front of `at` in the text box to `at`. */
export function cardsBehind(draft: Draft, at: number): Draft {
  const { typed, cards } = boxOf(draft);
  return draftFrom(typed, cards.map((card) => (card.at < at ? { ...card, at } : card)));
}

const withoutBlankStart = (text: string) =>
  text.slice(text.lastIndexOf("\n", text.length - text.trimStart().length) + 1);

function withoutBlankEnd(text: string): string {
  const end = text.indexOf("\n", text.trimEnd().length);
  return end === -1 ? text : text.slice(0, end);
}

/** `text` without the blank lines at its start and end. The first line keeps its indentation. */
export function trimBlankLines(text: string): string {
  return text.trim() ? withoutBlankEnd(withoutBlankStart(text)) : "";
}

/** Tells a text apart from others, whatever blank lines are around it. */
function fingerprint(text: string): string {
  const own = trimBlankLines(text);
  let hash = 0;
  for (let i = 0; i < own.length; i += 1) hash = (Math.imul(hash, 31) + own.charCodeAt(i)) | 0;
  return `${own.length}:${hash}`;
}

/**
 * The message a draft sends: a blank line around every pasted text, which is not changed itself.
 * Only blank lines around the whole message are dropped.
 */
export function messageOf(draft: Draft): Draft {
  if (draft.pasted.length === 0) return { text: trimBlankLines(draft.text).trimEnd(), pasted: NO_PASTED };
  const { typed, cards } = boxOf(draft);
  const pieces: Array<{ text: string; card?: PastedCard }> = [];
  let end = 0;
  for (const card of [...cards, undefined]) {
    const written = typed.slice(end, card?.at);
    const startsLine = end === 0 || /^[^\S\n]*\n/.test(written);
    const between = (startsLine ? withoutBlankStart(written) : written.trimStart()).trimEnd();
    if (between) pieces.push({ text: between });
    if (card) pieces.push({ text: card.text, card });
    end = card?.at ?? end;
  }
  let text = "";
  const pasted: PastedPart[] = [];
  pieces.forEach((piece, i) => {
    let part = piece.text;
    if (i === 0) part = withoutBlankStart(part);
    if (i === pieces.length - 1) part = withoutBlankEnd(part);
    if (i > 0) text += "\n\n";
    if (piece.card) {
      const { id, lost } = piece.card;
      pasted.push({ id, start: text.length, length: part.length, ...(lost && { lost }) });
    }
    text += part;
  });
  return { text, pasted };
}

/** Messages as one, in order, a blank line between each. */
export function joinMessages(messages: readonly { text: string; pasted?: readonly PastedPart[] }[]): Draft {
  let text = "";
  const pasted: PastedPart[] = [];
  for (const message of messages) {
    if (!message.text.trim()) continue;
    if (text) text += "\n\n";
    for (const part of message.pasted ?? []) pasted.push({ ...part, start: part.start + text.length });
    text += message.text;
  }
  return { text, pasted };
}

/** A message as a draft again: the blank lines `messageOf` put in front of a card are not shown. */
function draftOfMessage(message: Draft): Draft {
  const { typed, cards } = boxOf(message);
  let box = "";
  let end = 0;
  const gap = (to?: number) => {
    const text = typed.slice(end, to);
    return box ? text : text.replace(/^\n\n/, "");
  };
  const moved = cards.map((card) => {
    box += gap(card.at).replace(/\n\n$/, "");
    end = card.at;
    return { ...card, at: box.length };
  });
  return draftFrom(box + gap(), moved);
}

/** Shows a card's text in the text box, at its place. */
export function pastedAsText(draft: Draft, id: string): Draft {
  const message = messageOf(draft);
  return draftOfMessage({ ...message, pasted: message.pasted.filter((part) => part.id !== id) });
}

/**
 * A message that was not sent, in front of what is in the composer now. Putting the same one back
 * twice adds nothing.
 */
export function putInFront(restored: Draft, current: Draft): Draft {
  const front = messageOf(restored);
  const now = messageOf(current);
  if (!now.text) return restored.pasted.length > 0 ? draftOfMessage(restored) : restored;
  if (!front.text || now.text === front.text || now.text.startsWith(`${front.text}\n\n`)) return current;
  return draftOfMessage(joinMessages([front, now]));
}

/**
 * Drafts as they are stored. Typed text is always kept, whatever its size, and so is a pasted text that is
 * `stored` already (by id). A new one is kept if all of it fits into `limit` characters, those of the last
 * drafts first; words that say how much is missing stand for any other.
 */
export function storable(drafts: readonly Draft[], limit: number, stored: ReadonlySet<string> = new Set()): Draft[] {
  const parts = drafts.flatMap((draft) => [...draft.pasted].reverse()).reverse();
  const isNew = (part: PastedPart) => !part.lost && !stored.has(part.id);
  const chars = (list: readonly { length: number }[]) => list.reduce((sum, { length }) => sum + length, 0);
  let left = limit - chars(drafts.map((draft) => draft.text)) + chars(parts.filter(isNew));
  const missing = new Set<PastedPart>();
  for (const part of parts.filter(isNew)) {
    if (part.length <= left) left -= part.length;
    else missing.add(part);
  }
  return drafts.map((draft) => {
    if (!draft.pasted.some((part) => missing.has(part))) return draft;
    const { typed, cards } = boxOf(draft);
    return draftFrom(typed, cards.map((card, i) =>
      missing.has(draft.pasted[i]!) ? { ...card, text: lostText(card.text.length), lost: fingerprint(card.text) } : card,
    ));
  });
}

/**
 * What is left of `now` after `sent` went out: what was typed or pasted meanwhile. If the sent text
 * itself was changed, all of it stays.
 */
export function withoutSent(now: Draft, sent: Draft): Draft {
  const rest = sent.pasted.reduce((draft, part) => removePasted(draft, part.id), now);
  const { typed } = boxOf(rest);
  const gone = boxOf(sent).typed;
  const added = typed.slice(gone.length);
  if (!typed.startsWith(gone) || (gone && /^\S/.test(added))) return rest;
  return typeInDraft(rest, added.trimStart(), 0);
}

/** A pasted text is missing: the draft must not be sent like this. */
export function isIncomplete(pasted: readonly PastedPart[] | undefined): boolean {
  return Boolean(pasted?.some((part) => part.lost));
}
