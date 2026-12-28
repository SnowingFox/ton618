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
  useWorkspaceStore,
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
  removeDisplayRange,
  selectionIncludesMissing,
  serializeDisplaySelection,
} from "./paste-tokens";

/** A command the text box shows in front opens the message, wherever a card sits. */
export const inOrder = (draft: Draft): Draft => cardsBehind(draft, commandEnd(boxOf(draft).typed));

interface HistoryEntry {
  before: Draft;
  after: Draft;
  beforeCaret: number;
  afterCaret: number;
}

interface DraftHistory {
  undo: HistoryEntry[];
  redo: HistoryEntry[];
  expectedText: string;
  expectedPasted: readonly Draft["pasted"][number][];
}

interface ScopedHistory {
  /** Workspace/reader revision this stack belongs to (TON-609 H4). */
  scope: number;
  byDraft: Map<string, DraftHistory>;
  /** True right after a scope change or external mutation until the new scope edits. */
  invalidated: boolean;
}

const MAX_HISTORY = 50;

function samePasted(a: Draft["pasted"], b: Draft["pasted"]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    const x = a[i]!;
    const y = b[i]!;
    if (x.id !== y.id || x.start !== y.start || x.length !== y.length || x.lost !== y.lost) return false;
  }
  return true;
}

function normalizeDraft(draft: Draft): Draft {
  return draft.pasted.length ? draft : { ...draft, pasted: NO_PASTED };
}

