import * as React from "react";
import { createPortal } from "react-dom";
import { Check, CornerDownLeft, Minus, PenLine } from "lucide-react";
import {
  useAnswerQuestion,
  type QuestionAnswers,
  type QuestionBlock,
} from "@ton618/core";
import { CollapsibleStep, Kbd, StreamingMarkdown, cn, toast } from "@ton618/ui";
import {
  EMPTY_DRAFT,
  allowsOther,
  applyComposerAnswer,
  applyPick,
  buildQuestionAnswers,
  canSubmit,
  claimQuestionKeyboard,
  draftAnswer,
  formatAnswer,
  getComposerQuestionRouting,
  getQuestionRows,
  getQuestions,
  advanceAfterPick,
  goToStep,
  isDraftAnswered,
  isFreeTextQuestion,
  isReviewStep,
  lastStep,
  moveHighlight,
  ownsQuestionKeyboard,
  questionFlowStore,
  questionTitle,
  rowIndexForDigit,
  setOtherOpen,
  setOtherText,
  shouldSubmitOnPick,
  skipCurrent,
  summarizeQuestionBlock,
  updateDraft,
  useQuestionFlow,
  type ComposerQuestionRouting,
  type QuestionFlowState,
  type QuestionLike,
  type QuestionRow,
} from "./question-model";

export interface QuestionTrayProps {
  threadId: string;
  block: QuestionBlock;
  /** Hidden (a pill in the dock restores it). Default false. */
  minimized?: boolean;
  onMinimizedChange?: (minimized: boolean) => void;
  /** Thread harness; only affects defaults for absent flags. */
  harness?: string;
  /**
   * "dock": floating tray above the composer, a bottom sheet on phones.
   * "inline": a plain card for embedding (e.g. the subagent side view).
   */
  variant?: "dock" | "inline";
  className?: string;
}

const PICK_ADVANCE_DELAY_MS = 140;
const WIDE_TRAY_PX = 620;

function useIsPhone(): boolean {
  const query = "(max-width: 639px)";
  const [phone, setPhone] = React.useState(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia(query).matches
      : false,
  );
  React.useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const media = window.matchMedia(query);
    const update = () => setPhone(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return phone;
}

function useElementWidth<T extends HTMLElement>(
  ref: React.RefObject<T | null>,
  remountKey: unknown,
): number {
  const [width, setWidth] = React.useState(0);
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setWidth(el.getBoundingClientRect().width);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const next = entries[0]?.contentRect.width;
      if (typeof next === "number") setWidth(next);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref, remountKey]);
  return width;
}

/** Animates height changes between steps instead of jumping. */
function AutoHeight({ children }: { children: React.ReactNode }): React.JSX.Element {
  const innerRef = React.useRef<HTMLDivElement>(null);
  const [height, setHeight] = React.useState<number | undefined>(undefined);
  React.useLayoutEffect(() => {
    const el = innerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => setHeight(el.offsetHeight));
    observer.observe(el);
    setHeight(el.offsetHeight);
    return () => observer.disconnect();
  }, []);
  return (
    <div
      style={{ height }}
      className="overflow-hidden transition-[height] duration-200 ease-out motion-reduce:transition-none"
    >
      <div ref={innerRef}>{children}</div>
    </div>
  );
}

