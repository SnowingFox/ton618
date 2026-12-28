import type { CaptainCard, Thread } from "@ton618/core";

/** The rows of the sidebar's Captains section, in its order. Workstreams and managed connector agents stay out (TON-228, TON-606). */
export function sidebarCaptains(captains: readonly CaptainCard[], threads: readonly Thread[]): CaptainCard[] {
  const liveById = new Map(threads.map((t) => [t.id, t]));
  return captains
    .filter((c) => !c.archived && !c.captainKind)
    .map((c) => {
      const live = liveById.get(c.id); // updated by the socket
      return live
        ? { ...c, status: live.status, title: live.title || c.title, lastActivityAt: live.lastActivityAt || c.lastActivityAt }
        : c;
    })
    .sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      return Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
    });
}

/** The captain whose page follows when `id` is deleted: the row below, else the last one above. */
export function captainAfter(rows: readonly CaptainCard[], id: string): CaptainCard | undefined {
  const rest = rows.filter((c) => c.id !== id);
  const at = rows.findIndex((c) => c.id === id);
  return rest[Math.min(Math.max(at, 0), rest.length - 1)];
}
