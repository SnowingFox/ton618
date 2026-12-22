import * as React from "react";
import { MOTION_EASE_CSS, MOTION_MS, prefersReducedMotion } from "@ton618/ui";

interface TurnArticleProps {
  turnId: string;
  /** The turn draws nothing in this chat (TON-357): a zero-height anchor for links and paging. */
  quiet: boolean;
  className?: string;
  children: React.ReactNode;
}

/**
 * The turn's root element. A running turn that ends without a word for the owner takes its Working
 * line with it: the room closes smoothly, so the messages above glide instead of jumping. History and
 * first paint never animate.
 */
export class TurnArticle extends React.Component<TurnArticleProps> {
  private article = React.createRef<HTMLElement>();
  private closing: Animation | null = null;

  override getSnapshotBeforeUpdate(prev: TurnArticleProps): number | null {
    const el = this.article.current;
    return !prev.quiet && this.props.quiet && el && prev.turnId === this.props.turnId ? el.offsetHeight : null;
  }

  override componentDidUpdate(_prev: TurnArticleProps, _state: unknown, height: number | null): void {
    if (!this.props.quiet) this.closing?.cancel();
    const el = this.article.current;
    if (!height || !el || typeof el.animate !== "function" || prefersReducedMotion()) return;
    this.closing = el.animate([{ height: `${height}px` }, { height: "0px" }], { duration: MOTION_MS.base, easing: MOTION_EASE_CSS });
  }

  override componentWillUnmount(): void {
    this.closing?.cancel();
  }

  override render(): React.ReactNode {
    const { turnId, quiet, className, children } = this.props;
    return (
      <article ref={this.article} data-slot="turn-view" data-turn-id={turnId} data-quiet={quiet ? "true" : undefined} id={`turn-${turnId}`} className={quiet ? "h-0 overflow-hidden" : className}>
        {children}
      </article>
    );
  }
}