/** Scroll a textarea only as far as needed to keep the caret at `pos` inside its visible viewport. */
function revealCaretInTextarea(el: HTMLTextAreaElement, pos: number): void {
  if (typeof document === "undefined" || el.clientHeight === 0 || el.scrollHeight <= el.clientHeight) {
    return;
  }
  const style = window.getComputedStyle(el);
  const copy = document.createElement("div");
  for (const prop of [
    "fontFamily",
    "fontSize",
    "fontWeight",
    "lineHeight",
    "letterSpacing",
    "paddingTop",
    "paddingRight",
    "paddingBottom",
    "paddingLeft",
    "overflowWrap",
    "wordBreak",
    "tabSize",
  ] as const) {
    copy.style[prop] = style[prop];
  }
  Object.assign(copy.style, {
    position: "fixed",
    top: "-9999px",
    left: "-9999px",
    visibility: "hidden",
    pointerEvents: "none",
    boxSizing: "border-box",
    whiteSpace: "pre-wrap",
    width: `${el.clientWidth}px`,
  });
  const mark = document.createElement("span");
  mark.textContent = "\u200b";
  copy.append(el.value.slice(0, pos), mark);
  document.body.appendChild(copy);
  const caretTop = mark.offsetTop;
  const caretBottom = caretTop + mark.offsetHeight;
  copy.remove();
  const pad = 6;
  if (caretTop < el.scrollTop + pad) {
    el.scrollTop = Math.max(0, caretTop - pad);
  } else if (caretBottom > el.scrollTop + el.clientHeight - pad) {
    el.scrollTop = Math.max(0, caretBottom - el.clientHeight + pad);
  }
}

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

  // Per-draft undo/redo stack for every edit that involves inline paste tokens (H2).
  // Tied to scopeRevision (TON-609 H4) so switching accounts or workspaces always discards
  // prior history synchronously, including when both old and new drafts are empty.
  const scopeRevision = useWorkspaceStore((s) => s.scopeRevision);
  const historyRef = React.useRef<ScopedHistory>({
    scope: scopeRevision,
    byDraft: new Map(),
    invalidated: false,
  });
  const syncHistoryScope = React.useCallback((): ScopedHistory => {
    const currentScope = useWorkspaceStore.getState().scopeRevision;
    if (historyRef.current.scope !== currentScope) {
      historyRef.current = { scope: currentScope, byDraft: new Map(), invalidated: true };
    }
    return historyRef.current;
  }, []);
  // Reset synchronously during render when the subscribed scope revision changes.
  if (historyRef.current.scope !== scopeRevision) {
    historyRef.current = { scope: scopeRevision, byDraft: new Map(), invalidated: true };
  }
  React.useEffect(() => {
    if (!draftKey) return;
    const h = historyRef.current.byDraft.get(draftKey);
    if (h && (h.expectedText !== text || !samePasted(h.expectedPasted, pasted))) {
      historyRef.current.byDraft.delete(draftKey);
      historyRef.current.invalidated = true;
    }
  }, [draftKey, text, pasted]);

  const recordStep = React.useCallback(
    (before: Draft, after: Draft, beforeCaret: number, afterCaret: number) => {
      const scoped = syncHistoryScope();
      if (!draftKey) return;
      const existing = scoped.byDraft.get(draftKey);
      const involvesTokens =
        before.pasted.length > 0 ||
        after.pasted.length > 0 ||
        Boolean(existing && (existing.undo.length > 0 || existing.redo.length > 0));
      if (!involvesTokens) return;
      const cleanBefore = normalizeDraft(before);
      const cleanAfter = normalizeDraft(after);
      const stack = existing ?? {
        undo: [],
        redo: [],
        expectedText: cleanAfter.text,
        expectedPasted: cleanAfter.pasted,
      };
      stack.undo.push({ before: cleanBefore, after: cleanAfter, beforeCaret, afterCaret });
      if (stack.undo.length > MAX_HISTORY) stack.undo.shift();
      stack.redo = [];
      stack.expectedText = cleanAfter.text;
      stack.expectedPasted = cleanAfter.pasted;
      scoped.byDraft.set(draftKey, stack);
      scoped.invalidated = false;
    },
    [draftKey, syncHistoryScope],
  );

  // Keep latest display/tokens in a ref so callbacks called from rapid events stay exact.
  const latestRef = React.useRef({ display, pasteTokens, text, pasted });
  latestRef.current = { display, pasteTokens, text, pasted };

  type HistoryStepResult =
    | { status: "applied"; caret: number }
    | { status: "blocked" }
    | { status: "passthrough" };

  const applyHistoryStep = React.useCallback(
    (kind: "undo" | "redo"): HistoryStepResult => {
      const scoped = syncHistoryScope();
      const current = latestRef.current;
      const h = draftKey ? scoped.byDraft.get(draftKey) : undefined;
      if (h && (h.expectedText !== current.text || !samePasted(h.expectedPasted, current.pasted))) {
        scoped.byDraft.delete(draftKey!);
        scoped.invalidated = true;
      }
      const usable = draftKey ? scoped.byDraft.get(draftKey) : undefined;
      if (usable) {
        if (kind === "undo" && usable.undo.length > 0) {
          const step = usable.undo.pop()!;
          usable.redo.push(step);
          usable.expectedText = step.before.text;
          usable.expectedPasted = step.before.pasted;
          onEditRef.current?.();
          edit(() => step.before);
          return { status: "applied", caret: step.beforeCaret };
        }
        if (kind === "redo" && usable.redo.length > 0) {
          const step = usable.redo.pop()!;
          usable.undo.push(step);
          usable.expectedText = step.after.text;
          usable.expectedPasted = step.after.pasted;
          onEditRef.current?.();
          edit(() => step.after);
          return { status: "applied", caret: step.afterCaret };
        }
        return { status: "blocked" };
      }
      if (current.pasteTokens.length > 0 || scoped.invalidated) {
        return { status: "blocked" };
      }
      return { status: "passthrough" };
    },
    [draftKey, edit, syncHistoryScope],
  );

  /**
   * Handles browser-native undo/redo (`historyUndo`/`historyRedo` input events or cancelable
   * `beforeinput`). Routes through the same draft/selection stack; when no matching step exists,
   * restores the textarea DOM to the current draft so stale native text never becomes draft text.
   */
  const handleNativeHistory = React.useCallback(
    (kind: "undo" | "redo", el: HTMLTextAreaElement): { handled: boolean; caret?: number } => {
      const result = applyHistoryStep(kind);
      if (result.status === "applied") {
        return { handled: true, caret: result.caret };
      }
      if (result.status === "blocked") {
        const currentDisplay = latestRef.current.display;
        if (el.value !== currentDisplay) el.value = currentDisplay;
        const pos = Math.min(el.selectionStart ?? currentDisplay.length, currentDisplay.length);
        el.setSelectionRange(pos, pos);
        return { handled: true };
      }
      return { handled: false };
    },
    [applyHistoryStep],
  );

  /** The last key pressed was "paste as plain text". Its paste event comes right after it. */
  const plainPasteRef = React.useRef(false);

  return {
    draft,
    typed,
    cards,
    /** Current scope revision (reader/workspace), used to key the native textarea instance. */
    scopeRevision,
    /** Textarea value with inline clipboard paste tokens embedded at their exact positions. */
    display,
    /** Exact inline paste token spans inside `display`. */
    pasteTokens,
    /** The browser refused to save this draft. */
    unsaved,
    edit,
    /** Native Undo/Redo handler for cancelable `beforeinput` and `input` events. */
    handleNativeHistory,
    /**
     * Reconcile a textarea edit against the current inline paste tokens.
     * Returns the restored display caret offset when token normalization or renumbering rewrites
     * the textarea string, or `undefined` when native caret placement is already exact.
     */
    setDisplay: React.useCallback(
      (nextDisplay: string, caret?: number): number | undefined => {
        const scoped = syncHistoryScope();
        scoped.invalidated = false;
        const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
        let restoredCaret: number | undefined;
        edit((before) => {
          const res = reconcilePasteDisplayEdit(before, prevDisplay, prevTokens, nextDisplay, caret);
          const beforeCaret = caret ?? prevDisplay.length;
          recordStep(before, res.draft, beforeCaret, res.caretAfter);
          if (res.displayChanged) restoredCaret = res.caretAfter;
          return res.draft;
        });
        return restoredCaret;
      },
      [edit, recordStep, syncHistoryScope],
    ),
    /** Remove an inline paste token; returns the display caret position where the token sat. */
    removeCard: React.useCallback(
      (id: string): number => {
        const tok = latestRef.current.pasteTokens.find((t) => t.id === id);
        const caretAfter = tok ? tok.start : 0;
        const beforeCaret = tok ? tok.end : 0;
        onEditRef.current?.();
        edit((before) => {
          const after = normalizeDraft(removePasted(before, id));
          recordStep(before, after, beforeCaret, caretAfter);
          return after;
        });
        return caretAfter;
      },
      [edit, recordStep],
    ),
    /** Expand an inline paste token back into plain text at its exact place; returns caret offset. */
    showAsText: React.useCallback(
      (id: string): number => {
        const tok = latestRef.current.pasteTokens.find((t) => t.id === id);
        const beforeCaret = tok ? tok.end : 0;
        let caretAfter = 0;
        onEditRef.current?.();
        edit((before) => {
          const res = expandPasteInDraft(inOrder(before), id);
          caretAfter = res.caretAfter;
          recordStep(before, res.draft, beforeCaret, caretAfter);
          return res.draft;
        });
        return caretAfter;
      },
      [edit, recordStep],
    ),
    /** Serialize real draft contents on Copy when the selection overlaps an inline paste token (H1). */
    onCopy: React.useCallback((event: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const { selectionStart, selectionEnd } = event.currentTarget;
      const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
      if (selectionIncludesMissing(prevTokens, selectionStart, selectionEnd)) {
        event.preventDefault();
        toast.error("A pasted text was not kept. Paste it again to restore it, or remove its token.");
        return;
      }
      const serialized = serializeDisplaySelection(prevDisplay, prevTokens, selectionStart, selectionEnd);
      if (!serialized || !event.clipboardData) return;
      event.clipboardData.setData("text/plain", serialized.text);
      event.preventDefault();
    }, []),
    /**
     * Serialize real draft contents on Cut and delete the expanded selection only after writing
     * to the clipboard (H1). Returns the restored caret offset when intercepted.
     */
    onCut: React.useCallback(
      (event: React.ClipboardEvent<HTMLTextAreaElement>): number | undefined => {
        const { selectionStart, selectionEnd } = event.currentTarget;
        const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
        if (selectionIncludesMissing(prevTokens, selectionStart, selectionEnd)) {
          event.preventDefault();
          toast.error("A pasted text was not kept. Paste it again to restore it, or remove its token.");
          return undefined;
        }
        const serialized = serializeDisplaySelection(prevDisplay, prevTokens, selectionStart, selectionEnd);
        if (!serialized || !event.clipboardData) return undefined;
        event.clipboardData.setData("text/plain", serialized.text);
        event.preventDefault();
        let caretAfter = serialized.start;
        onEditRef.current?.();
        edit((before) => {
          const res = removeDisplayRange(before, prevDisplay, prevTokens, serialized.start, serialized.end);
          caretAfter = res.caretAfter;
          recordStep(before, res.draft, serialized.end, caretAfter);
          return res.draft;
        });
        return caretAfter;
      },
      [edit, recordStep],
    ),
    /** False, with a message, while a pasted text is missing: it must never be left out silently. */
    checkComplete: (): boolean => {
      if (!isIncomplete(pasted)) return true;
      toast.error("A pasted text was not kept. Paste it again or remove its token.");
      return false;
    },
    /**
     * Handles plain-paste shortcut tracking and token-aware Undo/Redo (H2).
     * Returns the restored caret position when an undo/redo step was applied.
     */
    onKeyDown: (event: React.KeyboardEvent<HTMLElement>): number | undefined => {
      plainPasteRef.current = isPlainPasteKey(event);
      if (!draftKey || event.nativeEvent.isComposing || event.keyCode === 229) return undefined;
      const mod = event.ctrlKey || event.metaKey;
      if (!mod || event.altKey) return undefined;
      const key = event.key.toLowerCase();
      const isUndo = key === "z" && !event.shiftKey;
      const isRedo = (key === "z" && event.shiftKey) || (key === "y" && !event.shiftKey && event.ctrlKey);
      if (!isUndo && !isRedo) return undefined;

      const result = applyHistoryStep(isUndo ? "undo" : "redo");
      if (result.status === "applied") {
        event.preventDefault();
        return result.caret;
      }
      if (result.status === "blocked") {
        event.preventDefault();
      }
      return undefined;
    },
    /**
     * Handles large text pastes by inserting an inline clipboard token at the exact cursor or
     * selection range. Returns the new display caret offset when intercepted, or `undefined`.
     */
    onPaste: (event: React.ClipboardEvent<HTMLTextAreaElement>): number | undefined => {
      const plain = plainPasteRef.current;
      plainPasteRef.current = false;
      const { selectionStart, selectionEnd } = event.currentTarget;
      if (!draftKey) return undefined;
      const { display: prevDisplay, pasteTokens: prevTokens } = latestRef.current;
      if (selectionIncludesMissing(prevTokens, selectionStart, selectionEnd)) {
        event.preventDefault();
        toast.error("A pasted text was not kept. Paste it again to restore it, or remove its token.");
        return undefined;
      }
      if (plain) return undefined;
      const large = largePasteText(event.clipboardData);
      if (large === undefined) return undefined;
      event.preventDefault();
      let caretAfter = selectionStart;
      onEditRef.current?.();
      edit((before) => {
        const res = pasteAtDisplayRange(
          before,
          prevDisplay,
          prevTokens,
          selectionStart,
          selectionEnd,
          large,
          newId,
        );
        caretAfter = res.caretAfter;
        recordStep(before, res.draft, selectionEnd, caretAfter);
        return res.draft;
      });
      return caretAfter;
    },
  };
}

