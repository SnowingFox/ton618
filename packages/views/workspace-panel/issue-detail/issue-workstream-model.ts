import type { CaptainAvatar, WorkstreamCard } from "@ton618/core";

export interface IssueWorkstreamRoom {
  /** "active" in the reader's list, "archived" (stored title, muted), "unavailable" (no access). */
  state: "active" | "archived" | "unavailable";
  title: string;
  code?: string;
  avatar?: CaptainAvatar | null;
}

/**
 * The Workstream an issue tracks, from the active list first, then the room's own detail (an
 * archived room leaves the active list but keeps its title). Never "Untitled" for a known room.
 */
export function issueWorkstreamRoom(
  workstreamId: string,
  list: readonly WorkstreamCard[] | undefined,
  detail: WorkstreamCard | undefined,
  detailFailed: boolean,
): IssueWorkstreamRoom {
  const card = list?.find((w) => w.id === workstreamId) ?? (detail?.id === workstreamId ? detail : undefined);
  if (!card) {
    return detailFailed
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
