import * as React from "react";
import {
  NO_PASTED,
  boxOf,
  cardsBehind,
  draftAt,
  isIncomplete,
  mapTyped,
  newId,
  removePasted,
  useComposerStore,
  useDraftSaving,
  type Draft,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { isPlainPasteKey, largePasteText } from "./clipboard-paste-model";
import { commandEnd, hasLeadingPlanToken, stripLeadingPlanToken } from "./composer-logic";
import {
  buildPasteDisplay,
  expandPasteInDraft,
  pasteAtDisplayRange,
  reconcilePasteDisplayEdit,
} from "./paste-tokens";

/** A command the text box shows in front opens the message, wherever a card sits. */
export const inOrder = (draft: Draft): Draft => cardsBehind(draft, commandEnd(boxOf(draft).typed));

/** The draft at `draftKey`: its inline display text, typed text, and inline paste tokens (TON-220, TON-609). */
export function usePastedDraft(
  draftKey: string | null | undefined,
  /** Runs before a card is added, removed or shown as text (e.g. to hold a queued send). */
  onEdit?: () => void,
) {
  const text = useComposerStore((s) => (draftKey && s.draftsByThread[draftKey]) || "");
  const pasted = useComposerStore((s) => (draftKey && s.pastedByThread[draftKey]) || NO_PASTED);
  const draft = React.useMemo<Draft>(() => ({ text, pasted }), [text, pasted]);
  const lost = useDraftSaving((s) =>
    pasted
      .filter((part) => s.lost.has(part.id))
      .map((part) => part.id)
      .join(),
  );
  const { typed, cards, display, pasteTokens } = React.useMemo(() => {
    const box = boxOf(draft);
    const ids = new Set(lost ? lost.split(",") : []);
    const annotated = box.cards.map((card) => ({ ...card, lostOnReload: ids.has(card.id) }));
    const built = buildPasteDisplay(box.typed, annotated);
    return { typed: box.typed, cards: annotated, display: built.display, pasteTokens: built.tokens };
  }, [draft, lost]);
  const unsaved = useDraftSaving((s) => text !== "" && s.refused.has(draftKey!));

  const edit = React.useCallback(
    (change: (draft: Draft) => Draft) => {
      if (draftKey) useComposerStore.getState().editDraft(draftKey, change);
    },
    [draftKey],
  );
  const onEditRef = React.useRef(onEdit);
  onEditRef.current = onEdit;
  // A chip edit has no native textarea undo entry. Only intercept undo while this
  // exact edit is still current. Typing, switching threads or sending invalidates it.
  const lastEdit = React.useRef<{ key: typeof draftKey; before: Draft; after: Draft } | null>(null);
  React.useEffect(() => {
    const step = lastEdit.current;
    if (step && (step.key !== draftKey || step.after.text !== text || step.after.pasted !== pasted)) {
      lastEdit.current = null;
    }
  }, [draftKey, text, pasted]);
  const editCards = React.useCallback(
    (change: (draft: Draft) => Draft) => {
      onEditRef.current?.();
      edit((before) => {
        const after = change(before);
        lastEdit.current = {
          key: draftKey,
          before,
          after: after.pasted.length ? after : { ...after, pasted: NO_PASTED },
        };
        return after;
      });
    },
    [draftKey, edit],
  );

  // Keep latest display/tokens in a ref so callbacks called from rapid events stay exact.
  const latestRef = React.useRef({ display, pasteTokens });
  latestRef.current = { display, pasteTokens };

  /** The last key pressed was "paste as plain text". Its paste event comes right after it. */
  const plainPasteRef = React.useRef(false);

  return {
    draft,
    typed,
    cards,
    /** Textarea value with inline clipboard paste tokens embedded at their exact positions. */
    display,
    /** Exact inline paste token spans inside `display`. */
    pasteTokens,
    /** The browser refused to save this draft. */
    unsaved,
    edit,
    /** Reconcile a textarea edit against the current inline paste tokens. */
    setDisplay: React.useCallback(
      (nextDisplay: string, caret?: number) => {
        const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
        edit((d) => reconcilePasteDisplayEdit(d, prevDisplay, prevTokens, nextDisplay, caret));
      },
      [edit],
    ),
    /** Remove an inline paste token; returns the display caret position where the token sat. */
    removeCard: React.useCallback(
      (id: string): number => {
        const tok = latestRef.current.pasteTokens.find((t) => t.id === id);
        const caretAfter = tok ? tok.start : 0;
        editCards((d) => removePasted(d, id));
        return caretAfter;
      },
      [editCards],
    ),
    /** Expand an inline paste token back into plain text at its exact place; returns caret offset. */
    showAsText: React.useCallback(
      (id: string): number => {
        let caretAfter = 0;
        editCards((d) => {
          const res = expandPasteInDraft(inOrder(d), id);
          caretAfter = res.caretAfter;
          return res.draft;
        });
        return caretAfter;
      },
      [editCards],
    ),
    /** False, with a message, while a pasted text is missing: it must never be left out silently. */
    checkComplete: (): boolean => {
      if (!isIncomplete(pasted)) return true;
      toast.error("A pasted text was not kept. Paste it again or remove its token.");
      return false;
    },
    onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => {
      plainPasteRef.current = isPlainPasteKey(event);
      const step = lastEdit.current;
      if (
        step &&
        step.key === draftKey &&
        step.after.text === text &&
        step.after.pasted === pasted &&
        !event.nativeEvent.isComposing &&
        event.keyCode !== 229 &&
        !event.shiftKey &&
        (event.ctrlKey || event.metaKey) &&
        event.key.toLowerCase() === "z"
      ) {
        event.preventDefault();
        lastEdit.current = null;
        onEditRef.current?.();
        edit(() => step.before);
      }
    },
    /**
     * Handles large text pastes by inserting an inline clipboard token at the exact cursor or
     * selection range. Returns the new display caret offset when intercepted, or `undefined`.
     */
    onPaste: (event: React.ClipboardEvent<HTMLTextAreaElement>): number | undefined => {
      const plain = plainPasteRef.current;
      plainPasteRef.current = false;
      const { selectionStart, selectionEnd } = event.currentTarget;
      if (plain || !draftKey) return undefined;
      const large = largePasteText(event.clipboardData);
      if (large === undefined) return undefined;
      event.preventDefault();
      const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
      let caretAfter = selectionStart;
      editCards((d) => {
        const res = pasteAtDisplayRange(
          d,
          prevDisplay,
          prevTokens,
          selectionStart,
          selectionEnd,
          large,
          newId,
        );
        caretAfter = res.caretAfter;
        return res.draft;
      });
      return caretAfter;
    },
  };
}

/** Takes a leftover `/plan` out of a composer. The rest of its draft stays. */
export function exitPlanDraft(threadId: string): void {
  const composer = useComposerStore.getState();
  if (!hasLeadingPlanToken(boxOf(draftAt(composer, threadId)).typed)) return;
  composer.editDraft(threadId, (draft) => mapTyped(draft, stripLeadingPlanToken));
  if (!useComposerStore.getState().draftsByThread[threadId]?.trim()) composer.clearDraft(threadId);
}

/**
 * Focuses a controlled textarea and places its caret synchronously inside `useLayoutEffect` after
 * `value` commits (avoiding `requestAnimationFrame` races when a user types right after a paste).
 */
export function useInputCaret(
  inputRef: React.RefObject<HTMLTextAreaElement | null>,
  value: string,
  options?: { onCaret?: (pos: number) => void; scrollToBottom?: boolean },
) {
  const pendingRef = React.useRef<number | null>(null);
  const optsRef = React.useRef(options);
  optsRef.current = options;

  const focusAt = React.useCallback(
    (pos: number) => {
      pendingRef.current = pos;
      const el = inputRef.current;
      if (!el) return;
      el.focus();
      if (el.value.length >= pos) {
        el.setSelectionRange(pos, pos);
        optsRef.current?.onCaret?.(pos);
      }
    },
    [inputRef],
  );

  const clearPending = React.useCallback(() => {
    pendingRef.current = null;
  }, []);

  React.useLayoutEffect(() => {
    const pos = pendingRef.current;
    if (pos === null) return;
    pendingRef.current = null;
    const el = inputRef.current;
    if (!el) return;
    el.focus();
    const clamped = Math.min(pos, el.value.length);
    el.setSelectionRange(clamped, clamped);
    optsRef.current?.onCaret?.(clamped);
    if (optsRef.current?.scrollToBottom) el.scrollTop = el.scrollHeight;
  }, [value, inputRef]);

  return { focusAt, clearPending };
}
