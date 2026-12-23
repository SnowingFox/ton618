import * as React from "react";
import { localSendIdFor } from "@ton618/core";
import type { RowOrigin } from "@ton618/ui";

/**
 * How each turn came into the chat (TON-389): already there or loaded above, sent from this tab (which
 * has its own entrance, chat-send-enter), or arrived at the end while the viewer was looking. Several
 * at once are a catch-up after a reconnect and just appear.
 */
export function useTurnOrigins(turnIds: readonly string[], settled: boolean): (turnId: string) => RowOrigin {
  const known = React.useRef(new Set<string>());
  const origins = React.useRef(new Map<string, RowOrigin>());
  const last = turnIds.findLastIndex((id) => known.current.has(id));
  const added = settled && last >= 0 ? turnIds.slice(last + 1) : [];
  for (const id of added) {
    if (id.startsWith("optimistic-") || localSendIdFor(id)) origins.current.set(id, "sent");
    else if (added.length === 1) origins.current.set(id, "arrived");
  }
  React.useEffect(() => {
    known.current = new Set(turnIds);
  }, [turnIds]);
  return (turnId) => origins.current.get(turnId) ?? "history";
}
