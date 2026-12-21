import * as React from "react";
import { prefersReducedMotion } from "@ton618/ui";

/** Horizontal and vertical padding of the answer bubble (px-2.5 / py-1.5), border-box. */
const PAD_X = 20;
const PAD_Y = 12;

/**
 * While a reply streams, the bubble eases to its content's size instead of snapping (TON-335):
 * the content box is measured (it lays out at its natural width, capped at the anchor's own max
 * width so it wraps exactly like the settled bubble) and the bubble's width and height follow it
 * through a short transition. Styles are written straight to
 * the element from the observer, so growth never re-renders React (TON-147). Off when the reply
 * is done (the bubble returns to its normal fit-content size, which matches the last frame) and
 * under reduced motion.
 */
export function useAnswerGrowth(
  bubbleRef: React.RefObject<HTMLDivElement | null>,
  contentRef: React.RefObject<HTMLDivElement | null>,
  active: boolean,
): boolean {
  const enabled = active && !prefersReducedMotion();
  React.useLayoutEffect(() => {
    const bubble = bubbleRef.current;
    const content = contentRef.current;
    const anchor = bubble?.parentElement;
    const row = anchor?.parentElement;
    if (!enabled || !bubble || !content || !anchor || !row || typeof ResizeObserver === "undefined") return;
    // The anchor's max width (77%/80%/92%/100% by breakpoint and tables) against the row width.
    let cap = -1;
    const capContent = (): boolean => {
      const max = getComputedStyle(anchor).maxWidth;
      const pct = max.endsWith("%") ? Number.parseFloat(max) / 100 : Number.NaN;
      const next = Number.isFinite(pct) ? row.clientWidth * pct : Number.parseFloat(max) || row.clientWidth;
      if (Math.abs(next - cap) < 0.5) return false;
      cap = next;
      content.style.maxWidth = `${Math.max(0, cap - PAD_X)}px`;
      return true;
    };
    const apply = () => {
      bubble.style.width = `${content.offsetWidth + PAD_X}px`;
      bubble.style.height = `${content.offsetHeight + PAD_Y}px`;
    };
    capContent();
    apply();
    const observer = new ResizeObserver(apply);
    observer.observe(content);
    const rowObserver = new ResizeObserver(() => {
      // Only a real width or cap change (a viewport resize) re-caps instantly; the row's own
      // height changing as the reply grows is feedback and must not cancel the easing (L1).
      if (!capContent()) return;
      bubble.style.transition = "none";
      apply();
      void bubble.offsetWidth;
      bubble.style.transition = "";
    });
    rowObserver.observe(row);
    return () => {
      observer.disconnect();
      rowObserver.disconnect();
      bubble.style.width = "";
      bubble.style.height = "";
      content.style.maxWidth = "";
    };
  }, [bubbleRef, contentRef, enabled]);
  return enabled;
}
