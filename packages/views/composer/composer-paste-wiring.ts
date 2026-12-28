import * as React from "react";
import { useHistoryInputGuard } from "./use-pasted-draft";

interface PastedHistoryApi {
  handleNativeHistory: (
    kind: "undo" | "redo",
    el: HTMLTextAreaElement,
  ) => { handled: boolean; caret?: number };
  onCut: (event: React.ClipboardEvent<HTMLTextAreaElement>) => number | undefined;
  onPaste: (event: React.ClipboardEvent<HTMLTextAreaElement>) => number | undefined;
  showAsText: (id: string) => number;
  removeCard: (id: string) => number;
}

/** True for browser-native history undo/redo input events. */
export function nativeHistoryKind(event: { nativeEvent?: Event }): "undo" | "redo" | null {
  const inputType = (event.nativeEvent as InputEvent | undefined)?.inputType;
  return inputType === "historyUndo" ? "undo" : inputType === "historyRedo" ? "redo" : null;
}

/**
 * Shared inline-paste editor wiring for both the main composer and New thread palette (TON-609
 * H2/H4): cancelable `beforeinput` history guard, native `historyUndo`/`historyRedo` input
 * interception, token-aware copy/cut/paste/expand/remove handlers, and caret restoration.
 */
export function useComposerPasteWiring({
  textareaRef,
  pasted,
  focusAt,
  clearPending,
  dismiss,
  onPasteExtra,
  editorKey,
}: {
  textareaRef: React.RefObject<HTMLTextAreaElement | null>;
  pasted: PastedHistoryApi;
  focusAt: (pos: number) => void;
  clearPending?: () => void;
  dismiss?: () => void;
  onPasteExtra?: React.ClipboardEventHandler<HTMLTextAreaElement>;
  /** Changes when the native textarea is remounted (scopeRevision or draft change). */
  editorKey?: string | number;
}) {
  const { handleNativeHistory, onCut, onPaste, showAsText: showPastedAsText, removeCard } = pasted;
  const applyNativeHistory = React.useCallback(
    (kind: "undo" | "redo", el: HTMLTextAreaElement): boolean => {
      clearPending?.();
      const res = handleNativeHistory(kind, el);
      if (res.caret !== undefined) focusAt(res.caret);
      return res.handled;
    },
    [clearPending, handleNativeHistory, focusAt],
  );
  useHistoryInputGuard(textareaRef, applyNativeHistory, editorKey);

  /** Returns true when the native change event was browser Undo/Redo and handled by our stack. */
  const handleChange = React.useCallback(
    (event: React.ChangeEvent<HTMLTextAreaElement>): boolean => {
      const kind = nativeHistoryKind(event);
      if (!kind) return false;
      return applyNativeHistory(kind, event.currentTarget);
    },
    [applyNativeHistory],
  );

  const showAsText = React.useCallback(
    (id: string) => {
      dismiss?.();
      focusAt(showPastedAsText(id));
    },
    [dismiss, focusAt, showPastedAsText],
  );

  const removePaste = React.useCallback(
    (id: string) => {
      focusAt(removeCard(id));
    },
    [focusAt, removeCard],
  );

  const handleCut: React.ClipboardEventHandler<HTMLTextAreaElement> = (event) => {
    const caretAfter = onCut(event);
    if (caretAfter !== undefined) focusAt(caretAfter);
  };

  const handlePaste: React.ClipboardEventHandler<HTMLTextAreaElement> = (event) => {
    const caretAfter = onPaste(event);
    if (caretAfter !== undefined) {
      dismiss?.();
      focusAt(caretAfter);
    }
    onPasteExtra?.(event);
  };

  return {
    applyNativeHistory,
    handleChange,
    showAsText,
    removePaste,
    handleCut,
    handlePaste,
  };
}
