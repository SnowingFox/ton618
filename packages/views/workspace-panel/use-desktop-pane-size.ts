import * as React from "react";
import { DESKTOP_RESIZE_DEBOUNCE_MS, clampDesktopGeometry, shouldResizeDesktop, type DesktopGeometry } from "./desktop-tab-model";

export interface DesktopPaneSizeOptions {
  hostRef: React.RefObject<HTMLDivElement | null>;
  sandboxIdRef: React.RefObject<string>;
  /** The size that the remote desktop has, as far as we know. */
  remoteRef: React.RefObject<DesktopGeometry | null>;
  enabled: boolean;
  resizeRef: React.RefObject<(size: { id: string; width: number; height: number }) => Promise<unknown>>;
}

/**
 * Follow the pane size cleanly via debounced `ton618-desktop resize WxH` (paired with noVNC's native RFB `resizeSession`), so
 * docked panels, fullscreen, and 390px mobile fill edge-to-edge with zero letterbox bands.
 */
export function useDesktopPaneSize({ hostRef, sandboxIdRef, remoteRef, enabled, resizeRef }: DesktopPaneSizeOptions): void {
  React.useEffect(() => {
    const host = hostRef.current;
    if (!host || typeof ResizeObserver === "undefined" || !enabled) return;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const scheduleResize = () => {
      const targetId = sandboxIdRef.current;
      if (!targetId) return;
      const geom = clampDesktopGeometry(host.clientWidth, host.clientHeight);
      if (!geom || !shouldResizeDesktop(remoteRef.current, geom)) return;
      clearTimeout(timer);
      timer = setTimeout(() => {
        const fresh = clampDesktopGeometry(host.clientWidth, host.clientHeight);
        if (!fresh || !shouldResizeDesktop(remoteRef.current, fresh)) return;
        remoteRef.current = fresh;
        void resizeRef.current({ id: targetId, width: fresh.width, height: fresh.height }).catch(() => {
          // If the remote cannot resize, scaleViewport keeps the framebuffer cleanly fitted.
        });
      }, DESKTOP_RESIZE_DEBOUNCE_MS);
    };

    const ro = new ResizeObserver(scheduleResize);
    ro.observe(host);
    scheduleResize();
    return () => {
      ro.disconnect();
      clearTimeout(timer);
    };
  }, [enabled, hostRef, sandboxIdRef, remoteRef, resizeRef]);
}
