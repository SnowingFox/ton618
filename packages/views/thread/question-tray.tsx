import * as React from "react";
import { createPortal } from "react-dom";
import { Check, CornerDownLeft, Minus, PenLine } from "lucide-react";
import {
  onAnswer,
  useAnswerQuestion,
  type QuestionAnswers,
  type QuestionBlock,
} from "@ton618/core";
import { Pressable, Button, Kbd, StreamingMarkdown, cn, toast } from "@ton618/ui";
import {
  AutoHeight,
  QuestionReview,
  QuestionSteps,
  ResolvedQuestionPill,
  isEditable,
  optionListFocusProps,
  trayKeyScope,
  useElementWidth,
  useIsPhone,
} from "./question-tray-parts";
import {
  EMPTY_DRAFT,
  allowsOther,
  applyComposerAnswer,
  applyPick,
  canSubmit,
  claimQuestionKeyboard,
  confirmShownText,
  getComposerQuestionRouting,
  getQuestionRows,
  getQuestions,
  advanceAfterPick,
  goToStep,
  isDraftAnswered,
  isFreeTextQuestion,
  isImeComposing,
  isReviewStep,
  lastStep,
  moveHighlight,
  ownsQuestionKeyboard,
  questionFlowStore,
  questionSubmission,
  rowIndexForDigit,
  setOtherOpen,
  setOtherText,
  shouldSubmitOnPick,
  skipCurrent,
  trayKeyHint,
  updateDraft,
  useQuestionFlow,
  type ComposerQuestionRouting,
  type QuestionDraft,
  type QuestionFlowState,
  type QuestionLike,
  type QuestionRow,
  type QuestionSubmission,
} from "./question-model";

export interface QuestionTrayProps {
  threadId?: string;
  block: QuestionBlock;
  /** Hidden (a pill in the dock restores it). Default false. */
  minimized?: boolean;
  onMinimizedChange?: (minimized: boolean) => void;
  /** Thread harness; only affects defaults for absent flags. */
  harness?: string;
  /**
   * "dock": floating tray above the composer, a bottom sheet on phones.
   * "inline": a plain card for embedding (e.g. the subagent side view or an issue ask).
   */
  variant?: "dock" | "inline";
  /**
   * Custom answer handler (e.g. issue asks). When omitted, submits to the thread question API.
   * `skipped`: nothing was answered. `skippedIds`: the questions given up on one by one.
   */
  onSubmit?: (answers: QuestionAnswers, skipped: boolean, skippedIds: string[]) => void;
  /** External pending state paired with `onSubmit`. */
  submitting?: boolean;
  /**
   * Offer Skip and its Esc key; "button" drops the key where a skip can't be undone (Esc then
   * minimizes, when the tray can). Default true.
   */
  allowSkip?: boolean | "button";
  /**
   * Questions may stay open: Next never waits for an answer, the review step says which ones go,
   * and Submit sends only those.
   */
  optional?: boolean;
  /** Quiet line under a question, e.g. the issue it belongs to. */
  questionMeta?: (question: QuestionLike) => React.ReactNode;
  /** Pull focus & bind document-level keys when nothing else has focus. Default true. */
  autoFocus?: boolean;
  /** Render the question without interactive answer controls (read-only viewers). */
  readOnly?: boolean;
  /** Quiet footer notice shown when `readOnly` is true. */
  readOnlyNotice?: string;
  /** What is left to do while `readOnly`, beside the notice. The last one is the main one. */
  readOnlyActions?: ReadonlyArray<{ label: string; onAction: () => void }>;
  /** The person changed a question here. Changes made to the shared flow from outside don't count. */
  onDraftChange?: (questionId: string, draft: QuestionDraft, before: QuestionDraft) => void;
  /** Optional leading icon in the single-question header. */
  headerIcon?: React.ReactNode;
  /** Optional muted right-side metadata in the header. */
  headerExtra?: React.ReactNode;
  /** Extra content under the options, inside the card (e.g. an outcome ask's inline amount editor). */
  children?: React.ReactNode;
  className?: string;
}

const PICK_ADVANCE_DELAY_MS = 140;
const WIDE_TRAY_PX = 620;

