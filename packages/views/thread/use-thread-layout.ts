import * as React from "react";
import type { SideSheetPresentation } from "@galaxia/ui";

/** Phones: side views and task lists open full screen like a pushed page. */
export const THREAD_PHONE_QUERY = "(max-width: 639.98px)";
/** Below this main-panel width the side view slides over the transcript. */
export const THREAD_DOCK_MIN_WIDTH = 860;

export interface ThreadLayout {
  /** Attach to the thread page's main content container (transcript + side view). */
  containerRef: (node: HTMLDivElement | null) => void;
  /** How right-hand side views present at the current size. */
  mode: SideSheetPresentation;
  isPhone: boolean;
  /** Measured width of the main content container in px. */
  width: number;
}

export function getThreadSidePresentation(
  width: number,
  isPhone: boolean,
): SideSheetPresentation {
  if (isPhone) return "fullscreen";
  return width < THREAD_DOCK_MIN_WIDTH ? "overlay" : "docked";
}

function readIsPhone(): boolean {
  return typeof window !== "undefined" && typeof window.matchMedia === "function"
    ? window.matchMedia(THREAD_PHONE_QUERY).matches
    : false;
}

/**
 * Measures the thread page's main panel (not just the viewport: the sidebar
 * and window chrome eat into it) and decides how side views present.
 */
export function useThreadLayout(): ThreadLayout {
  const [node, setNode] = React.useState<HTMLDivElement | null>(null);
  const [width, setWidth] = React.useState<number>(() =>
    typeof window === "undefined" ? THREAD_DOCK_MIN_WIDTH : window.innerWidth,
  );
  const [isPhone, setIsPhone] = React.useState<boolean>(readIsPhone);

  React.useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const query = window.matchMedia(THREAD_PHONE_QUERY);
    const update = () => setIsPhone(query.matches);
    update();
    query.addEventListener("change", update);
    return () => query.removeEventListener("change", update);
  }, []);

  React.useLayoutEffect(() => {
    if (!node) return;
    setWidth(node.clientWidth);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const next = entries[0]?.contentRect.width ?? node.clientWidth;
      setWidth((prev) => (Math.abs(prev - next) < 1 ? prev : next));
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [node]);

  return {
    containerRef: setNode,
    mode: getThreadSidePresentation(width, isPhone),
    isPhone,
    width,
  };
}