function isEditable(target: EventTarget | null): target is HTMLElement {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  return target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT";
}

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
  const pending = answerQuestion.isPending;

  const [highlight, setHighlight] = React.useState(0);
  // Re-seed the highlight on each step: the picked option, "Other", or the first row
  React.useEffect(() => {
    if (!question) return;
    const d = questionFlowStore.get(block.questionId).drafts[question.id];
    if (d?.otherOpen && otherRowIndex >= 0) setHighlight(otherRowIndex);
    else {
      const picked = d?.selected[0];
      const index = picked
        ? rows.findIndex((row) => row.kind === "option" && row.option.label === picked)
        : -1;
      setHighlight(index >= 0 ? index : 0);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [block.questionId, step]);

  // A pending auto-advance belongs to the step and question it was picked on: moving to
  // another step by hand, or a new question replacing this one, cancels it (TON-45).
  React.useEffect(
    () => () => {
      if (advanceTimerRef.current !== null) {
        window.clearTimeout(advanceTimerRef.current);
        advanceTimerRef.current = null;
      }
    },
    [block.questionId, step],
  );

  // One mounted tray owns the global keys (the latest one, e.g. a side view)
  React.useEffect(() => {
    if (minimized) return;
    return claimQuestionKeyboard(instanceId);
  }, [instanceId, minimized]);

  // Pull focus into the tray only when nothing else has it (never steal the composer)
  React.useEffect(() => {
    if (minimized) return;
    const active = document.activeElement;
    const free = !active || active === document.body || trayRef.current?.contains(active);
    if (!free) return;
    const raf = window.requestAnimationFrame(() => {
      if (question && (freeText || draft.otherOpen)) otherInputRef.current?.focus();
      else listRef.current?.focus({ preventScroll: true });
    });
    return () => window.cancelAnimationFrame(raf);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [minimized, block.questionId, step]);

  // ── actions ──────────────────────────────────────────────────────────────

  const submitAnswers = React.useCallback(
    (answers: QuestionAnswers) => {
      if (answerQuestion.isPending) return;
      const skipped = Object.keys(answers).length === 0;
      answerQuestion.mutate(
        {
          threadId,
          questionId: block.questionId,
          input: skipped ? { skipped: true } : { answers },
        },
        {
          onSuccess: () => questionFlowStore.clear(block.questionId),
          onError: (err) => toast.error(err.message),
        },
      );
    },
    [answerQuestion, threadId, block.questionId],
  );

  const skipAll = React.useCallback(() => submitAnswers({}), [submitAnswers]);

  const commitFlow = (next: QuestionFlowState) => setFlow(next);

  const continueFrom = (current: QuestionFlowState) => {
    if (questions.length <= 1) {
      if (canSubmit(questions, current, harness)) {
        submitAnswers(buildQuestionAnswers(questions, current.drafts, harness));
      }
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
      submitAnswers(buildQuestionAnswers(questions, next.drafts, harness));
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
    const row = rows[index];
    if (!row) return;
    setHighlight(index);
    if (row.kind === "other") openOther();
    else pickOption(row.option.label);
  };

  const handleSkip = () => {
    if (pending) return;
    const outcome = skipCurrent(questions, flow, harness);
    if (outcome.kind === "skip-all") skipAll();
    else if (outcome.kind === "submit") submitAnswers(outcome.answers);
    else commitFlow(outcome.flow);
  };

  const handlePrimary = () => {
    if (pending) return;
    if (review) {
      if (canSubmit(questions, flow, harness)) {
        submitAnswers(buildQuestionAnswers(questions, flow.drafts, harness));
      } else skipAll();
      return;
    }
    continueFrom(flow);
  };

  // ── keyboard ─────────────────────────────────────────────────────────────

  const highlightRef = React.useRef(highlight);
  highlightRef.current = highlight;
  const draftRef = React.useRef(draft);
  draftRef.current = draft;
  const handlersRef = React.useRef({ activateRow, handleSkip, handlePrimary, pickOption });
  handlersRef.current = { activateRow, handleSkip, handlePrimary, pickOption };

  React.useEffect(() => {
    if (minimized) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      if (!ownsQuestionKeyboard(instanceId)) return;
      const tray = trayRef.current;
      const target = event.target as Node | null;
      const inTray = Boolean(tray && target && tray.contains(target));
      const onBody = !target || target === document.body || target === document.documentElement;
      if (!inTray && !onBody) return;
      // Typing into the tray's own inputs is handled by their onKeyDown
      if (isEditable(event.target)) return;
      // Buttons inside the tray keep native Enter/Space
      if (inTray && target instanceof HTMLButtonElement && (event.key === "Enter" || event.key === " ")) {
        return;
      }

      const h = handlersRef.current;
      if (event.key === "Escape") {
        // Skipping is only on purpose: focus must be inside the tray
        if (!inTray) return;
        event.preventDefault();
        h.handleSkip();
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
  }, [minimized, instanceId, review, rows.length, question, harness]);

  // Keep the highlighted row visible inside long lists
  React.useEffect(() => {
    const row = listRef.current?.querySelector<HTMLElement>(`[data-row-index="${highlight}"]`);
    row?.scrollIntoView({ block: "nearest" });
  }, [highlight]);

  if (minimized || questions.length === 0) return null;

  // ── render ───────────────────────────────────────────────────────────────

  const multi = questions.length > 1;
  const answeredCurrent = question ? isDraftAnswered(question, draft, harness) : false;
  const highlighted = rows[highlight];
  const highlightedOption = highlighted?.kind === "option" ? highlighted.option : undefined;
  const hasPreview = Boolean(question && (question.preview || question.options.some((o) => o.preview)));
  const previewMarkdown = highlightedOption?.preview ?? question?.preview ?? "";
  const wide = trayWidth >= WIDE_TRAY_PX;

  const primaryLabel = review
    ? pending
      ? "Submitting…"
      : canSubmit(questions, flow, harness)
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
    review || multi || Boolean(question && (question.multiSelect || freeText || draft.otherOpen));
  // Review can always submit (or skip all when nothing was answered)
  const primaryDisabled = pending || (!review && !answeredCurrent);

  const header = (
    <div className="flex min-h-6 items-center gap-2">
      {multi ? (
        <>
          <span className="shrink-0 text-[12px] font-medium text-muted-foreground-2 tabular-nums">
            {review ? "Review" : `${step + 1}/${questions.length}`}
          </span>
          <div
            role="tablist"
            aria-label="Questions"
            className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          >
            {questions.map((q, index) => {
              const d = flow.drafts[q.id];
              const done = isDraftAnswered(q, d, harness);
              const current = !review && index === step;
              const reachable = index <= flow.reached;
              return (
                <button
                  key={q.id}
                  type="button"
                  role="tab"
                  aria-selected={current}
                  disabled={!reachable || pending}
                  onClick={() => commitFlow(goToStep(flow, questions, index))}
                  className={cn(
                    "inline-flex h-6 max-w-[11rem] shrink-0 cursor-pointer items-center gap-1 rounded-full px-2 text-[11.5px] font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default",
                    current
                      ? "bg-secondary text-foreground"
                      : done
                        ? "text-muted-foreground-1 hover:bg-secondary/60"
                        : reachable
                          ? "text-muted-foreground-2 hover:bg-secondary/60"
                          : "text-muted-foreground-3",
                  )}
                >
                  {done && <Check className="size-3 shrink-0" />}
                  <span className="truncate">{q.header?.trim() || `Question ${index + 1}`}</span>
                </button>
              );
            })}
            <button
              type="button"
              role="tab"
              aria-selected={review}
              disabled={flow.reached < questions.length || pending}
              onClick={() => commitFlow(goToStep(flow, questions, questions.length))}
              className={cn(
                "inline-flex h-6 shrink-0 cursor-pointer items-center rounded-full px-2 text-[11.5px] font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default",
                review
                  ? "bg-secondary text-foreground"
                  : flow.reached >= questions.length
                    ? "text-muted-foreground-2 hover:bg-secondary/60"
                    : "text-muted-foreground-3",
              )}
            >
              Submit
            </button>
          </div>
        </>
      ) : (
        <span className="min-w-0 flex-1 truncate text-[12px] font-medium text-muted-foreground-2">
          {question?.header?.trim() || "Question"}
        </span>
      )}
      {onMinimizedChange && (
        <button
          type="button"
          onClick={() => onMinimizedChange(true)}
          aria-label="Minimize question"
          title="Minimize"
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          <Minus className="size-3.5" />
        </button>
      )}
    </div>
  );

  const optionList = question && (
    <div
      ref={listRef}
      role="listbox"
      tabIndex={-1}
      aria-label={question.prompt}
      aria-multiselectable={question.multiSelect || undefined}
      aria-activedescendant={freeText ? undefined : `${instanceId}-row-${highlight}`}
      className="no-scrollbar flex max-h-[min(46vh,22rem)] flex-col gap-1 overflow-y-auto outline-none"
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
              onMouseMove={() => !freeText && setHighlight(index)}
              onClick={() => !open && activateRow(index)}
              className={cn(
                "flex w-full items-start gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors",
                !open && "cursor-pointer",
                isHighlighted ? "bg-secondary/70" : !open && "hover:bg-secondary/40",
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
                {open && (
                  <input
                    ref={otherInputRef}
                    type={question.secret ? "password" : "text"}
                    autoComplete={question.secret ? "off" : undefined}
                    spellCheck={question.secret ? false : undefined}
                    value={draft.otherText}
                    disabled={pending}
                    aria-label={question.secret ? "Secret answer" : "Your answer"}
                    placeholder={question.secret ? "Enter value…" : freeText ? "Type your answer…" : "Type a different answer…"}
                    onChange={(e) =>
                      commitFlow(updateDraft(flow, question.id, (d) => setOtherText(d, e.target.value)))
                    }
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        if (e.currentTarget.value.trim()) handlePrimary();
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        if (freeText) handleSkip();
                        else closeOther();
                      } else if (!freeText && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
                        e.preventDefault();
                        setHighlight(moveHighlight(index, e.key === "ArrowDown" ? 1 : -1, rows.length));
                        listRef.current?.focus({ preventScroll: true });
                      }
                    }}
                    className="h-8 w-full rounded-md border border-border-2 bg-field-bg px-2.5 text-[13px] text-foreground outline-none transition-colors placeholder:text-muted-foreground-3 focus:border-border-3"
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
            onMouseMove={() => setHighlight(index)}
            onClick={() => activateRow(index)}
            className={cn(
              "flex w-full cursor-pointer items-start gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors",
              isHighlighted ? "bg-secondary/70" : "hover:bg-secondary/40",
            )}
          >
            {question.multiSelect ? (
              <span
                aria-hidden="true"
                className={cn(
                  "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-[4px] border transition-colors",
                  selected
                    ? "border-foreground bg-foreground text-background"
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
    <div className="flex flex-col gap-0.5">
      {questions.map((q, index) => {
        const answer = draftAnswer(q, flow.drafts[q.id], harness);
        return (
          <button
            key={q.id}
            type="button"
            onClick={() => commitFlow(goToStep(flow, questions, index))}
            className="flex w-full cursor-pointer items-baseline gap-3 rounded-lg px-2.5 py-1.5 text-left text-[13px] outline-none transition-colors hover:bg-secondary/40 focus-visible:bg-secondary/60"
          >
            <span className="w-[38%] shrink-0 truncate text-muted-foreground-2">{questionTitle(q)}</span>
            <span
              className={cn(
                "min-w-0 flex-1 truncate",
                answer === undefined ? "text-muted-foreground-3" : "font-medium text-foreground",
              )}
            >
              {answer === undefined ? "Skipped" : formatAnswer(q, answer)}
            </span>
          </button>
        );
      })}
    </div>
  );

  const body = (
    <AutoHeight>
      <div key={review ? "review" : `q:${step}`} className="glass-rise-in flex flex-col gap-2.5 pt-2">
        {question && (
          <div className="flex flex-col gap-0.5 px-0.5">
            <p className="text-[13.5px] leading-snug font-medium break-words text-foreground">
              {question.prompt}
            </p>
            {question.multiSelect && !freeText && (
              <p className="text-[12px] text-muted-foreground-2">Select all that apply</p>
            )}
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

  const hint = review
    ? "⏎ submit"
    : freeText
      ? "⏎ continue"
      : question?.multiSelect
        ? "Space toggle · ⏎ continue"
        : "↑↓ move · ⏎ select";

  const footer = (
    <div className="mt-2.5 flex items-center justify-between gap-2">
      <div className="flex min-w-0 items-center gap-2">
        <button
          type="button"
          disabled={pending}
          onClick={handleSkip}
          className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[12.5px] font-medium text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:opacity-50"
        >
          <span>Skip</span>
          <Kbd className="hidden sm:inline-flex">Esc</Kbd>
        </button>
        <span className="hidden truncate text-[11.5px] text-muted-foreground-3 md:inline">{hint}</span>
      </div>
      <div className="flex shrink-0 items-center gap-1.5">
        {multi && step > 0 && (
          <button
            type="button"
            disabled={pending}
            onClick={() => commitFlow(goToStep(flow, questions, step - 1))}
            className="inline-flex h-7 cursor-pointer items-center rounded-md px-2.5 text-[12.5px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:opacity-50"
          >
            Back
          </button>
        )}
        {showPrimary && (
          <button
            type="button"
            data-slot="question-primary"
            disabled={primaryDisabled}
            onClick={handlePrimary}
            className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-3 px-3 text-[12.5px] font-medium text-foreground outline-none transition-colors duration-100 hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-45"
          >
            <span>{primaryLabel}</span>
            <CornerDownLeft className="size-3 opacity-70" />
          </button>
        )}
      </div>
    </div>
  );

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
            ? "animate-transcript-enter rounded-2xl border-[0.5px] border-border-2 bg-card px-3.5 pt-3 pb-3 shadow-composer"
            : "rounded-xl border-[0.5px] border-border-2 bg-card px-3.5 pt-3 pb-3",
        className,
      )}
    >
      {sheet && (
        <span aria-hidden="true" className="mx-auto mb-2 h-1 w-9 shrink-0 rounded-full bg-border-3" />
      )}
      {header}
      {body}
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
        answerQuestion.mutate(
          { threadId, questionId: block.questionId, input: { answers: result.answers } },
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

/**
 * Transcript row for a question: "Asked: <header or prompt> → <answer(s)>",
 * expandable to every question and answer. Pending questions shimmer.
 */
export function ResolvedQuestionPill({
  block,
}: {
  block: QuestionBlock;
}): React.JSX.Element {
  const questions = getQuestions(block);
  const summary = summarizeQuestionBlock(block);
  const pendingBlock = block.status === "pending";

  return (
    <CollapsibleStep
      action={summary.action}
      details={summary.details}
      loading={pendingBlock}
      shimmerDetails={pendingBlock}
      tone="tertiary"
      collapsible={!pendingBlock && questions.length > 0}
    >
      {!pendingBlock && questions.length > 0 && (
        <div
          data-slot="question-summary"
          className="flex flex-col gap-2 border-l border-border-1/75 py-0.5 pl-3 text-[12.5px]"
        >
          {questions.map((q) => {
            const answer = block.answers?.[q.id];
            const display = formatAnswer(q, answer);
            return (
              <div key={q.id} className="flex flex-col gap-0.5">
                <span className="leading-snug break-words text-muted-foreground-2">
                  {q.header?.trim() && q.header.trim() !== q.prompt.trim() && (
                    <span className="mr-1.5 font-medium text-muted-foreground-1">{q.header}</span>
                  )}
                  {q.prompt}
                </span>
                <span
                  className={cn(
                    "leading-snug break-words",
                    display ? "font-medium text-foreground" : "text-muted-foreground-3",
                  )}
                >
                  {display || (block.status === "skipped" ? "Skipped" : "No answer")}
                </span>
              </div>
            );
          })}
        </div>
      )}
    </CollapsibleStep>
  );
}

export { allowsOther, getComposerQuestionRouting };
