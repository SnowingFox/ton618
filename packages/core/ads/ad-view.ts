const SHARE_IN_VIEW = 0.5;

/**
 * Calls `onSeen` once, after at least half of `element` was on screen for `ms` without a break, in a
 * tab the reader was looking at. Scrolling it away or leaving the tab starts the time again. Returns
 * the way to stop.
 */
export function whenSeen(element: Element, onSeen: () => void, ms = 1_000): () => void {
  if (typeof IntersectionObserver === "undefined" || typeof document === "undefined") return () => {};
  let inView = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const read = (entries: readonly IntersectionObserverEntry[]) => {
    const latest = entries[entries.length - 1];
    if (latest) inView = latest.intersectionRatio >= SHARE_IN_VIEW;
  };
  const watched = () => inView && document.visibilityState === "visible";
  const update = () => {
    if (!watched()) {
      clearTimeout(timer);
      timer = undefined;
    } else {
      timer ??= setTimeout(() => {
        timer = undefined;
        read(observer.takeRecords());
        if (!watched()) return;
        stop();
        onSeen();
      }, ms);
    }
  };
  const observer = new IntersectionObserver((entries) => (read(entries), update()), { threshold: SHARE_IN_VIEW });
  const stop = () => {
    clearTimeout(timer);
    observer.disconnect();
    document.removeEventListener("visibilitychange", update);
  };
  document.addEventListener("visibilitychange", update);
  observer.observe(element);
  return stop;
}
