import * as React from "react";
import type { QuestionBlock } from "@ton618/core";
import { CollapsibleStep, cn } from "@ton618/ui";
import {
  formatAnswer,
  getQuestions,
  isImeComposing,
  summarizeQuestionBlock,
  trayHandlesKey,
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
