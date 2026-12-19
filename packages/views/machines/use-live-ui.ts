import * as React from "react";

/**
 * Wall-clock `Date.now()` that re-renders every `intervalMs` while `enabled`. Used for
 * live countdowns (idle sleep timer, keep-awake remaining) so they tick without refetching.
 */
export function useNow(intervalMs = 1000, enabled = true): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!enabled) return;
    setNow(Date.now());
    const id = window.setInterval(() => setNow(Date.now()), intervalMs);
    return () => window.clearInterval(id);
  }, [enabled, intervalMs]);
  return now;
}

const COUNT_PREFIX = "galaxia.skeleton-count.";

function readCount(key: string, fallback: number): number {
  try {
    const raw = window.localStorage.getItem(COUNT_PREFIX + key);
    const n = raw === null ? Number.NaN : Number(raw);
    return Number.isInteger(n) && n >= 0 ? n : fallback;
  } catch {
    return fallback;
  }
}

/**
 * How many skeleton rows to show for a list while it loads: the length it had last time
 * (clamped to `max`), so a reload renders the same footprint instead of growing on arrival.
 */
export function useSkeletonCount(
  key: string,
  count: number | undefined,
  fallback = 2,
  max = 8,
  min = 1,
): number {
  const [remembered] = React.useState(() =>
    typeof window === "undefined" ? fallback : readCount(key, fallback),
  );
  React.useEffect(() => {
    if (count === undefined) return;
    try {
      window.localStorage.setItem(COUNT_PREFIX + key, String(count));
    } catch {
      // Storage unavailable (private mode); fall back to the default count next time.
    }
  }, [count, key]);
  return Math.max(min, Math.min(max, remembered));
}
