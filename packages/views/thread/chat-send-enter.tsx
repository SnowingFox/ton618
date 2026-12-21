import * as React from "react";
import { sendAgeMs } from "@ton618/core";
import { MOTION_EASE_CSS, prefersReducedMotion } from "@ton618/ui";

/** Length of the send entrance (ms): inside the 180–220ms the composer and rows use. */
export const SEND_ENTER_MS = 200;

/**
 * How far into its entrance a send is, from when this tab sent it (in memory only, TON-335).
 * Null once over, and always null for anything this tab did not just send: history, a restored
 * snapshot, a reload or another tab never animate. The optimistic row and its confirmed turn
 * share the send, so a remount during the swap resumes instead of restarting.
 */
export function sendEntranceElapsed(ageMs: number | undefined): number | null {
  if (ageMs === undefined || ageMs < 0 || ageMs >= SEND_ENTER_MS) return null;
  return ageMs;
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
    const elapsed = sendEntranceElapsed(sendAgeMs(enterKey));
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
