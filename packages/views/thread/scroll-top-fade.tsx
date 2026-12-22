import * as React from "react";
import { calculateEdgeFade, cn, edgeFadeVars } from "@ton618/ui";

const OPACITY_VAR = edgeFadeVars("transcript").top;

/**
 * Soft fade under a chat's top bar (TON-364), with the rule the sidebar and right panel use:
 * nothing at rest, growing in over the first pixels of scrolling. `continuesAbove` keeps it
 * full while older turns are still on the server. Lives beside its scroller (`scroller`, a
 * selector inside the same parent) and only reads it; the opacity is a CSS variable, so
 * scrolling never re-renders React.
 */
export function ScrollTopFade({
  scroller,
  continuesAbove = false,
  className,
  ...props
}: React.ComponentPropsWithoutRef<"div"> & {
  scroller: string;
  continuesAbove?: boolean;
}): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null);
  const applied = React.useRef<{ el: Element | null; continuesAbove: boolean } | null>(null);

  const update = React.useCallback(
    (el: Element | null) => {
      applied.current = { el, continuesAbove };
      const opacity = !el ? 0 : continuesAbove ? 1 : calculateEdgeFade(el).topOpacity;
      ref.current?.style.setProperty(OPACITY_VAR, String(opacity));
    },
    [continuesAbove],
  );

  // Scroll events do not bubble, but the parent sees them while capturing, so a scroller that
  // is swapped (placeholder to transcript, another thread) needs no new listener.
  React.useLayoutEffect(() => {
    const parent = ref.current?.parentElement;
    if (!parent) return;
    const onScroll = (event: Event) => {
      if (event.target instanceof Element && event.target.matches(scroller)) update(event.target);
    };
    parent.addEventListener("scroll", onScroll, { capture: true, passive: true });
    return () => parent.removeEventListener("scroll", onScroll, { capture: true });
  }, [scroller, update]);

  // Every render, but it measures only when the scroller or `continuesAbove` changed: reading
  // the scroll position on each streamed frame would force a layout.
  React.useLayoutEffect(() => {
    const el = ref.current?.parentElement?.querySelector(scroller) ?? null;
    if (applied.current?.el === el && applied.current.continuesAbove === continuesAbove) return;
    update(el);
  });

  return (
    <div
      {...props}
      ref={ref}
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute inset-x-0 top-0 z-10 h-8 bg-gradient-to-b from-panel from-15% via-panel/65 via-55% to-transparent transition-opacity duration-150 ease-out motion-reduce:transition-none",
        className,
      )}
      style={{ opacity: `var(${OPACITY_VAR}, 0)` }}
    />
  );
}
