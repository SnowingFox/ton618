import * as React from "react";
import type { QuestionBlock } from "@ton618/core";
import { Check } from "lucide-react";
import { CollapsibleStep, Pressable, cn } from "@ton618/ui";
import {
  formatAnswer,
  getQuestions,
  isDraftAnswered,
  isImeComposing,
  questionTitle,
  reviewAnswer,
  summarizeQuestionBlock,
  trayHandlesKey,
  type QuestionFlowState,
  type QuestionLike,
} from "./question-model";

export function useIsPhone(): boolean {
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

export function useElementWidth<T extends HTMLElement>(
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
export function AutoHeight({ children }: { children: React.ReactNode }): React.JSX.Element {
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

export function isEditable(target: EventTarget | null): target is HTMLElement {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  return target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT";
}

/**
 * Transcript / activity row for a question: "Asked: <header or prompt> → <answer(s)>",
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

/**
 * The option list's focus props (TON-341 review M1): a tab stop with a visible ring while it can
 * be answered, the highlighted row as its active descendant, and a first highlight on focus so
 * the keys have a row to act on.
 */
export function optionListFocusProps({
  instanceId,
  highlight,
  rowCount,
  focusable,
  onHighlight,
}: {
  instanceId: string;
  highlight: number;
  rowCount: number;
  focusable: boolean;
  onHighlight: (index: number) => void;
}): Pick<React.HTMLAttributes<HTMLDivElement>, "tabIndex" | "aria-activedescendant" | "onFocus" | "className"> {
  return {
    tabIndex: focusable ? 0 : -1,
    "aria-activedescendant": focusable && highlight >= 0 ? `${instanceId}-row-${highlight}` : undefined,
    onFocus: (e) => {
      if (e.target === e.currentTarget && highlight < 0 && rowCount > 0) onHighlight(0);
    },
    className:
      "no-scrollbar flex max-h-[min(46vh,22rem)] flex-col gap-1 overflow-y-auto rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:ring-inset",
  };
}

/**
 * Where a window keydown stands for this tray: null when the tray ignores it (a modifier, an IME
 * composition, focus in another card or the composer), else whether focus is inside the tray.
 */
export function trayKeyScope(
  event: KeyboardEvent,
  tray: HTMLElement | null,
  bodyShortcuts: boolean,
  owner: boolean,
): { inTray: boolean } | null {
  if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey || isImeComposing(event)) return null;
  const target = event.target as Node | null;
  const inTray = Boolean(tray && target && tray.contains(target));
  const onBody = !target || target === document.body || target === document.documentElement;
  return trayHandlesKey({ inTray, onBody, bodyShortcuts, owner }) ? { inTray } : null;
}

interface QuestionStepsProps {
  questions: readonly QuestionLike[];
  flow: QuestionFlowState;
  harness?: string;
  onStep: (index: number) => void;
}

/** "2/3" and one chip per question, then Submit: where the tray is and what is answered. */
export function QuestionSteps({
  questions,
  flow,
  step,
  harness,
  optional,
  disabled,
  onStep,
}: QuestionStepsProps & { step: number; optional?: boolean; disabled: boolean }): React.JSX.Element {
  const review = step >= questions.length;
  const chip = (active: boolean, idle: string) =>
    cn(
      "inline-flex h-6 shrink-0 cursor-pointer items-center rounded-full px-2 text-[11.5px] font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default",
      active ? "bg-secondary text-foreground" : idle,
    );
  // Questions that may stay open have no order: every step is a click away.
  const reachable = (index: number) => optional || index <= flow.reached;
  const idle = (index: number) =>
    reachable(index) ? "text-muted-foreground-2 hover:bg-secondary/60" : "text-muted-foreground-3";
  return (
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
          const done = isDraftAnswered(q, flow.drafts[q.id], harness);
          return (
            <Pressable
              key={q.id}
              type="button"
              role="tab"
              aria-selected={index === step}
              disabled={!reachable(index) || disabled}
              onClick={() => onStep(index)}
              className={cn(
                chip(index === step, done ? "text-muted-foreground-1 hover:bg-secondary/60" : idle(index)),
                "max-w-[11rem] gap-1",
              )}
            >
              {done && <Check className="size-3 shrink-0" />}
              <span className="truncate">{q.header?.trim() || `Question ${index + 1}`}</span>
            </Pressable>
          );
        })}
        <Pressable
          type="button"
          role="tab"
          aria-selected={review}
          disabled={!reachable(questions.length) || disabled}
          onClick={() => onStep(questions.length)}
          className={chip(review, idle(questions.length))}
        >
          Submit
        </Pressable>
      </div>
    </>
  );
}

/**
 * The last step: every question with what Submit does for it. A row goes back to its question.
 * Questions that may stay open come from different places, so a row shows the question itself.
 */
export function QuestionReview({
  questions,
  flow,
  harness,
  optional,
  onStep,
}: QuestionStepsProps & { optional: boolean }): React.JSX.Element {
  return (
    <div className="flex flex-col gap-0.5">
      {questions.map((q, index) => {
        const row = reviewAnswer(q, flow.drafts[q.id], { optional, harness });
        return (
          <Pressable
            key={q.id}
            type="button"
            onClick={() => onStep(index)}
            className="flex w-full cursor-pointer items-baseline gap-3 rounded-lg px-2.5 py-1.5 text-left text-[13px] outline-none transition-colors hover:bg-secondary/40 focus-visible:bg-secondary/60"
          >
            <span className="w-[38%] shrink-0 truncate text-muted-foreground-2">{optional ? q.prompt : questionTitle(q)}</span>
            <span className={cn("min-w-0 flex-1 truncate", row.answered ? "font-medium text-foreground" : "text-muted-foreground-3")}>
              {row.text}
            </span>
          </Pressable>
        );
      })}
    </div>
  );
}
