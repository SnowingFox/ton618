import * as React from "react";
import { MOTION_EASE_CSS, prefersReducedMotion } from "@ton618/ui";

/** Length of the send entrance (ms): inside the 180–220ms the composer and rows use. */
export const SEND_ENTER_MS = 200;

/*
 * When each entrance started, by key. The optimistic bubble is replaced by the real turn (a new
 * row) a moment after sending; the real row resumes the same entrance instead of restarting it
 * or snapping to its end.
 */
const starts = new Map<string, number>();

function prune(now: number): void {
  for (const [key, at] of starts) if (now - at > 2_000) starts.delete(key);
}

/** True while a message with this key is still entering (render-time check, no state). */
export function isSendEntering(key: string): boolean {
  const at = starts.get(key);
  return at !== undefined && performance.now() - at < SEND_ENTER_MS;
}

/**
 * Entrance for a message the viewer just sent or steered (TON-335): the row opens from zero
 * height, so the transcript glides up instead of jumping, while the bubble fades in with a slight
 * rise and scale from the composer side. Web Animations only (no re-render), skipped under
 * reduced motion. `fade={false}` keeps the row's own entrance and adds just the height glide.
 */
export function ChatSendEnter({
  enterKey,
  fade = true,
  children,
}: {
  enterKey: string;
  fade?: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null);
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof el.animate !== "function" || prefersReducedMotion()) return;
    const now = performance.now();
    prune(now);
    const started = starts.get(enterKey) ?? now;
    starts.set(enterKey, started);
    const elapsed = now - started;
    if (elapsed >= SEND_ENTER_MS) return;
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
    <div ref={ref} data-slot="chat-send-enter">
      <div className="origin-bottom-right">{children}</div>
    </div>
  );
}
