import * as React from "react";
import { passHeights } from "@ton618/ui";

function findTurnRow(scroller: HTMLElement, turnId: string): HTMLElement | null {
  const id = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(turnId) : turnId;
  return scroller.querySelector<HTMLElement>(`[data-transcript-turn="${id}"]`);
}

interface PrependAnchorProps {
  /** First rendered turn: when it changes, turns were added (or removed) above. */
  firstTurnId: string | undefined;
  scrollRef: React.RefObject<HTMLDivElement | null>;
  /** Called after the scroll position was corrected (so the scroll it causes is ignored). */
  onCorrected: () => void;
  children: React.ReactNode;
}

interface PrependAnchorSnapshot {
  turnId: string;
  bottom: number;
}

/**
 * Keeps the reading position when a page is added above. Right before React changes the DOM it
 * notes the first turn drawn on screen and where it ends; right after (before paint) it scrolls so
 * that turn ends there again. The end, not the start: when the page above turns out to have the
 * same sender, that turn loses its name line, and its messages must not move (TON-382). Taken at
 * commit time, not when the page was asked for, so a scroll made while a page loads is never
 * undone. The browser's own scroll anchoring usually already did the same; this covers what it
 * skips (a scroller sitting at offset 0).
 */
export class PrependScrollAnchor extends React.Component<PrependAnchorProps> {
  private held: PrependAnchorSnapshot | null = null;

  override getSnapshotBeforeUpdate(prevProps: PrependAnchorProps): PrependAnchorSnapshot | null {
    if (!prevProps.firstTurnId || prevProps.firstTurnId === this.props.firstTurnId) return null;
    const el = this.props.scrollRef.current;
    if (!el) return null;
    const elTop = el.getBoundingClientRect().top;
    const rows = el.querySelectorAll<HTMLElement>("[data-transcript-turn]");
    for (let i = 0; i < rows.length; i += 1) {
      const rect = rows[i]!.getBoundingClientRect();
      // A silent turn has no height: held in place, it lets the message below it move.
      if (rect.height > 0 && rect.bottom > elTop + 1) {
        return { turnId: rows[i]!.dataset.transcriptTurn!, bottom: rect.bottom - elTop };
      }
    }
    return null;
  }

  override componentDidUpdate(
    _prevProps: PrependAnchorProps,
    _prevState: unknown,
    snapshot: PrependAnchorSnapshot | null,
  ): void {
    if (snapshot) {
      passHeights();
      this.hold(snapshot);
      // Below a silent turn, a message learns only now who is above it and can drop its name line in
      // a follow-up render. This one joins it, so the position is held once more before paint.
      this.held = snapshot;
      this.forceUpdate();
    } else if (this.held) {
      const held = this.held;
      this.held = null;
      this.hold(held);
    }
  }

  private hold(snapshot: PrependAnchorSnapshot): void {
    const el = this.props.scrollRef.current;
    const node = el && findTurnRow(el, snapshot.turnId);
    if (!node) return;
    const delta = node.getBoundingClientRect().bottom - el.getBoundingClientRect().top - snapshot.bottom;
    if (Math.abs(delta) > 0.5) {
      el.scrollTop += delta;
      this.props.onCorrected();
    }
  }

  override render(): React.ReactNode {
    return this.props.children;
  }
}
