import * as React from "react";
import { localSendIdFor } from "@ton618/core";

/**
 * Stable React keys for transcript rows (TON-335 review M1b). A row's key is resolved once,
 * when its turn first appears in the list, and kept until the turn leaves it:
 *
 * - an optimistic turn is keyed by its own id;
 * - a real turn that confirms a send this tab made takes that send's key (so the optimistic row
 *   and its confirmed turn are one row and an open edit survives the swap);
 * - a turn made of waiting messages takes the row of the first of them (TON-433);
 * - any other turn is keyed by its id.
 *
 * The key is never recomputed for a mounted row, so evicting an old mapping from the in-memory
 * send registry cannot remount it and discard an unsaved edit. Keys are released when their
 * turn leaves the list, so the map stays the size of the list.
 */
export function useStableTurnKeys(turnIds: readonly string[], waitedKey?: (turnId: string) => string | undefined): (turnId: string) => string {
  const keysRef = React.useRef(new Map<string, string>());
  const keys = keysRef.current;
  const present = new Set(turnIds);
  for (const id of [...keys.keys()]) if (!present.has(id)) keys.delete(id);
  const taken = new Set(keys.values());
  for (const id of turnIds) {
    if (keys.has(id)) continue;
    const send = waitedKey?.(id) ?? localSendIdFor(id);
    // Two rows on screen never share a key: a send key still held by another row stays there.
    const key = send && !taken.has(send) ? send : id;
    keys.set(id, key);
    taken.add(key);
  }
  return (turnId) => keys.get(turnId) ?? turnId;
}
