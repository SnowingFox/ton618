import * as React from "react";
import { ContentFollower, prefersReducedMotion } from "@ton618/ui";

/**
 * A reply's bubble follows its text as it streams, and any change after that (an image that loads, code
 * that gets its colours), without a render per step (TON-147, TON-389). A reply that was already there
 * when the chat opened never moves. Nothing runs while the size stays the same, and everything is
 * instant under reduced motion.
 */
export function useAnswerGrowth(
  bubbleRef: React.RefObject<HTMLDivElement | null>,
  contentRef: React.RefObject<HTMLDivElement | null>,
  streaming: boolean,
): void {
  const [streamed, setStreamed] = React.useState(streaming);
  if (streaming && !streamed) setStreamed(true);
  const follower = React.useRef<ContentFollower | null>(null);
  React.useLayoutEffect(() => {
    const box = bubbleRef.current;
    const content = contentRef.current;
    const anchor = box?.parentElement;
    const row = anchor?.parentElement;
    if (!streamed || prefersReducedMotion() || !box || !content || !anchor || !row || typeof ResizeObserver === "undefined") return;
    const follow = new ContentFollower({
      box,
      content,
      frame: row,
      // The anchor's max width: 77%, 92% or, with a table in it, the whole row.
      maxWidth: () => {
        const max = getComputedStyle(anchor).maxWidth;
        const style = getComputedStyle(row);
        const room = Number.parseFloat(style.width) - Number.parseFloat(style.paddingLeft) - Number.parseFloat(style.paddingRight);
        return max.endsWith("%") ? (room * Number.parseFloat(max)) / 100 : Number.parseFloat(max) || room;
      },
    });
    follower.current = follow;
    return () => {
      follow.stop();
      follower.current = null;
    };
  }, [bubbleRef, contentRef, streamed]);
  React.useLayoutEffect(() => {
    const follow = follower.current;
    if (!follow) return;
    follow.hold = streaming;
    if (!streaming) follow.settle();
  }, [streaming, streamed]);
}
