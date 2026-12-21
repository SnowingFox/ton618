import type { PairedDevice } from "@ton618/core";

/** Keep identifiers only. A connected card must always resolve from the live list. */
export interface PairingWatch {
  session: string;
  known: Set<string>;
  freshId?: string;
}

export function observePairing(
  previous: PairingWatch | null,
  session: string,
  userId: string | undefined,
  devices: readonly PairedDevice[] | undefined,
  kinds: readonly string[],
): PairingWatch | null {
  const current = previous?.session === session ? previous : null;
  if (!devices || !userId) return current;
  const live = devices.filter((d) => !d.revokedAt && kinds.includes(d.kind) && d.ownerUserId === userId);
  const known = new Set(live.map((d) => d.nodeId));
  const freshId =
    current?.freshId && known.has(current.freshId)
      ? current.freshId
      : current && live.find((d) => !current.known.has(d.nodeId))?.nodeId;
  return { session, known, freshId: freshId ?? undefined };
}