/**
 * Floating question tray for the agent's structured questions — Claude Code
 * `AskUserQuestion`, Codex `requestUserInput`, and OpenCode `question`, all
 * normalized by the server.
 *
 * Several questions step through one tray ("1/3" + header chips, review +
 * Submit at the end); a lone single-select question submits on pick. Number
 * keys 1–9 pick, ↑/↓ move, Enter selects/continues, Space toggles multi-select,
 * Esc skips. In-progress answers live in `questionFlowStore`, shared with the
 * composer routing and any other mounted tray for the same question.
 */
export function QuestionTray({
  threadId,
  block,
  minimized = false,
  onMinimizedChange,
  harness,
  variant = "dock",
  onSubmit,
  submitting,
  allowSkip = true,
  optional = false,
  questionMeta,
  autoFocus = true,
  readOnly = false,
  readOnlyNotice,
  readOnlyActions = [],
  onDraftChange,
  headerIcon,
  headerExtra,
  children,
  className,
}: QuestionTrayProps): React.JSX.Element | null {
  const answerQuestion = useAnswerQuestion();
  const questions = React.useMemo(() => getQuestions(block), [block]);
  const [flow, setFlow] = useQuestionFlow(block.questionId);
  const isPhone = useIsPhone();
  const sheet = variant === "dock" && isPhone;

  const trayRef = React.useRef<HTMLDivElement>(null);
  const listRef = React.useRef<HTMLDivElement>(null);
  const otherInputRef = React.useRef<HTMLInputElement>(null);
  const advanceTimerRef = React.useRef<number | null>(null);
  const instanceId = React.useId();
  const trayWidth = useElementWidth(trayRef, `${minimized}:${sheet}:${variant}`);

  const step = Math.min(flow.step, lastStep(questions));
  const review = isReviewStep(questions, step);
  const question: QuestionLike | undefined = review ? undefined : questions[step];
  const draft = question ? (flow.drafts[question.id] ?? EMPTY_DRAFT) : EMPTY_DRAFT;
  const rows = React.useMemo<QuestionRow[]>(
    () => (question ? getQuestionRows(question, harness) : []),
    [question, harness],
  );
  const freeText = question ? isFreeTextQuestion(question) : false;
  const otherRowIndex = rows.findIndex((row) => row.kind === "other");
  const pending = submitting ?? answerQuestion.isPending;
  const locked = readOnly || Boolean(question?.closed);

  const [highlight, setHighlight] = React.useState(autoFocus ? 0 : -1);
  // Re-seed the highlight on each step: the picked option, "Other", or the first row (when focused)
  React.useEffect(() => {
    if (!question) return;
    const d = questionFlowStore.get(block.questionId).drafts[question.id];
    if (d?.otherOpen && otherRowIndex >= 0) setHighlight(otherRowIndex);
    else {
      const picked = d?.selected[0];
      const index = picked
        ? rows.findIndex((row) => row.kind === "option" && row.option.label === picked)
        : -1;
      setHighlight(index >= 0 ? index : autoFocus ? 0 : -1);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [block.questionId, step, question?.id, autoFocus]);

  // A pending auto-advance belongs to the step and question it was picked on: moving to
  // another step by hand, or a new question replacing this one, cancels it (TON-45).
  React.useEffect(
    () => () => {
      if (advanceTimerRef.current !== null) {
        window.clearTimeout(advanceTimerRef.current);
        advanceTimerRef.current = null;
      }
    },
    [block.questionId, step, question?.id],
  );

  // The latest body-shortcut tray (dock, side view) owns page-body keys; inline cards only their own.
  React.useEffect(() => {
    if (minimized || readOnly || !autoFocus) return;
    return claimQuestionKeyboard(instanceId);
  }, [instanceId, minimized, readOnly, autoFocus]);

  // Pull focus into the tray only when nothing else has it (never steal the composer)
  React.useEffect(() => {
    if (minimized || !autoFocus || readOnly) return;
    const active = document.activeElement;
    const free = !active || active === document.body || trayRef.current?.contains(active);
    if (!free) return;
    const raf = window.requestAnimationFrame(() => {
      if (question && (freeText || draft.otherOpen)) otherInputRef.current?.focus();
      else listRef.current?.focus({ preventScroll: true });
    });
    return () => window.cancelAnimationFrame(raf);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [minimized, autoFocus, readOnly, block.questionId, step]);

  const submission = questionSubmission(questions, flow.drafts, harness);
  const decided = Object.keys(submission.answers).length + submission.skipped.length > 0;

  // ── actions ──────────────────────────────────────────────────────────────

  const submitAnswers = React.useCallback(
    ({ answers, skipped: skippedIds }: QuestionSubmission) => {
      if (pending || readOnly) return;
      const skipped = Object.keys(answers).length === 0;
      if (onSubmit) {
        onSubmit(answers, skipped, skippedIds);
        return;
      }
      if (!threadId) return;
      onAnswer(
        answerQuestion.mutateAsync({
          threadId,
          questionId: block.questionId,
          input: skipped ? { skipped: true } : { answers },
        }),
        {
          onSuccess: () => questionFlowStore.clear(block.questionId),
          onError: (err) => toast.error(err.message),
        },
      );
    },
    [answerQuestion, threadId, block.questionId, onSubmit, pending, readOnly],
  );

  const submitFlow = (from: QuestionFlowState) => submitAnswers(questionSubmission(questions, from.drafts, harness));
  const skipAll = () => submitAnswers({ answers: {}, skipped: questions.map((q) => q.id) });

  const commitFlow = (next: QuestionFlowState) => {
    setFlow(next);
    const after = question && (next.drafts[question.id] ?? EMPTY_DRAFT);
    if (question && after && after !== draft) onDraftChange?.(question.id, after, draft);
  };

  const continueFrom = (current: QuestionFlowState) => {
    if (questions.length <= 1) {
      if (canSubmit(questions, current, harness)) submitFlow(current);
      return;
    }
    commitFlow(goToStep(current, questions, step + 1));
  };

  const pickOption = (label: string) => {
    if (!question || pending) return;
    const next = updateDraft(flow, question.id, (d) => applyPick(question, d, label));
    commitFlow(next);
    if (question.multiSelect) return;
    if (shouldSubmitOnPick(questions, question)) {
      submitFlow(next);
      return;
    }
    if (advanceTimerRef.current !== null) window.clearTimeout(advanceTimerRef.current);
    advanceTimerRef.current = window.setTimeout(() => {
      advanceTimerRef.current = null;
      setFlow((prev) => advanceAfterPick(prev, questions, step));
    }, PICK_ADVANCE_DELAY_MS);
  };

  const openOther = () => {
    if (!question) return;
    commitFlow(updateDraft(flow, question.id, (d) => setOtherOpen(question, d, true)));
    if (otherRowIndex >= 0) setHighlight(otherRowIndex);
    window.requestAnimationFrame(() => otherInputRef.current?.focus());
  };

  const closeOther = () => {
    if (!question) return;
    commitFlow(updateDraft(flow, question.id, (d) => setOtherOpen(question, d, false)));
    listRef.current?.focus({ preventScroll: true });
  };

  const activateRow = (index: number) => {
    if (locked || pending) return;
    const row = rows[index];
    if (!row) return;
    setHighlight(index);
    if (row.kind === "other") openOther();
    else pickOption(row.option.label);
  };

  const handleSkip = () => {
    if (pending || locked || !allowSkip) return;
    const outcome = skipCurrent(questions, flow, harness);
    if (outcome.kind === "skip-all") skipAll();
    else if (outcome.kind === "submit") submitFlow(flow);
    else commitFlow(outcome.flow);
  };

  const canMinimize = Boolean(onMinimizedChange);
  const handleEscape = () => {
    if (allowSkip === true) handleSkip();
    else onMinimizedChange?.(true);
  };

  const handlePrimary = () => {
    if (pending) return;
    if (review) {
      if (optional ? decided : canSubmit(questions, flow, harness)) submitFlow(flow);
      else if (!optional) skipAll();
      return;
    }
    continueFrom(question ? updateDraft(flow, question.id, (d) => confirmShownText(question, d)) : flow);
  };

  // ── keyboard ─────────────────────────────────────────────────────────────

  const highlightRef = React.useRef(highlight);
  highlightRef.current = highlight;
  const draftRef = React.useRef(draft);
  draftRef.current = draft;
  const handlersRef = React.useRef({ activateRow, handleEscape, handlePrimary });
  handlersRef.current = { activateRow, handleEscape, handlePrimary };

  React.useEffect(() => {
    if (minimized || readOnly) return;
    const onKeyDown = (event: KeyboardEvent) => {
      const scope = trayKeyScope(event, trayRef.current, autoFocus, ownsQuestionKeyboard(instanceId));
      if (!scope) return;
      const { inTray } = scope;
      const target = event.target;
      // Typing into the tray's own inputs is handled by their onKeyDown
      if (isEditable(event.target)) return;
      // Buttons inside the tray keep native Enter/Space
      if (inTray && target instanceof HTMLButtonElement && (event.key === "Enter" || event.key === " ")) {
        return;
      }

      const h = handlersRef.current;
      if (event.key === "Escape") {
        // Skipping is only on purpose: focus must be inside the tray and skip must be allowed
        if (!inTray || (allowSkip !== true && !canMinimize)) return;
        event.preventDefault();
        h.handleEscape();
        return;
      }
      if (review) {
        if (event.key === "Enter") {
          event.preventDefault();
          h.handlePrimary();
        }
        return;
      }
      const digit = rowIndexForDigit(event.key, rows.length);
      if (digit !== null) {
        event.preventDefault();
        h.activateRow(digit);
        return;
      }
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        setHighlight((current) => moveHighlight(current, event.key === "ArrowDown" ? 1 : -1, rows.length));
        if (!inTray) listRef.current?.focus({ preventScroll: true });
        return;
      }
      if (event.key === " ") {
        event.preventDefault();
        h.activateRow(highlightRef.current);
        return;
      }
      if (event.key === "Enter") {
        event.preventDefault();
        if (question?.multiSelect && isDraftAnswered(question, draftRef.current, harness)) {
          h.handlePrimary();
        } else {
          h.activateRow(highlightRef.current);
        }
      }
    };
    // Capture phase: runs before window-level Esc handlers (side sheets) so a
    // handled key can preventDefault them
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [minimized, readOnly, autoFocus, allowSkip, canMinimize, instanceId, review, rows.length, question, harness]);

  // Keep the highlighted row visible inside long lists
  React.useEffect(() => {
    const row = listRef.current?.querySelector<HTMLElement>(`[data-row-index="${highlight}"]`);
    row?.scrollIntoView({ block: "nearest" });
  }, [highlight]);

  if (minimized || questions.length === 0) return null;

  // ── render ───────────────────────────────────────────────────────────────

  const multi = questions.length > 1;
  const answeredCurrent = question ? isDraftAnswered(question, confirmShownText(question, draft), harness) : false;
  const highlighted = rows[highlight];
  const highlightedOption = highlighted?.kind === "option" ? highlighted.option : undefined;
  const hasPreview = Boolean(question && (question.preview || question.options.some((o) => o.preview)));
  const previewMarkdown = highlightedOption?.preview ?? question?.preview ?? "";
  const wide = trayWidth >= WIDE_TRAY_PX;

  const primaryLabel = review
    ? pending
      ? "Submitting…"
      : optional || canSubmit(questions, flow, harness)
        ? "Submit"
        : "Skip all"
    : multi
      ? step === questions.length - 1
        ? "Review"
        : "Next"
      : pending
        ? "Submitting…"
        : "Submit";
  const showPrimary =
    review || multi || Boolean(question && !locked && (question.multiSelect || freeText || draft.otherOpen));
  // Review can always submit (or skip all when nothing was answered), unless questions may stay open
  const primaryDisabled = pending || (review ? optional && !decided : !answeredCurrent && !(optional && multi));

  const header = (
    <div className="flex min-h-6 items-center gap-2">
      {multi ? (
        <QuestionSteps questions={questions} flow={flow} step={step} harness={harness} optional={optional} disabled={pending} onStep={(index) => commitFlow(goToStep(flow, questions, index))} />
      ) : (
        <span className="flex min-w-0 flex-1 items-center gap-1.5 text-[12px] font-medium text-muted-foreground-2">
          {headerIcon}
          <span className="truncate">{question?.header?.trim() || "Question"}</span>
        </span>
      )}
      {headerExtra}
      {onMinimizedChange && (
        <Pressable
          type="button"
          onClick={() => onMinimizedChange(true)}
          aria-label="Minimize question"
          title="Minimize"
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          <Minus className="size-3.5" />
        </Pressable>
      )}
    </div>
  );

  const optionList = question && (
    <div
      ref={listRef}
      role="listbox"
      aria-label={question.prompt}
      aria-multiselectable={question.multiSelect || undefined}
      {...optionListFocusProps({ instanceId, highlight, rowCount: rows.length, focusable: !locked && !freeText, onHighlight: setHighlight })}
    >
      {rows.map((row, index) => {
        const id = `${instanceId}-row-${index}`;
        const isHighlighted = index === highlight && !freeText;
        if (row.kind === "other") {
          const open = freeText || draft.otherOpen;
          return (
            <div
              key="other"
              id={id}
              role="option"
              aria-selected={open && Boolean(draft.otherText.trim())}
              data-row-index={index}
              onMouseMove={() => !freeText && !locked && setHighlight(index)}
              onClick={() => !open && !locked && activateRow(index)}
              className={cn(
                "flex w-full items-start gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors",
                !open && !locked && "cursor-pointer",
                locked && "opacity-75",
                !locked && isHighlighted ? "bg-secondary/70" : !open && !locked && "hover:bg-secondary/40",
              )}
            >
              {!freeText && (
                <span
                  aria-hidden="true"
                  className={cn(
                    "mt-px flex size-5 shrink-0 items-center justify-center rounded-md text-[11px] font-medium tabular-nums transition-colors",
                    open && draft.otherText.trim()
                      ? "bg-foreground text-background"
                      : "bg-secondary text-muted-foreground-1",
                  )}
                >
                  {open && draft.otherText.trim() ? (
                    <Check className="size-3" />
                  ) : index < 9 ? (
                    index + 1
                  ) : (
                    <PenLine className="size-3" />
                  )}
                </span>
              )}
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                {!freeText && (
                  <span className="text-[13px] leading-[18px] font-medium text-muted-foreground-1">
                    Other…
                  </span>
                )}
                {!open && !question.secret && draft.otherText.trim() && (
                  <span className="truncate text-[12px] leading-snug text-muted-foreground-3">{draft.otherText.trim()}</span>
                )}
                {open && (
                  <input
                    ref={otherInputRef}
                    type={question.secret ? "password" : "text"}
                    autoComplete={question.secret ? "off" : undefined}
                    spellCheck={question.secret ? false : undefined}
                    value={draft.otherText}
                    disabled={pending || locked}
                    aria-label={question.secret ? "Secret answer" : "Your answer"}
                    placeholder={question.secret ? "Enter value…" : freeText ? "Type your answer…" : "Type a different answer…"}
                    onChange={(e) =>
                      commitFlow(updateDraft(flow, question.id, (d) => setOtherText(d, e.target.value)))
                    }
                    onKeyDown={(e) => {
                      if (isImeComposing(e.nativeEvent)) return;
                      if (e.key === "Enter") {
                        e.preventDefault();
                        if (e.currentTarget.value.trim()) handlePrimary();
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        if (!freeText) closeOther();
                        else handleEscape();
                      } else if (!freeText && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
                        e.preventDefault();
                        setHighlight(moveHighlight(index, e.key === "ArrowDown" ? 1 : -1, rows.length));
                        listRef.current?.focus({ preventScroll: true });
                      }
                    }}
                    className="h-8 w-full rounded-md border border-border-2 bg-field-bg px-2.5 text-[13px] text-foreground outline-none transition-colors placeholder:text-muted-foreground-3"
                  />
                )}
              </div>
            </div>
          );
        }

        const selected = draft.selected.includes(row.option.label);
        return (
          <div
            key={`${row.index}:${row.option.label}`}
            id={id}
            role="option"
            aria-selected={selected}
            data-row-index={index}
            onMouseMove={() => !locked && setHighlight(index)}
            onClick={() => !locked && activateRow(index)}
            className={cn(
              "flex w-full items-start gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors",
              locked ? "cursor-default opacity-80" : "cursor-pointer",
              !locked && isHighlighted ? "bg-secondary/70" : !locked && "hover:bg-secondary/40",
            )}
          >
            {question.multiSelect ? (
              <span
                aria-hidden="true"
                className={cn(
                  "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-[4px] border transition-colors",
                  selected
                    ? "border-tint bg-tint text-tint-text"
                    : "border-border-3 bg-transparent",
                )}
              >
                {selected && <Check className="size-3" strokeWidth={3} />}
              </span>
            ) : (
              <span
                aria-hidden="true"
                className={cn(
                  "mt-px flex size-5 shrink-0 items-center justify-center rounded-md text-[11px] font-medium tabular-nums transition-colors",
                  selected ? "bg-foreground text-background" : "bg-secondary text-muted-foreground-1",
                )}
              >
                {selected ? <Check className="size-3" /> : index < 9 ? index + 1 : "·"}
              </span>
            )}
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-[13px] leading-[18px] font-medium break-words text-foreground">
                {row.option.label}
              </span>
              {row.option.description && (
                <span className="text-[12px] leading-snug break-words text-muted-foreground-2">
                  {row.option.description}
                </span>
              )}
            </div>
            {question.multiSelect && index < 9 && (
              <span className="mt-px shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                {index + 1}
              </span>
            )}
          </div>
        );
      })}
    </div>
  );

  const preview = hasPreview && (
    <div
      data-slot="question-preview"
      className={cn(
        "min-w-0 overflow-y-auto rounded-lg border-[0.5px] border-border-1 bg-secondary/30 px-3 py-2",
        wide ? "h-full max-h-[min(46vh,22rem)] min-h-[9rem]" : "h-40",
      )}
    >
      {previewMarkdown ? (
        <StreamingMarkdown
          content={previewMarkdown}
          isStreaming={false}
          mode="full"
          className="text-[12.5px] leading-relaxed text-foreground"
        />
      ) : (
        <p className="py-6 text-center text-[12px] text-muted-foreground-3">No preview</p>
      )}
    </div>
  );

  const reviewList = review && (
    <QuestionReview questions={questions} flow={flow} optional={optional} harness={harness} onStep={(index) => commitFlow(goToStep(flow, questions, index))} />
  );

  const body = (
    <AutoHeight>
      <div key={review ? "review" : `q:${step}:${question?.id}`} className="glass-rise-in flex flex-col gap-2.5 pt-2">
        {question && (
          <div className="flex flex-col gap-1 px-0.5">
            <p className="text-[13.5px] leading-snug font-medium break-words text-foreground">
              {question.prompt}
            </p>
            {question.context?.trim() && (
              <p className="text-[12.5px] leading-relaxed break-words text-muted-foreground-2">
                {question.context.trim()}
              </p>
            )}
            {question.multiSelect && !freeText && (
              <p className="text-[12px] text-muted-foreground-2">Select all that apply</p>
            )}
            {questionMeta?.(question)}
          </div>
        )}
        {review && (
          <p className="px-0.5 text-[13.5px] leading-snug font-medium text-foreground">Review your answers</p>
        )}
        {question &&
          (hasPreview && wide ? (
            <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] items-start gap-3">
              {optionList}
              {preview}
            </div>
          ) : (
            <>
              {optionList}
              {preview}
            </>
          ))}
        {reviewList}
      </div>
    </AutoHeight>
  );

  const hint = question?.closed ? "" : trayKeyHint({ review, freeText, multi, multiSelect: question?.multiSelect });

  const showFooter = readOnly
    ? Boolean(readOnlyNotice)
    : allowSkip || showPrimary || (multi && step > 0);

  const footer = showFooter ? (
    readOnly ? (
      <div className="mt-2 flex items-center justify-between gap-3 px-0.5">
        <p className="text-[12px] text-muted-foreground-2">{readOnlyNotice}</p>
        {readOnlyActions.length > 0 && (
          <div className="flex shrink-0 items-center gap-1.5">
            {readOnlyActions.map(({ label, onAction }, index) => {
              const main = index === readOnlyActions.length - 1;
              return (
                <Button key={index} type="button" variant={main ? "primary" : "ghost"} size="sm" className={cn(main && "px-3 md:px-3")} disabled={pending} onClick={onAction}>
                  {label}
                </Button>
              );
            })}
          </div>
        )}
      </div>
    ) : (
      <div className="mt-2.5 flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          {allowSkip && !locked && !(optional && review) && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={pending}
              onClick={handleSkip}
            >
              <span>Skip</span>
              {allowSkip === true && <Kbd className="hidden sm:inline-flex">Esc</Kbd>}
            </Button>
          )}
          <span className="hidden truncate text-[11.5px] text-muted-foreground-3 md:inline">{hint}</span>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {multi && step > 0 && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={pending}
              onClick={() => commitFlow(goToStep(flow, questions, step - 1))}
            >
              Back
            </Button>
          )}
          {showPrimary && (
            <Button
              type="button"
              variant="primary"
              size="sm"
              data-slot="question-primary"
              className="px-3 md:px-3"
              disabled={primaryDisabled}
              onClick={handlePrimary}
            >
              <span>{primaryLabel}</span>
              <CornerDownLeft className="size-3 opacity-70" />
            </Button>
          )}
        </div>
      </div>
    )
  ) : null;

  const tray = (
    <div
      ref={trayRef}
      data-slot="question-tray"
      data-variant={sheet ? "sheet" : variant}
      role="group"
      aria-label="Question from the agent"
      className={cn(
        "flex flex-col text-card-foreground",
        sheet
          ? "glass-rise-in fixed inset-x-0 bottom-0 z-50 max-h-[85dvh] overflow-y-auto rounded-t-2xl border-t-[0.5px] border-border-2 bg-card px-4 pt-2 pb-[max(0.75rem,env(safe-area-inset-bottom))] shadow-[var(--sh-sheet)]"
          : variant === "dock"
            ? "animate-transcript-enter rounded-2xl border-[0.5px] border-card-hairline bg-card px-3.5 pt-3 pb-3 shadow-card"
            : "rounded-xl border-[0.5px] border-border-2 bg-card px-3.5 pt-3 pb-3",
        className,
      )}
    >
      {sheet && (
        <span aria-hidden="true" className="mx-auto mb-2 h-1 w-9 shrink-0 rounded-full bg-border-3" />
      )}
      {header}
      {body}
      {children}
      {footer}
    </div>
  );

  if (!sheet) return tray;
  return createPortal(
    <>
      <div
        aria-hidden="true"
        onClick={() => onMinimizedChange?.(true)}
        className="fixed inset-0 z-40 bg-black/25 glass-rise-in"
      />
      {tray}
    </>,
    document.body,
  );
}

