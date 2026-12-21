import * as React from "react";
import { flushSync } from "react-dom";
import { ChevronDown } from "lucide-react";
import { Pressable, cn } from "@ton618/ui";

/** Collapsed height of a long chat bubble (~15 lines at 13.5px / 1.58). */
const COLLAPSED_MESSAGE_PX = 320;
/** Only collapse when it hides a meaningful amount, so "Show more" never reveals one line. */
const COLLAPSE_SLACK_PX = 96;
const COLLAPSED_FADE = "linear-gradient(to bottom, black calc(100% - 56px), transparent)";
const COLLAPSED_MESSAGE_STYLE: React.CSSProperties = {
  maxHeight: COLLAPSED_MESSAGE_PX,
  maskImage: COLLAPSED_FADE,
  WebkitMaskImage: COLLAPSED_FADE,
};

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
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const innerRef = React.useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = React.useState(false);
  const [overflows, setOverflows] = React.useState(false);

  React.useEffect(() => {
    const inner = innerRef.current;
    if (!inner || typeof ResizeObserver === "undefined") return;
    let current = false;
    const observer = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const height = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
      const next = height > COLLAPSED_MESSAGE_PX + COLLAPSE_SLACK_PX;
      if (next === current) return;
      current = next;
      flushSync(() => setOverflows(next));
    });
    observer.observe(inner);
    return () => observer.disconnect();
  }, []);

  const collapsed = overflows && !expanded;
  return (
    <>
      <div
        data-slot="message-collapsible"
        data-collapsed={collapsed || undefined}
        style={collapsed ? COLLAPSED_MESSAGE_STYLE : undefined}
        className={cn("relative", collapsed && "overflow-hidden")}
      >
        <div ref={innerRef}>{children}</div>
      </div>
      {overflows && (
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
