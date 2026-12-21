import type { CaptainAvatar, WorkstreamCard } from "@ton618/core";

export interface IssueWorkstreamRoom {
  /** "active" in the reader's list, "archived" (stored title, muted), "unavailable" (no access). */
  state: "active" | "archived" | "unavailable";
  title: string;
  code?: string;
  avatar?: CaptainAvatar | null;
}

/** HTTP statuses that definitively mean the reader can no longer open the room. */
function isGone(error: unknown): boolean {
  const status = (error as { status?: number } | null)?.status;
  return status === 404 || status === 403;
}

/**
 * The Workstream an issue tracks: the active list first, then the room's own detail (an
 * archived room leaves the active list but keeps its title). A definitive 404/403 on the
 * detail wins over any cached copy (TON-342 review L3); a transient error keeps the cached room.
 */
export function issueWorkstreamRoom(
  workstreamId: string,
  list: readonly WorkstreamCard[] | undefined,
  detail: WorkstreamCard | undefined,
  detailError: unknown,
): IssueWorkstreamRoom {
  const listed = list?.find((w) => w.id === workstreamId);
  if (!listed && isGone(detailError)) return { state: "unavailable", title: "Workstream unavailable" };
  const card = listed ?? (detail?.id === workstreamId ? detail : undefined);
  if (!card) {
    return detailError
      ? { state: "unavailable", title: "Workstream unavailable" }
      : { state: "active", title: "Workstream" };
  }
  return {
    state: card.archived ? "archived" : "active",
    title: card.title?.trim() || card.code || "Workstream",
    code: card.code,
    avatar: card.captainAvatar,
  };
}
