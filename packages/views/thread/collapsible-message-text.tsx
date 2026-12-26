import * as React from "react";
import { flushSync } from "react-dom";
import { ChevronDown } from "lucide-react";
import { Pressable, cn } from "@ton618/ui";
import { useMessageRow } from "./waiting-row";

/** Approximate height budget for a long chat bubble. */
const COLLAPSED_MESSAGE_PX = 320;
/** Only collapse when it hides a meaningful amount, so "Show more" never reveals one line. */
const COLLAPSE_SLACK_PX = 96;

function collapsedStyle(height: number): React.CSSProperties {
  const fade = `linear-gradient(to bottom, black calc(100% - ${Math.min(56, Math.round(height / 3))}px), transparent)`;
  return { maxHeight: height, maskImage: fade, WebkitMaskImage: fade };
}

/**
 * Clamps long message text to `COLLAPSED_MESSAGE_PX` with a fade and a Show more /
 * Show less toggle. Short messages render unchanged. The measured height is the
 * natural content height, so the toggle only appears when collapsing helps.
 *
 * The height comes from a ResizeObserver on an unclamped inner box, so mounting a
 * message never forces a synchronous layout. The observer runs after layout and
 * before paint; when the decision flips it commits synchronously so a long message
 * is already clamped on its first frame.
 */
export function CollapsibleMessageText({
  children,
  lines,
}: {
  children: React.ReactNode;
  /** Collapse to this many lines instead (a crew message in the chat). */
  lines?: number;
}): React.JSX.Element {
  const { waiting } = useMessageRow();
  const innerRef = React.useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = React.useState(false);
  const [cutoff, setCutoff] = React.useState<number | null>(null);
  const currentCutoff = React.useRef<number | null>(null);

  React.useEffect(() => {
    const inner = innerRef.current;
    if (!inner || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const height = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
      // Crew reports fold by line count. Read the rendered Markdown line box, not a
      // second copy of the type scale. Ordinary messages keep their pixel budget.
      const line = lines ? parseFloat(getComputedStyle(inner.firstElementChild ?? inner).lineHeight) : 0;
      const cap = lines ? Math.round(lines * line) : COLLAPSED_MESSAGE_PX;
      const next = height > cap + (lines ? line : COLLAPSE_SLACK_PX) ? cap : null;
      if (next === currentCutoff.current) return;
      currentCutoff.current = next;
      flushSync(() => setCutoff(next));
    });
    observer.observe(inner);
    return () => observer.disconnect();
  }, [lines]);

  const collapsed = cutoff !== null && !expanded;
  return (
    <>
      <div
        data-slot="message-collapsible"
        data-collapsed={collapsed || undefined}
        style={collapsed ? collapsedStyle(cutoff) : undefined}
        className={cn("relative transition-opacity duration-200", collapsed && "overflow-hidden", waiting && "opacity-60")}
      >
        <div ref={innerRef}>{children}</div>
      </div>
      {cutoff !== null && (
        <Pressable
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            setExpanded((v) => !v);
          }}
          onDoubleClick={(e) => e.stopPropagation()}
          aria-expanded={expanded}
          className="mt-1 inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:text-foreground [[data-mine=true]_&]:text-chat-bubble-mine-foreground/80 [[data-mine=true]_&]:hover:text-chat-bubble-mine-foreground [[data-mine=true]_&]:focus-visible:text-chat-bubble-mine-foreground"
        >
          <span>{expanded ? "Show less" : "Show more"}</span>
          <ChevronDown
            className={cn(
              "size-3 transition-transform duration-150",
              expanded && "rotate-180",
            )}
          />
        </Pressable>
      )}
    </>
  );
}