/**
 * Attaches a native `beforeinput` listener for cancelable `historyUndo`/`historyRedo` events so
 * browsers that expose them through `beforeinput` never mutate the textarea before our stack runs.
 */
export function useHistoryInputGuard(
  inputRef: React.RefObject<HTMLTextAreaElement | null>,
  handler: (kind: "undo" | "redo", el: HTMLTextAreaElement) => boolean,
  resetKey?: string | number,
): void {
  const handlerRef = React.useRef(handler);
  handlerRef.current = handler;
  React.useEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    const onBeforeInput = (event: Event) => {
      const inputEvent = event as InputEvent;
      const kind =
        inputEvent.inputType === "historyUndo"
          ? "undo"
          : inputEvent.inputType === "historyRedo"
            ? "redo"
            : null;
      if (!kind || !inputEvent.cancelable) return;
      if (handlerRef.current(kind, el)) event.preventDefault();
    };
    el.addEventListener("beforeinput", onBeforeInput);
    return () => el.removeEventListener("beforeinput", onBeforeInput);
  }, [inputRef, resetKey]);
}

/** Takes a leftover `/plan` out of a composer. The rest of its draft stays. */
export function exitPlanDraft(threadId: string): void {
  const composer = useComposerStore.getState();
  if (!hasLeadingPlanToken(boxOf(draftAt(composer, threadId)).typed)) return;
  composer.editDraft(threadId, (draft) => mapTyped(draft, stripLeadingPlanToken));
  if (!useComposerStore.getState().draftsByThread[threadId]?.trim()) composer.clearDraft(threadId);
}

/**
 * Focuses a controlled textarea, places its caret synchronously inside `useLayoutEffect` after
 * `value` commits, and scrolls only as far as needed to keep the caret in view (M2).
 */
export function useInputCaret(
  inputRef: React.RefObject<HTMLTextAreaElement | null>,
  value: string,
  options?: { onCaret?: (pos: number) => void },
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
        revealCaretInTextarea(el, pos);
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
    revealCaretInTextarea(el, clamped);
  }, [value, inputRef]);

  return { focusAt, clearPending };
}
