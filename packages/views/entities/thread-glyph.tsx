import * as React from "react";
import { MessageCircle } from "lucide-react";
import { isThreadStatusWorking, useThreadLiveStatus, type ThreadStatus } from "@ton618/core";
import { DotGridLoader, cn } from "@ton618/ui";

export interface ThreadGlyphProps {
  /** The thread's id: its live status is read from the query caches (TON-138). */
  threadId?: string;
  /** The status carried on the reference; used when no cache knows the thread. */
  status?: ThreadStatus | string;
  /** Box size in px (the icon and the loader share it, so nothing shifts). Default 14. */
  size?: number;
  /**
   * Height of the text line the glyph belongs to (a row's title line, e.g. 18 for
   * `text-label`). The glyph is centered on that line, so in a top-aligned two-line row it
   * lines up with the title, not with the middle of the row. Defaults to `size`.
   */
  line?: number;
  /** Hover title, e.g. "TH-12 Fix the checkout flow". */
  title?: string;
  /** Icon shown at rest instead of the chat square (e.g. the local/cloud device glyph). */
  restIcon?: React.ReactNode;
  /**
   * The thread sleeps until a pending wake-up (TON-168, `isThreadWaiting`): the same dot grid,
   * slower (Capy thread states). Working wins when both are true.
   */
  waiting?: boolean;
  /** Draw a still, muted dot grid when the thread stopped on an error (rows and lists). */
  showFailed?: boolean;
  className?: string;
}

/** Frame interval of the Waiting dot grid: about 3x slower than Working's sweep. */
export const WAITING_DOT_GRID_INTERVAL_MS = 360;

/** Which of the glyph's states to draw: working > waiting > failed > rest. Pure, for tests. */
export function threadGlyphState(
  status: ThreadStatus | string | undefined,
  waiting: boolean | undefined,
  showFailed = false,
): "working" | "waiting" | "failed" | "rest" {
  if (isThreadStatusWorking(status)) return "working";
  if (waiting) return "waiting";
  if (showFailed && status === "error") return "failed";
  return "rest";
}

/** Title line height of the thread rows (`text-label`): their glyph centers on it. */
export const THREAD_ROW_TITLE_LINE = 18;

/**
 * A thread's one glyph (TON-138): an icon at rest (the square chat icon by default, or
 * `restIcon`), the pixel dot loader while the thread works. Both sit in the same fixed box in
 * the same muted color, so a row or chip never shifts when its thread starts or stops. The
 * status is live: a chip in an old message shows what the thread is doing now.
 */
export function ThreadGlyph({
  threadId,
  status,
  size = 14,
  line,
  title,
  restIcon,
  waiting,
  showFailed,
  className,
}: ThreadGlyphProps): React.JSX.Element {
  const live = useThreadLiveStatus(threadId, status as ThreadStatus | undefined);
  const state = threadGlyphState(live, waiting, showFailed);
  const working = state === "working";
  // The dot grid draws edge to edge; at the icon's box size it reads heavier than an
  // outlined icon, so keep it proportional (8px on 12px inline chips, 10px on 14px rows).
  const loaderSize = Math.max(8, Math.round(size * 0.7));
  return (
    <span
      aria-hidden={state === "rest" ? true : undefined}
      data-slot="thread-glyph"
      data-working={working || undefined}
      data-state={state}
      title={title}
      className={cn(
        "inline-grid shrink-0 place-items-center text-muted-foreground-2",
        state === "failed" && "text-destructive/70",
        className,
      )}
      style={{ width: size, height: Math.max(size, line ?? size) }}
    >
      {working ? (
        <DotGridLoader size={loaderSize} label="Working" />
      ) : state === "waiting" ? (
        <DotGridLoader size={loaderSize} label="Waiting" intervalMs={WAITING_DOT_GRID_INTERVAL_MS} />
      ) : state === "failed" ? (
        // A still, muted grid: the thread stopped on an error (no motion, no red fill).
        <DotGridLoader size={loaderSize} label="Failed" intervalMs={0} className="opacity-80" />
      ) : (
        (restIcon ?? <MessageCircle strokeWidth={1.75} style={{ width: size, height: size }} />)
      )}
    </span>
  );
}
