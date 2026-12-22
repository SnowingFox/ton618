import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { MOTION_ENTER_MS, MOTION_EXIT_MS, MOTION_TEXT_EASE_CSS, prefersReducedMotion } from "@ton618/ui";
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

/**
 * One slot for a chat turn's live state (TON-335 review M2/M2a, TON-389). When it changes (Working
 * hands over to the reply, or the turn goes on after one), what was there stays as a still overlay
 * that fades out, and then the new content fades in: never both at once. The new content has its own
 * size from the start and is never clipped; the row smooths the change of height (absorb-height), so
 * nothing here moves with a reply that keeps growing. Instant under reduced motion. History and first
 * paint never move.
 */
class LiveSlotFrame extends React.Component<{ state: SlotState; children: React.ReactNode }> {
  private slot = React.createRef<HTMLDivElement>();
  private inner = React.createRef<HTMLDivElement>();
  private stop: (() => void) | null = null;

  /** A still copy of what is on screen now, or null when nothing should fade. */
  override getSnapshotBeforeUpdate(prev: { state: SlotState }): HTMLElement | null {
    if (prev.state === this.props.state) return null;
    const inner = this.inner.current;
    if (!inner?.offsetHeight || typeof inner.animate !== "function" || prefersReducedMotion()) return null;
    return inner.cloneNode(true) as HTMLElement;
  }

  override componentDidUpdate(_prev: unknown, _state: unknown, ghost: HTMLElement | null): void {
    if (!ghost) return;
    this.stop?.();
    const slot = this.slot.current!;
    ghost.setAttribute("aria-hidden", "true");
    ghost.setAttribute("inert", "");
    ghost.dataset.liveSlotGhost = "true";
    Object.assign(ghost.style, { position: "absolute", top: "0", left: "0", right: "0", pointerEvents: "none" });
    slot.style.position = "relative";
    slot.appendChild(ghost);

    const out = ghost.animate([{ opacity: 1 }, { opacity: 0 }], { duration: MOTION_EXIT_MS, easing: "ease-out", fill: "forwards" });
    const enter = this.inner.current!.animate([{ opacity: 0 }, { opacity: 1 }], { duration: MOTION_ENTER_MS, delay: MOTION_EXIT_MS, easing: MOTION_TEXT_EASE_CSS, fill: "backwards" });

    // The end is reported by event, once. Never wait on `Animation.finished` here: it can resolve
    // before `onfinish` runs, and asking again for an animation that is already over re-queues itself
    // forever, which froze the tab (TON-363).
    let ended = false;
    const done = () => {
      if (ended) return;
      ended = true;
      out.cancel();
      enter.cancel();
      ghost.remove();
      slot.style.position = "";
      this.stop = null;
    };
    enter.onfinish = done;
    enter.oncancel = done;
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
