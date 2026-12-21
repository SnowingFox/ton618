/**
 * Client-side "Show N more" paging for long lists that are already loaded (TON-338): the list
 * renders a first page and each "Show more" reveals the next page. Counts shown elsewhere (group
 * headers, tab badges) keep using the full list; only the rendered rows are windowed.
 */

export interface ShowMoreWindow<T> {
  /** Rows to render now. */
  visible: readonly T[];
  /** Rows not rendered yet. */
  hiddenCount: number;
  /** How many rows the next "Show more" reveals (0 when everything is visible). */
  nextCount: number;
}

/** Normalizes a page size to a whole number of at least one row. */
function pageSizeOf(pageSize: number): number {
  return Math.max(1, Math.floor(pageSize));
}

/** Rows visible for `limit` (the first page when `limit` is undefined). */
export function showMoreWindow<T>(
  items: readonly T[],
  limit: number | undefined,
  pageSize: number,
): ShowMoreWindow<T> {
  const size = pageSizeOf(pageSize);
  const shown = Math.max(size, Math.floor(limit ?? size));
  if (items.length <= shown) return { visible: items, hiddenCount: 0, nextCount: 0 };
  const hiddenCount = items.length - shown;
  return {
    visible: items.slice(0, shown),
    hiddenCount,
    nextCount: Math.min(size, hiddenCount),
  };
}

/** The limit after one more "Show more" click, never past the list length. */
export function nextShowMoreLimit(
  limit: number | undefined,
  total: number,
  pageSize: number,
): number {
  const size = pageSizeOf(pageSize);
  const current = Math.max(size, Math.floor(limit ?? size));
  return Math.min(Math.max(total, size), current + size);
}
