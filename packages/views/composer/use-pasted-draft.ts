import * as React from "react";
import {
  NO_PASTED,
  boxOf,
  cardsBehind,
  draftAt,
  isIncomplete,
  mapTyped,
  pasteInDraft,
  pastedAsText,
  removePasted,
  typeInDraft,
  useComposerStore,
  useDraftSaving,
  type Draft,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { isPlainPasteKey, largePasteText } from "./clipboard-paste-model";
import { commandEnd, hasLeadingPlanToken, stripLeadingPlanToken } from "./composer-logic";

/** A command the text box shows in front opens the message, wherever a card sits. */
export const inOrder = (draft: Draft): Draft => cardsBehind(draft, commandEnd(boxOf(draft).typed));

/** The draft at `draftKey`: its text box, and the large pastes shown as cards (TON-220). */
export function usePastedDraft(
  draftKey: string | null | undefined,
  /** Runs before a card is added, removed or shown as text (e.g. to hold a queued send). */
  onEdit?: () => void,
) {
  const text = useComposerStore((s) => (draftKey && s.draftsByThread[draftKey]) || "");
  const pasted = useComposerStore((s) => (draftKey && s.pastedByThread[draftKey]) || NO_PASTED);
  const draft = React.useMemo<Draft>(() => ({ text, pasted }), [text, pasted]);
  const lost = useDraftSaving((s) => pasted.filter((part) => s.lost.has(part.id)).map((part) => part.id).join());
  const { typed, cards } = React.useMemo(() => {
    const box = boxOf(draft);
    const ids = lost.split(",");
    return { ...box, cards: box.cards.map((card) => ({ ...card, lostOnReload: ids.includes(card.id) })) };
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
    if (step && (step.key !== draftKey || step.after.text !== text || step.after.pasted !== pasted)) lastEdit.current = null;
  }, [draftKey, text, pasted]);
  const editCards = React.useCallback(
    (change: (draft: Draft) => Draft) => {
      onEditRef.current?.();
      edit((before) => {
        const after = change(before);
        lastEdit.current = { key: draftKey, before, after: after.pasted.length ? after : { ...after, pasted: NO_PASTED } };
        return after;
      });
    },
    [draftKey, edit],
  );
  /** The last key pressed was "paste as plain text". Its paste event comes right after it. */
  const plainPasteRef = React.useRef(false);

  return {
    draft,
    typed,
    cards,
    /** The browser refused to save this draft. */
    unsaved,
    edit,
    /** `caret`: nothing behind it was changed. */
    setTyped: React.useCallback(
      (next: string, caret?: number) => edit((d) => typeInDraft(d, next, caret)),
      [edit],
    ),
    removeCard: React.useCallback((id: string) => editCards((d) => removePasted(d, id)), [editCards]),
    showAsText: React.useCallback((id: string) => editCards((d) => pastedAsText(inOrder(d), id)), [editCards]),
    /** False, with a message, while a pasted text is missing: it must never be left out silently. */
    checkComplete: (): boolean => {
      if (!isIncomplete(pasted)) return true;
      toast.error("A pasted text was not kept. Paste it again or remove its card.");
      return false;
    },
    onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => {
      plainPasteRef.current = isPlainPasteKey(event);
      const step = lastEdit.current;
      if (step && step.key === draftKey && step.after.text === text && step.after.pasted === pasted &&
          !event.nativeEvent.isComposing && event.keyCode !== 229 && !event.shiftKey &&
          (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "z") {
        event.preventDefault();
        lastEdit.current = null;
        onEditRef.current?.();
        edit(() => step.before);
      }
    },
    onPaste: (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const plain = plainPasteRef.current;
      plainPasteRef.current = false;
      const { selectionStart, selectionEnd } = event.currentTarget;
      // Over a selection the paste stays text: the browser's undo cannot take a card away again.
      if (plain || !draftKey || selectionStart !== selectionEnd) return;
      const large = largePasteText(event.clipboardData);
      if (large === undefined) return;
      event.preventDefault();
      editCards((d) => pasteInDraft(d, selectionStart, large));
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
