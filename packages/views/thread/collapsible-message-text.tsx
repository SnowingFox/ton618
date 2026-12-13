import * as React from "react";
import { ChevronDown } from "lucide-react";
import { cn } from "@ton618/ui";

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
 */
export function CollapsibleMessageText({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const contentRef = React.useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = React.useState(false);
  const [overflows, setOverflows] = React.useState(false);

  React.useLayoutEffect(() => {
    const el = contentRef.current;
    if (!el) return;
    const measure = () =>
      setOverflows(el.scrollHeight > COLLAPSED_MESSAGE_PX + COLLAPSE_SLACK_PX);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const collapsed = overflows && !expanded;
  return (
    <>
      <div
        ref={contentRef}
        data-slot="message-collapsible"
        data-collapsed={collapsed || undefined}
        style={collapsed ? COLLAPSED_MESSAGE_STYLE : undefined}
        className={cn("relative", collapsed && "overflow-hidden")}
      >
        {children}
      </div>
      {overflows && (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            setExpanded((v) => !v);
          }}
          onDoubleClick={(e) => e.stopPropagation()}
          aria-expanded={expanded}
          className="mt-1 inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:text-foreground"
        >
          <span>{expanded ? "Show less" : "Show more"}</span>
          <ChevronDown
            className={cn(
              "size-3 transition-transform duration-150",
              expanded && "rotate-180",
            )}
          />
        </button>
      )}
    </>
  );
}
