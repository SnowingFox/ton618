import * as React from "react";
import { calculateEdgeFade, cn, edgeFadeVars } from "@ton618/ui";

const OPACITY_VARS = edgeFadeVars("transcript");
/** Longer than a chat takes to follow its end after it grew. */
const GROWTH_HOLD_MS = 100;

type ScrollFadeProps = React.ComponentPropsWithoutRef<"div"> & {
  /** A selector for the scroller, inside the same parent. */
  scroller: string;
};

/**
 * Soft fade at one edge of a chat's scroller (TON-364, TON-616), with the rule the sidebar and
 * right panel use: it shows only what is really scrolled past that edge, so nothing at that end
 * (also while older turns load), growing in over the first pixels of scrolling. Lives beside its
 * scroller and only reads it; the opacity is a CSS variable, so scrolling never re-renders React.
 */
function ScrollFade({ edge, scroller, className, ...props }: ScrollFadeProps & { edge: "top" | "bottom" }): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null);
  const applied = React.useRef<Element | null | undefined>(undefined);
  const sizes = React.useRef<ResizeObserver | null>(null);
  const seen = React.useRef({ opacity: 0, scrollTop: 0, held: 0, timer: 0 });
  const opacityVar = OPACITY_VARS[edge];

  const show = React.useCallback((opacity: number) => {
    window.clearTimeout(seen.current.timer);
    seen.current.timer = 0;
    seen.current.opacity = opacity;
    ref.current?.style.setProperty(opacityVar, String(opacity));
  }, [opacityVar]);

  const update = React.useCallback((el: Element) => {
    const fade = calculateEdgeFade(el);
    if (edge === "top") return show(fade.topOpacity);
    const now = seen.current;
    const grewBelow = fade.bottomOpacity > now.opacity && el.scrollTop >= now.scrollTop;
    now.scrollTop = el.scrollTop;
    if (!grewBelow) return show(fade.bottomOpacity);
    // A chat that follows its end scrolls there a frame or two after it grew (and after it
    // opens), so growth waits: only text the reader stays away from brings the fade.
    now.held = fade.bottomOpacity;
    now.timer ||= window.setTimeout(() => show(now.held), GROWTH_HOLD_MS);
  }, [edge, show]);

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

  // The end also moves without a scroll: an answer grows, the composer gets taller. The observer
  // runs right after layout and only when a size changed, so reading there never forces one.
  React.useLayoutEffect(() => {
    if (edge !== "bottom" || typeof ResizeObserver === "undefined") return;
    const state = seen.current;
    const observer = new ResizeObserver(() => {
      if (applied.current) update(applied.current);
    });
    sizes.current = observer;
    return () => {
      sizes.current = null;
      observer.disconnect();
      window.clearTimeout(state.timer);
      state.timer = 0;
      // Observed again if the effects run a second time (StrictMode).
      applied.current = undefined;
    };
  }, [edge, update]);

  // Every render, but it measures only when the scroller was swapped: reading the scroll
  // position on each streamed frame would force a layout.
  React.useLayoutEffect(() => {
    const el = ref.current?.parentElement?.querySelector(scroller) ?? null;
    if (applied.current === el) return;
    applied.current = el;
    seen.current.scrollTop = 0;
    show(0);
    if (el) update(el);
    sizes.current?.disconnect();
    for (const box of [el, el?.firstElementChild]) if (box) sizes.current?.observe(box);
  });

  return (
    <div
      {...props}
      ref={ref}
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute inset-x-0 z-10 h-8 from-panel from-15% via-panel/65 via-55% to-transparent transition-opacity duration-150 ease-out motion-reduce:transition-none",
        edge === "top" ? "top-0 bg-gradient-to-b" : "bottom-0 bg-gradient-to-t",
        className,
      )}
      style={{ opacity: `var(${opacityVar}, 0)` }}
    />
  );
}

/** The fade under a chat's top bar. */
export function ScrollTopFade(props: ScrollFadeProps): React.JSX.Element {
  return <ScrollFade {...props} edge="top" />;
}

/** The fade above what sits below a chat (TON-616): off once its end is reached. */
export function ScrollBottomFade(props: ScrollFadeProps): React.JSX.Element {
  return <ScrollFade {...props} edge="bottom" />;
}
