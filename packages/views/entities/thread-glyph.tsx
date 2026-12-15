import * as React from "react";
import { MessageSquare } from "lucide-react";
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
  className?: string;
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
  className,
}: ThreadGlyphProps): React.JSX.Element {
  const live = useThreadLiveStatus(threadId, status as ThreadStatus | undefined);
  const working = isThreadStatusWorking(live);
  // The dot grid draws edge to edge; at the icon's box size it reads larger than the
  // outlined square, so it sits a touch smaller inside the same box.
  const loaderSize = Math.max(8, Math.round(size * 0.78));
  return (
    <span
      aria-hidden={working ? undefined : true}
      data-slot="thread-glyph"
      data-working={working || undefined}
      title={title}
      className={cn("inline-grid shrink-0 place-items-center text-muted-foreground-2", className)}
      style={{ width: size, height: Math.max(size, line ?? size) }}
    >
      {working ? (
        <DotGridLoader size={loaderSize} label="Working" />
      ) : (
        (restIcon ?? <MessageSquare strokeWidth={1.75} style={{ width: size, height: size }} />)
      )}
    </span>
  );
}