/**
 * Lets the composer answer a pending question: while the current question
 * accepts free text, a sent message becomes its "Other" answer (and advances
 * or submits); otherwise `submitText` returns false and the caller steers.
 */
export function useQuestionComposerRouting(
  threadId: string | undefined,
  block: QuestionBlock | null | undefined,
  harness?: string,
): ComposerQuestionRouting & {
  submitText: (text: string) => boolean;
  isSubmitting: boolean;
} {
  const answerQuestion = useAnswerQuestion();
  const [flow] = useQuestionFlow(block?.questionId);
  const routing = getComposerQuestionRouting(block, flow, harness);

  const submitText = React.useCallback(
    (text: string): boolean => {
      if (!threadId || !block || block.status !== "pending") return false;
      const current = questionFlowStore.get(block.questionId);
      const result = applyComposerAnswer(block, current, text, harness);
      if (!result) return false;
      questionFlowStore.set(block.questionId, result.flow);
      if (result.complete) {
        onAnswer(
          answerQuestion.mutateAsync({ threadId, questionId: block.questionId, input: { answers: result.answers } }),
          {
            onSuccess: () => questionFlowStore.clear(block.questionId),
            onError: (err) => toast.error(err.message),
          },
        );
      }
      return true;
    },
    [threadId, block, harness, answerQuestion],
  );

  return { ...routing, submitText, isSubmitting: answerQuestion.isPending };
}

export { ResolvedQuestionPill, allowsOther, getComposerQuestionRouting };
