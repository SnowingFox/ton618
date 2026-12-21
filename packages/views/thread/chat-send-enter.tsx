import * as React from "react";
import { MOTION_EASE_CSS, prefersReducedMotion } from "@ton618/ui";

/** Length of the send entrance (ms): inside the 180–220ms the composer and rows use. */
export const SEND_ENTER_MS = 200;

/*
 * When each send's entrance started, by its client send id (the optimistic turn or steer id).
 * The optimistic row and the confirmed turn share that id, so a remount during the swap resumes
 * the same entrance instead of restarting it. Two sends never share an id, even with equal text,
 * and history (no send id) never enters (TON-335).
 */
const starts = new Map<string, number>();

function prune(now: number): void {
  for (const [key, at] of starts) if (now - at > 2_000) starts.delete(key);
}

/** Starts (or resumes) a send's entrance; returns ms already elapsed, or null once it is over. */
export function claimSendEntrance(sendId: string, now: number): number | null {
  prune(now);
  const started = starts.get(sendId);
  if (started === undefined) {
    starts.set(sendId, now);
    return 0;
  }
  const elapsed = now - started;
  return elapsed < SEND_ENTER_MS ? elapsed : null;
}

/**
 * Entrance for a message the viewer just sent or steered: the row opens from zero height, so the
 * transcript glides up instead of jumping, while the bubble fades in with a slight rise and scale
 * from the composer side. Web Animations only (no re-render), skipped under reduced motion.
 * The wrapper always renders, with or without `enterKey`, so its children never remount (an open
 * edit draft survives the optimistic → confirmed swap). `fade={false}` keeps the row's own
 * entrance and adds just the height glide.
 */
export function ChatSendEnter({
  enterKey,
  fade = true,
  children,
}: {
  enterKey?: string;
  fade?: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null);
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!enterKey || !el || typeof el.animate !== "function" || prefersReducedMotion()) return;
    const elapsed = claimSendEntrance(enterKey, performance.now());
    if (elapsed === null) return;
    const timing: KeyframeAnimationOptions = { duration: SEND_ENTER_MS, delay: -elapsed, easing: MOTION_EASE_CSS };
    el.style.overflow = "hidden";
    const height = el.animate([{ height: "0px" }, { height: `${el.offsetHeight}px` }], timing);
    const inner = el.firstElementChild;
    const bubble = fade && inner
      ? inner.animate(
          [
            { opacity: 0, transform: "translateY(6px) scale(0.985)" },
            { opacity: 1, transform: "none" },
          ],
          timing,
        )
      : null;
    const clear = () => {
      el.style.overflow = "";
    };
    height.onfinish = clear;
    return () => {
      height.cancel();
      bubble?.cancel();
      clear();
    };
  }, [enterKey, fade]);
  return (
    <div ref={ref} data-slot="chat-send-enter" data-send-id={enterKey}>
      <div className="origin-bottom-right">{children}</div>
    </div>
  );
}
