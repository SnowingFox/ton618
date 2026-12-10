import * as React from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  ChevronLeft,
  MessageCircleQuestion,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react";
import { usePlatform } from "@ton618/core";
import { StreamingMarkdown, TextShimmer, cn } from "@ton618/ui";
import { formatWorkDuration } from "@ton618/ui";

export interface BtwEntry {
  id: string;
  question: string;
  answer?: string;
  model?: string;
  durationMs?: number;
  status: "pending" | "done" | "error";
  error?: string;
  createdAt: string;
}

export interface BtwPanelProps {
  entries: readonly BtwEntry[];
  open: boolean;
  onClose: () => void;
  onDismissEntry: (id: string) => void;
  onClearAll: () => void;
  onRetry?: (entry: BtwEntry) => void;
  /** Full-screen pushed sheet on phones (<640px). */
  fullscreen?: boolean;
  className?: string;
}

/**
 * Floating `/btw` side-question panel docked above the composer (or full-screen
 * sheet on phones). Answers never enter the main transcript and never interrupt
 * an active turn.
 */
export function BtwPanel({
  entries,
  open,
  onClose,
  onDismissEntry,
  onClearAll,
  onRetry,
  fullscreen = false,
  className,
}: BtwPanelProps): React.JSX.Element | null {
  const platform = usePlatform();
  const scrollRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      const target = event.target as HTMLElement | null;
      if (
        !fullscreen &&
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      event.preventDefault();
      onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, fullscreen, onClose]);

  // Keep the latest side question in view as answers land.
  React.useEffect(() => {
    if (!open) return;
    const raf = window.requestAnimationFrame(() => {
      const el = scrollRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, entries]);

  if (!open || entries.length === 0) return null;

  const handleUrlClick = (url: string) => void platform.openExternal(url);

  const panel = (
    <section
      data-slot="btw-panel"
      data-fullscreen={fullscreen || undefined}
      role={fullscreen ? "dialog" : "region"}
      aria-modal={fullscreen ? true : undefined}
      aria-label="Side questions (/btw)"
      className={cn(
        "flex flex-col overflow-hidden bg-card text-card-foreground",
        fullscreen
          ? "glass-side-sheet-enter fixed inset-0 z-50 bg-panel pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
          : "glass-rise-in rounded-xl border border-border-2 shadow-overlay",
        className,
      )}
    >
      <header
        className={cn(
          "flex shrink-0 items-center gap-2 border-b-[0.5px] border-border-1",
          fullscreen ? "min-h-12 px-2 py-1.5" : "h-9 px-3",
        )}
      >
        {fullscreen && (
          <button
            type="button"
            aria-label="Back"
            onClick={onClose}
            className="inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
          >
            <ChevronLeft className="size-5" />
          </button>
        )}
        <MessageCircleQuestion className="size-3.5 shrink-0 text-muted-foreground-2" />
        <span className="text-[12.5px] font-medium text-foreground">
          Side questions
        </span>
        <span className="rounded-full bg-secondary px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
          /btw · {entries.length}
        </span>
        <span className="flex-1" />
        {entries.length > 1 && (
          <button
            type="button"
            onClick={onClearAll}
            title="Clear all side questions"
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
          >
            <Trash2 className="size-3" />
            <span>Clear</span>
          </button>
        )}
        {!fullscreen && (
          <button
            type="button"
            aria-label="Hide side questions"
            title="Hide"
            onClick={onClose}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
          >
            <X className="size-3.5" />
          </button>
        )}
      </header>

      <div
        ref={scrollRef}
        className={cn(
          "flex flex-col divide-y divide-border-1/70 overflow-y-auto",
          fullscreen ? "min-h-0 flex-1 px-4 py-2" : "max-h-[40vh] px-3.5 py-1",
        )}
      >
        {entries.map((entry) => (
          <div
            key={entry.id}
            data-slot="btw-entry"
            data-status={entry.status}
            className="group/btw flex flex-col gap-2 py-2.5"
          >
            <div className="flex items-start gap-2">
              <span className="mt-0.5 inline-flex shrink-0 items-center rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5 font-mono text-[10.5px] font-medium text-muted-foreground-2">
                /btw
              </span>
              <p className="min-w-0 flex-1 text-[13px] leading-snug font-medium break-words text-foreground">
                {entry.question}
              </p>
              <button
                type="button"
                aria-label="Dismiss side question"
                title="Dismiss"
                onClick={() => onDismissEntry(entry.id)}
                className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 outline-none transition-[opacity,background-color,color] group-hover/btw:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
              >
                <X className="size-3" />
              </button>
            </div>

            {entry.status === "pending" && (
              <div className="pl-1 text-[13px]">
                <TextShimmer tone="secondary" className="font-medium">
                  Answering side question…
                </TextShimmer>
              </div>
            )}

            {entry.status === "done" && entry.answer && (
              <div className="flex flex-col gap-1 pl-1">
                <StreamingMarkdown
                  content={entry.answer}
                  isStreaming={false}
                  mode="full"
                  onUrlClick={handleUrlClick}
                  className="text-[13px] leading-[1.6] text-foreground/95"
                />
                {(entry.model || entry.durationMs !== undefined) && (
                  <div className="flex items-center gap-1.5 pt-0.5 text-[11px] text-muted-foreground-3 tabular-nums">
                    {entry.model && (
                      <span className="truncate font-mono">{entry.model}</span>
                    )}
                    {entry.model && entry.durationMs !== undefined && (
                      <span aria-hidden="true">·</span>
                    )}
                    {entry.durationMs !== undefined && (
                      <span>{formatWorkDuration(entry.durationMs)}</span>
                    )}
                  </div>
                )}
              </div>
            )}

            {entry.status === "error" && (
              <div className="flex items-center justify-between gap-2 rounded-lg bg-destructive-soft/35 px-2.5 py-1.5 text-[12px] text-destructive">
                <span className="flex min-w-0 items-center gap-1.5">
                  <AlertCircle className="size-3.5 shrink-0" />
                  <span className="truncate">
                    {entry.error || "Couldn't answer side question"}
                  </span>
                </span>
                {onRetry && (
                  <button
                    type="button"
                    onClick={() => onRetry(entry)}
                    className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                  >
                    <RotateCcw className="size-3" />
                    <span>Retry</span>
                  </button>
                )}
              </div>
            )}
          </div>
        ))}
      </div>
    </section>
  );

  return fullscreen && typeof document !== "undefined"
    ? createPortal(panel, document.body)
    : panel;
}
