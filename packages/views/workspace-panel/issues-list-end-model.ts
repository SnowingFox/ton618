/**
 * The end-of-list row of one paged panel list (TON-338 v3): "Show N more" while the server cursor
 * says more rows exist, a quiet retry after a failed page, nothing otherwise. "More" comes from
 * the cursor, never from counts, so a full last page never offers a row that isn't there.
 */

export type ListEndRow =
  | { kind: "none" }
  | { kind: "more"; count: number; loading: boolean }
  | { kind: "retry"; loading: boolean };

export function listEndRow(input: {
  /** The server's continuation; absent when the list is complete. */
  nextCursor: string | undefined;
  /** Rows in the group or list (server count), for the "Show N more" label. */
  total: number;
  shown: number;
  pageSize: number;
  loading: boolean;
  failed: boolean;
}): ListEndRow {
  if (!input.nextCursor) return { kind: "none" };
  if (input.failed) return { kind: "retry", loading: input.loading };
  // The count only labels the button; a stale count never shows 0 or a negative while the server
  // still reports rows past the cursor.
  const remaining = input.total - input.shown;
  const count = remaining > 0 ? Math.min(input.pageSize, remaining) : input.pageSize;
  return { kind: "more", count, loading: input.loading };
}
