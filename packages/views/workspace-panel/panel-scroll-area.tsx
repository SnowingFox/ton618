import * as React from "react";
import { EdgeFadeScrollArea, cn } from "@ton618/ui";

export const PANEL_SCROLL_SLOT = "panel-scroll";

/**
 * The scroll container for right workspace panel tab bodies (TON-338). Content fades under the
 * tab bar at the top and into the panel edge at the bottom instead of hard-cutting, with the
 * same pixel-ramp fades as the left sidebar. The thin app scrollbar stays visible, so the fades
 * stop short of its track.
 */
export function PanelScrollArea({
  children,
  className,
  viewportClassName,
  contentClassName,
}: {
  children: React.ReactNode;
  className?: string;
  /** Classes for the native scrolling viewport. */
  viewportClassName?: string;
  /** Classes for the content wrapper (padding, gaps). */
  contentClassName?: string;
}): React.JSX.Element {
  return (
    <EdgeFadeScrollArea
      slot={PANEL_SCROLL_SLOT}
      fadeClassName="from-panel right-1.5"
      hideScrollbar={false}
      className={className}
      viewportClassName={viewportClassName}
      contentClassName={cn("min-w-0", contentClassName)}
    >
      {children}
    </EdgeFadeScrollArea>
  );
}
