import {
  NO_PASTED,
  boxOf,
  pastedAsText,
  trimBlankLines,
  type Draft,
  type PastedCard,
  type PastedPart,
} from "@ton618/core";
import { pasteLabel } from "./clipboard-paste-model";
import type { ComposerTextSegment } from "./composer-logic";

/** Two non-breaking figure spaces reserve exact room for the 13px clipboard icon inside the inline pill. */
export const PASTE_ICON_SLOT = "\u2007\u2007";
/** Trailing narrow no-break space gives balanced right padding inside the inline pill. */
export const PASTE_TAIL_SLOT = "\u202f";
const NBSP = "\u00a0";

export interface InlinePasteCard extends PastedCard {
  lostOnReload: boolean;
}

export interface InlinePasteToken extends InlinePasteCard {
  number: number;
  start: number;
  end: number;
  label: string;
  display: string;
}

/** Build the non-breaking inline display text for a pasted card so it aligns 1:1 with `<textarea>`. */
export function pasteTokenDisplay(
  card: Pick<InlinePasteCard, "text" | "lost">,
  number: number,
): { label: string; display: string } {
  const label = card.lost ? `Clipboard ${number} · Not kept` : pasteLabel(card.text, number);
  const display = `${PASTE_ICON_SLOT}${label.replace(/ /g, NBSP)}${PASTE_TAIL_SLOT}`;
  return { label, display };
}

/** Interleave typed text and pasted cards into a single inline display string + exact token ranges. */
export function buildPasteDisplay(
  typed: string,
  cards: readonly InlinePasteCard[],
): { display: string; tokens: InlinePasteToken[] } {
  if (cards.length === 0) return { display: typed, tokens: [] };
  let display = "";
  let typedPos = 0;
  const tokens: InlinePasteToken[] = [];
  cards.forEach((card, index) => {
    const at = Math.max(typedPos, Math.min(card.at, typed.length));
    display += typed.slice(typedPos, at);
    typedPos = at;
    const number = index + 1;
    const { label, display: tokenText } = pasteTokenDisplay(card, number);
    const start = display.length;
    display += tokenText;
    tokens.push({
      ...card,
      at,
      number,
      start,
      end: display.length,
      label,
      display: tokenText,
    });
  });
  display += typed.slice(typedPos);
  return { display, tokens };
}

/** Map an offset in `typed` to the corresponding offset in `display`. */
export function typedToDisplayOffset(
  tokens: readonly InlinePasteToken[],
  typedOffset: number,
  prefer: "before" | "after" = "after",
): number {
  let offset = typedOffset;
  for (const tok of tokens) {
    if (prefer === "after" ? tok.at <= typedOffset : tok.at < typedOffset) {
      offset += tok.display.length;
    } else {
      break;
    }
  }
  return offset;
}

/** Map an offset in `display` back to the corresponding offset in `typed`. */
export function displayToTypedOffset(
  tokens: readonly InlinePasteToken[],
  displayOffset: number,
): number {
  let removed = 0;
  for (const tok of tokens) {
    if (displayOffset <= tok.start) break;
    if (displayOffset < tok.end) return tok.at;
    removed += tok.display.length;
  }
  return Math.max(0, displayOffset - removed);
}

function buildDraftFrom(typed: string, cards: readonly PastedCard[]): Draft {
  if (cards.length === 0) return { text: typed, pasted: NO_PASTED };
  let text = "";
  let end = 0;
  const pasted = cards.map(({ id, at, text: part, lost }): PastedPart => {
    const clamped = Math.max(end, Math.min(at, typed.length));
    text += typed.slice(end, clamped);
    end = clamped;
    const start = text.length;
    text += part;
    return { id, start, length: part.length, ...(lost && { lost }) };
  });
  return { text: text + typed.slice(end), pasted };
}

