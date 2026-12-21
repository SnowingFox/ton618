import * as React from "react";
import { cn } from "@ton618/ui";

export const SIDEBAR_SCROLL_FADE_RAMP_PX = 24;

export interface SidebarScrollFadeState {
  topOpacity: number;
  bottomOpacity: number;
  overflowing: boolean;
}

export interface SidebarScrollMetrics {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
}

const clampUnit = (value: number): number => Math.min(1, Math.max(0, value));

/** Calculates edge opacity from pixel distances instead of total scroll percentage. */
export function calculateSidebarScrollFade(
  metrics: SidebarScrollMetrics,
  rampPx = SIDEBAR_SCROLL_FADE_RAMP_PX,
): SidebarScrollFadeState {
  const ramp = Math.max(1, rampPx);
  const maxScrollTop = Math.max(0, metrics.scrollHeight - metrics.clientHeight);
  if (maxScrollTop === 0) {
    return { topOpacity: 0, bottomOpacity: 0, overflowing: false };
  }

  const scrollTop = Math.max(0, Math.min(maxScrollTop, metrics.scrollTop));
  const remainingBottom = maxScrollTop - scrollTop;
  return {
    topOpacity: clampUnit(scrollTop / ramp),
    bottomOpacity: clampUnit(remainingBottom / ramp),
    overflowing: true,
  };
}

type FadeStyleTarget = { style: { setProperty(name: string, value: string): void } };

/** Applies the calculated values without a React render on every scroll frame. */
export function applySidebarScrollFade(
  viewport: SidebarScrollMetrics & FadeStyleTarget,
  target: FadeStyleTarget,
  rampPx = SIDEBAR_SCROLL_FADE_RAMP_PX,
): SidebarScrollFadeState {
  const state = calculateSidebarScrollFade(viewport, rampPx);
  target.style.setProperty("--sidebar-scroll-top-opacity", String(state.topOpacity));
  target.style.setProperty("--sidebar-scroll-bottom-opacity", String(state.bottomOpacity));
  return state;
}

export interface SidebarScrollAreaProps
  extends Omit<React.ComponentPropsWithoutRef<"div">, "children"> {
  children: React.ReactNode;
  /** Classes for the native scrolling viewport. */
  viewportClassName?: string;
  /** Classes for the content wrapper whose size is observed. */
  contentClassName?: string;
  /** Length in pixels used by each edge fade ramp. */
  fadeRampPx?: number;
}

/**
 * A native scrolling sidebar viewport with pixel-based edge fades.
 * Hide only the scrollbar. Keep native wheel, touch and keyboard scrolling.
 */
export function SidebarScrollArea({
  children,
  className,
  viewportClassName,
  contentClassName,
  fadeRampPx = SIDEBAR_SCROLL_FADE_RAMP_PX,
  ...props
}: SidebarScrollAreaProps): React.JSX.Element {
  const rootRef = React.useRef<HTMLDivElement>(null);
  const viewportRef = React.useRef<HTMLDivElement>(null);

  React.useLayoutEffect(() => {
    const root = rootRef.current;
    const viewport = viewportRef.current;
    if (!root || !viewport) return;

    const update = () => {
      applySidebarScrollFade(viewport, root, fadeRampPx);
    };

    update();
    viewport.addEventListener("scroll", update, { passive: true });

    let resizeObserver: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(update);
      resizeObserver.observe(root);
      resizeObserver.observe(viewport);
      const content = viewport.firstElementChild;
      if (content instanceof HTMLElement) resizeObserver.observe(content);
    }

    let mutationObserver: MutationObserver | undefined;
    if (typeof MutationObserver !== "undefined") {
      mutationObserver = new MutationObserver(update);
      mutationObserver.observe(viewport, { childList: true, subtree: true });
    }

    return () => {
      viewport.removeEventListener("scroll", update);
      resizeObserver?.disconnect();
      mutationObserver?.disconnect();
    };
  }, [fadeRampPx]);

  return (
    <div
      {...props}
      ref={rootRef}
      data-slot="sidebar-scroll-area"
      className={cn("relative min-h-0 flex-1", className)}
    >
      <div
        ref={viewportRef}
        data-slot="sidebar-scroll-viewport"
        tabIndex={0}
        className={cn(
          "no-scrollbar h-full min-h-0 overscroll-contain overflow-x-hidden overflow-y-auto",
          viewportClassName,
        )}
      >
        <div className={cn("flex min-h-full flex-col", contentClassName)}>{children}</div>
      </div>
      <div
        aria-hidden="true"
        className="pointer-events-none absolute top-0 right-0 left-0 z-10 h-6 bg-gradient-to-b from-chrome to-transparent transition-opacity duration-150 ease-out motion-reduce:transition-none"
        style={{ opacity: "var(--sidebar-scroll-top-opacity, 0)" }}
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute right-0 bottom-0 left-0 z-10 h-6 bg-gradient-to-t from-chrome to-transparent transition-opacity duration-150 ease-out motion-reduce:transition-none"
        style={{ opacity: "var(--sidebar-scroll-bottom-opacity, 0)" }}
      />
    </div>
  );
}
