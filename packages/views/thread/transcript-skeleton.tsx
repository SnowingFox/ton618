import * as React from "react";
import { cn, Skeleton } from "@ton618/ui";

/** Width of each placeholder answer line, as a share of the column (stable, not random). */
const TEXT_LINE_WIDTHS: readonly (readonly string[])[] = [
  ["w-[92%]", "w-[86%]", "w-[64%]"],
  ["w-[88%]", "w-[95%]", "w-[78%]", "w-[42%]"],
];

const PROMPT_WIDTHS = ["w-[46%]", "w-[58%]"] as const;

function TurnSkeleton({ index }: { index: number }): React.JSX.Element {
  const lines = TEXT_LINE_WIDTHS[index % TEXT_LINE_WIDTHS.length]!;
  return (
    // Same rhythm as TurnView: gap-2.5 py-3
    <div data-slot="turn-skeleton" className="flex flex-col gap-2.5 py-3">
      {/* Prompt: right-aligned bubble (one message line + py-2) over the h-6 actions row */}
      <div className="flex flex-col items-end">
        <Skeleton
          className={cn("h-[calc(1lh+1rem)] max-w-[85%] rounded-2xl text-message", PROMPT_WIDTHS[index % PROMPT_WIDTHS.length])}
        />
        <div className="mt-1 h-6" />
      </div>
      {/* Agent column: same text inset as the real turn */}
      <div className="flex flex-col gap-2.5 px-[var(--conversation-text-inset)]">
        {/* "Worked for 1m 3s · ↓ 12.3k tokens" header line */}
        <div className="flex h-6 items-center">
          <Skeleton className="h-3 w-44 rounded-sm" />
        </div>
        {/* Each placeholder occupies one message line, at the same measure as prose. */}
        <div className="flex max-w-reading flex-col text-message">
          {lines.map((width, i) => (
            <div key={i} className="flex h-[1lh] items-center">
              <Skeleton className={cn("h-[13px] rounded-sm", width)} />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

/**
 * Cold-load placeholder for the transcript: bottom-anchored turns shaped like the real
 * ones (prompt bubble, "Worked for" line, answer text) inside the same scroll column
 * and insets as `TranscriptList`, so swapping it for the transcript moves nothing.
 */
export function TranscriptSkeleton({
  turns = 2,
  className,
}: {
  turns?: number;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="transcript-skeleton"
      aria-busy="true"
      aria-label="Loading conversation"
      className={cn("relative flex min-h-0 flex-1 flex-col", className)}
    >
      <div className="flex min-h-0 flex-1 flex-col justify-end overflow-hidden px-3 sm:px-5">
        <div className="mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-col pt-3 pb-14">
          {Array.from({ length: turns }, (_, i) => (
            <TurnSkeleton key={i} index={i} />
          ))}
        </div>
      </div>
    </div>
  );
}
