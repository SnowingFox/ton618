import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { MOTION_EASE_CSS, MOTION_MS, prefersReducedMotion } from "@ton618/ui";
import { ChatWorkingSummary } from "./chat-working-summary";

interface SummaryProps {
  threadId: string;
  cwd?: string;
  startedAtMs?: number;
  segments: readonly { workBlocks: readonly ChatBlock[] }[];
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}

type SlotState = "working" | "reply";

interface Snapshot {
  height: number;
  ghost: HTMLElement;
}

/**
 * One measured slot for a chat turn's live state (TON-335 review M2/M2a). When Working hands over
 * to the reply, the outgoing Working is kept as a static overlay that fades out over the first
 * half, and the reply fades in over the second half (never both visible). Meanwhile the slot's
 * height eases toward the reply's current height and follows it: a ResizeObserver retargets
 * from the displayed height when the reply grows or rewraps, and a width change (a viewport
 * resize) settles at once. Content is never clipped once the handoff ends. Instant under reduced
 * motion. Only the Working → reply/none handoff animates; history and first paint never do.
 */
class LiveSlotFrame extends React.Component<{ state: SlotState; children: React.ReactNode }> {
  private slot = React.createRef<HTMLDivElement>();
  private inner = React.createRef<HTMLDivElement>();
  private stop: (() => void) | null = null;

  override getSnapshotBeforeUpdate(prev: { state: SlotState }): Snapshot | null {
    if (prev.state !== "working" || this.props.state === "working") return null;
    const slot = this.slot.current;
    const inner = this.inner.current;
    if (!slot || !inner || typeof slot.animate !== "function" || prefersReducedMotion()) return null;
    return { height: slot.offsetHeight, ghost: inner.cloneNode(true) as HTMLElement };
  }

  override componentDidUpdate(_prev: unknown, _state: unknown, snap: Snapshot | null): void {
    if (!snap) return;
    this.stop?.();
    const slot = this.slot.current!;
    const inner = this.inner.current!;
    const { ghost } = snap;
    ghost.setAttribute("aria-hidden", "true");
    ghost.setAttribute("inert", "");
    ghost.dataset.liveSlotGhost = "true";
    Object.assign(ghost.style, { position: "absolute", top: "0", left: "0", right: "0", pointerEvents: "none" });
    slot.style.position = "relative";
    slot.style.overflow = "hidden";
    slot.appendChild(ghost);

    const half = MOTION_MS.base / 2;
    const out = ghost.animate([{ opacity: 1 }, { opacity: 0 }], { duration: half, easing: "ease-out", fill: "forwards" });
    const enter = inner.animate([{ opacity: 0 }, { opacity: 1 }], { duration: half, delay: half, easing: "ease-out", fill: "backwards" });

    // The handoff ends once both fades are done and the height has caught up. Both are tracked by
    // events, which fire once per animation, each as its own task. Never wait on
    // `Animation.finished` here: it can resolve before `onfinish` runs, and asking again for an
    // animation that is already over re-queues itself forever, which froze the tab (TON-363).
    let height: Animation | null = null;
    let faded = false;
    let ended = false;
    let width = slot.clientWidth;
    const done = () => {
      if (ended) return;
      ended = true;
      observer.disconnect();
      height?.cancel();
      height = null;
      out.cancel();
      enter.cancel();
      ghost.remove();
      slot.style.position = "";
      slot.style.overflow = "";
      this.stop = null;
    };
    const settle = () => {
      if (faded && !height) done();
    };
    const stopHeight = () => {
      height?.cancel();
      height = null;
    };

    // Height follows the reply: ease from what is shown now to its current height, and again
    // whenever it grows or rewraps; a width change jumps straight to the new geometry.
    const easeTo = (from: number) => {
      stopHeight();
      const to = inner.offsetHeight;
      if (Math.abs(to - from) < 0.5) {
        settle();
        return;
      }
      const ease = slot.animate([{ height: `${from}px` }, { height: `${to}px` }], { duration: MOTION_MS.base, easing: MOTION_EASE_CSS });
      // Only the current ease counts: one replaced by a newer one reports its cancel later.
      const over = () => {
        if (height !== ease) return;
        height = null;
        settle();
      };
      ease.onfinish = over;
      ease.oncancel = over;
      height = ease;
    };
    const observer = new ResizeObserver(() => {
      if (ended) return;
      if (Math.abs(slot.clientWidth - width) >= 0.5) {
        width = slot.clientWidth;
        stopHeight();
        settle();
        return;
      }
      easeTo(slot.getBoundingClientRect().height);
    });
    enter.onfinish = () => {
      faded = true;
      settle();
    };
    enter.oncancel = done;
    easeTo(snap.height);
    observer.observe(inner);
    observer.observe(slot);
    this.stop = done;
  }

  override componentWillUnmount(): void {
    this.stop?.();
  }

  override render(): React.ReactNode {
    return (
      // Keeps the column's 4px rhythm between reply blocks; an empty slot takes no room.
      <div ref={this.slot} data-slot="chat-live-slot" data-state={this.props.state} className="[&:has(>div:empty)]:hidden">
        <div ref={this.inner} className="flex flex-col gap-1">{this.props.children}</div>
      </div>
    );
  }
}

/** The last chat segment's live state: Working while the turn works, else its reply. */
export function ChatLiveSlot({ working, summary, children }: {
  working: boolean;
  summary: SummaryProps;
  children: React.ReactNode;
}): React.JSX.Element {
  const { segments, ...rest } = summary;
  const blocks = React.useMemo(() => segments.flatMap((segment) => segment.workBlocks), [segments]);
  return (
    <LiveSlotFrame state={working ? "working" : "reply"}>
      {working ? <ChatWorkingSummary {...rest} blocks={blocks} /> : children}
    </LiveSlotFrame>
  );
}