function changeBetween(before: string, after: string, caret?: number) {
  const shorter = Math.min(before.length, after.length);
  let same = 0;
  const matchEnd = (most: number) => {
    while (
      same < most &&
      before.charCodeAt(before.length - 1 - same) ===
        after.charCodeAt(after.length - 1 - same)
    ) {
      same += 1;
    }
  };
  if (caret !== undefined) matchEnd(Math.min(shorter, after.length - caret));
  let from = 0;
  while (from < shorter - same && before.charCodeAt(from) === after.charCodeAt(from)) {
    from += 1;
  }
  if (caret === undefined) matchEnd(shorter - from);
  return { from, to: before.length - same, end: after.length - same };
}

/**
 * Reconcile an edit made to the textarea's inline `display` string back into the underlying `Draft`.
 * Tokens completely outside the edited range survive at their new positions; any token overlapped
 * by a deletion or replacement is dropped cleanly.
 */
export function reconcilePasteDisplayEdit(
  draft: Draft,
  prevDisplay: string,
  prevTokens: readonly InlinePasteToken[],
  nextDisplay: string,
  nextCaret?: number,
): Draft {
  if (prevTokens.length === 0) return { text: nextDisplay, pasted: NO_PASTED };
  const { from, to, end } = changeBetween(prevDisplay, nextDisplay, nextCaret);
  const delta = end - to;
  const surviving: Array<{ token: InlinePasteToken; start: number; end: number }> = [];
  for (const tok of prevTokens) {
    if (tok.end <= from) {
      surviving.push({ token: tok, start: tok.start, end: tok.end });
    } else if (tok.start >= to) {
      surviving.push({ token: tok, start: tok.start + delta, end: tok.end + delta });
    }
  }
  let nextTyped = "";
  let cursor = 0;
  const nextCards: PastedCard[] = [];
  for (const { token, start, end: spanEnd } of surviving) {
    nextTyped += nextDisplay.slice(cursor, start);
    nextCards.push({
      id: token.id,
      at: nextTyped.length,
      text: token.text,
      ...(token.lost && { lost: token.lost }),
    });
    cursor = spanEnd;
  }
  nextTyped += nextDisplay.slice(cursor);
  return buildDraftFrom(nextTyped, nextCards);
}

function fingerprint(text: string): string {
  const own = trimBlankLines(text);
  let hash = 0;
  for (let i = 0; i < own.length; i += 1) {
    hash = (Math.imul(hash, 31) + own.charCodeAt(i)) | 0;
  }
  return `${own.length}:${hash}`;
}

/**
 * Insert a large paste inline at `[selStart, selEnd)` in the display string.
 * Replaces any selected text/tokens cleanly, restores a matching lost paste in place, and returns
 * the updated `Draft` plus the display caret position immediately after the inserted pill.
 */
