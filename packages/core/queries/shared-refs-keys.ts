import type { Query } from "@tanstack/react-query";

/** Cards of what messages hand over (TON-428): `[root, viewer, source thread or captain, "quote" | "drive", item]`. */
export const SHARED_REFS_ROOT = ["shared-refs"] as const;

/** Whether a card shows something out of `source`, a thread's or captain's id, or its code once the card was read. */
export function isSharedFrom({ queryKey, state }: Query, source: string): boolean {
  return queryKey[2] === source || (state.data as { threadCode?: string } | undefined)?.threadCode === source;
}
