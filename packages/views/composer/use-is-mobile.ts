import * as React from "react";

const MOBILE_MEDIA_QUERY = "(max-width: 639.98px)";

function subscribe(onStoreChange: () => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => {};
  }
  const mql = window.matchMedia(MOBILE_MEDIA_QUERY);
  mql.addEventListener("change", onStoreChange);
  return () => mql.removeEventListener("change", onStoreChange);
}

/** The same answer read once, for a click handler. */
export function isMobileViewport(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia(MOBILE_MEDIA_QUERY).matches;
}

function getServerSnapshot(): boolean {
  return false;
}

/** True when the viewport is narrower than 640px (phone layout). */
export function useIsMobile(): boolean {
  return React.useSyncExternalStore(subscribe, isMobileViewport, getServerSnapshot);
}