export function pasteAtDisplayRange(
  draft: Draft,
  prevDisplay: string,
  prevTokens: readonly InlinePasteToken[],
  selStart: number,
  selEnd: number,
  pastedText: string,
  makeId: () => string,
): { draft: Draft; caretAfter: number } {
  const start = Math.max(0, Math.min(selStart, prevDisplay.length));
  const end = Math.max(start, Math.min(selEnd, prevDisplay.length));

  // First check whether this exact text restores a lost paste (matching pasteInDraft semantics).
  const box = boxOf(draft);
  if (start === end && box.cards.some((c) => c.lost)) {
    const print = fingerprint(pastedText);
    const missingIdx = box.cards.findIndex((c) => c.lost && c.lost === print);
    if (missingIdx !== -1) {
      const restored = box.cards.map((c, idx) =>
        idx === missingIdx ? { ...c, text: pastedText, lost: undefined } : c,
      );
      const nextDraft = buildDraftFrom(box.typed, restored);
      const rebuilt = buildPasteDisplay(
        box.typed,
        restored.map((c) => ({ ...c, lostOnReload: false })),
      );
      return { draft: nextDraft, caretAfter: rebuilt.tokens[missingIdx]!.end };
    }
  }

  // Delete any selected range [start, end) first.
  const baseDraft =
    start !== end
      ? reconcilePasteDisplayEdit(
          draft,
          prevDisplay,
          prevTokens,
          `${prevDisplay.slice(0, start)}${prevDisplay.slice(end)}`,
          start,
        )
      : draft;

  const baseBox = boxOf(baseDraft);
  const baseTokens = buildPasteDisplay(
    baseBox.typed,
    baseBox.cards.map((c) => ({ ...c, lostOnReload: false })),
  ).tokens;

  const typedAt = displayToTypedOffset(baseTokens, start);
  // Insert before the first token starting at or after `start`, preserving exact cursor order
  // even when two paste tokens sit back-to-back with no typed characters between them.
  const insertIdx = baseTokens.findIndex((t) => t.start >= start);
  const nextCards = [...baseBox.cards];
  const newCard: PastedCard = { id: makeId(), at: typedAt, text: pastedText };
  const targetIdx = insertIdx === -1 ? nextCards.length : insertIdx;
  nextCards.splice(targetIdx, 0, newCard);

  const nextDraft = buildDraftFrom(baseBox.typed, nextCards);
  const rebuilt = buildPasteDisplay(
    baseBox.typed,
    nextCards.map((c) => ({ ...c, lostOnReload: false })),
  );
  return {
    draft: nextDraft,
    caretAfter: rebuilt.tokens[targetIdx]!.end,
  };
}

/** Expand a paste token back into plain text at its exact place and return the caret offset after it. */
export function expandPasteInDraft(
  draft: Draft,
  id: string,
): { draft: Draft; caretAfter: number } {
  const before = boxOf(draft);
  const target = before.cards.find((c) => c.id === id);
  const expanded = pastedAsText(draft, id);
  if (!target) return { draft: expanded, caretAfter: boxOf(expanded).typed.length };
  const after = boxOf(expanded);
  const rebuilt = buildPasteDisplay(
    after.typed,
    after.cards.map((c) => ({ ...c, lostOnReload: false })),
  );
  const expandedText = trimBlankLines(target.text);
  const foundAt = after.typed.indexOf(expandedText, Math.max(0, target.at));
  const typedEnd = foundAt !== -1 ? foundAt + expandedText.length : after.typed.length;
  return {
    draft: expanded,
    caretAfter: typedToDisplayOffset(rebuilt.tokens, typedEnd, "before"),
  };
}

/** Split plain-text segments on exact inline paste token ranges without regex ambiguity. */
export function splitPasteSegments(
  segments: readonly ComposerTextSegment[],
  tokens: readonly InlinePasteToken[],
): ComposerTextSegment[] {
  if (tokens.length === 0) return [...segments];
  const out: ComposerTextSegment[] = [];
  for (const seg of segments) {
    if (seg.kind !== "text") {
      out.push(seg);
      continue;
    }
    const overlapping = tokens.filter((t) => t.start >= seg.start && t.end <= seg.end);
    if (overlapping.length === 0) {
      out.push(seg);
      continue;
    }
    let cursor = seg.start;
    for (const tok of overlapping) {
      if (tok.start > cursor) {
        out.push({
          kind: "text",
          text: seg.text.slice(cursor - seg.start, tok.start - seg.start),
          start: cursor,
          end: tok.start,
        });
      }
      out.push({
        kind: "paste",
        text: tok.display,
        pasteId: tok.id,
        number: tok.number,
        label: tok.label,
        lost: Boolean(tok.lost),
        lostOnReload: tok.lostOnReload,
        start: tok.start,
        end: tok.end,
      });
      cursor = tok.end;
    }
    if (cursor < seg.end) {
      out.push({
        kind: "text",
        text: seg.text.slice(cursor - seg.start),
        start: cursor,
        end: seg.end,
      });
    }
  }
  return out;
}
