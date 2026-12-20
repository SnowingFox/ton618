import * as React from "react";
import type { QuestionBlock } from "@ton618/core";
import { CollapsibleStep, cn } from "@ton618/ui";
import { formatAnswer, getQuestions, summarizeQuestionBlock } from "./question-model";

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
