import * as React from "react";
import {
  EDGE_FADE_RAMP_PX,
  EdgeFadeScrollArea,
  applyEdgeFade,
  calculateEdgeFade,
  type EdgeFadeMetrics,
  type EdgeFadeState,
  type EdgeFadeStyleTarget,
} from "@ton618/ui";

export const SIDEBAR_SCROLL_FADE_RAMP_PX = EDGE_FADE_RAMP_PX;

export type SidebarScrollFadeState = EdgeFadeState;
export type SidebarScrollMetrics = EdgeFadeMetrics;

const SIDEBAR_SLOT = "sidebar-scroll";

/** Calculates edge opacity from pixel distances instead of total scroll percentage. */
export const calculateSidebarScrollFade = calculateEdgeFade;

/** Applies the calculated values without a React render on every scroll frame. */
export function applySidebarScrollFade(
  viewport: SidebarScrollMetrics & EdgeFadeStyleTarget,
  target: EdgeFadeStyleTarget,
  rampPx = SIDEBAR_SCROLL_FADE_RAMP_PX,
): SidebarScrollFadeState {
  return applyEdgeFade(viewport, target, SIDEBAR_SLOT, rampPx);
}

export interface SidebarScrollAreaProps
  extends Omit<React.ComponentPropsWithoutRef<"div">, "children"> {
  children: React.ReactNode;
  /** Classes for the native scrolling viewport. */
  viewportClassName?: string;
  /** Classes for the content wrapper whose size is observed. */
  contentClassName?: string;
  /** Length in pixels used by each edge fade ramp. */
  fadeRampPx?: number;
}

/**
 * A native scrolling sidebar viewport with pixel-based edge fades.
 * Hide only the scrollbar. Keep native wheel, touch and keyboard scrolling.
 */
export function SidebarScrollArea(props: SidebarScrollAreaProps): React.JSX.Element {
  return (
    <EdgeFadeScrollArea {...props} slot={SIDEBAR_SLOT} fadeClassName="from-chrome" hideScrollbar />
  );
}
