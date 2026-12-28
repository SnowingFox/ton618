import type { CaptainCard } from "@ton618/core";

/** Scope chips on `/captains` (`Captains` tab), matching Devices and Projects. */
export const CAPTAIN_SCOPES = ["All", "Yours", "Workspace"] as const;
export type CaptainListScope = (typeof CAPTAIN_SCOPES)[number];

export interface CaptainSections {
  yours: CaptainCard[];
  workspace: CaptainCard[];
}

/** Regular captains only: never archived, never workstreams, never managed connector agents. */
export function isRegularCaptain(
  c: Pick<CaptainCard, "archived" | "captainKind"> | undefined,
): boolean {
  if (!c || c.archived) return false;
  const kind = c.captainKind ?? "";
  return kind === "";
}

/** Personal ("Your captains") vs workspace-shared ("Workspace captains"). */
export function isPersonalCaptain(
  c: Pick<CaptainCard, "visibility" | "createdByUserId">,
  viewerUserId?: string,
): boolean {
  if (c.visibility === "private") return true;
  if (c.visibility === "workspace") return false;
  return Boolean(viewerUserId && c.createdByUserId === viewerUserId);
}

/** Short scope label shown on the right of each Captain row. */
export function captainRowScopeLabel(
  c: Pick<CaptainCard, "visibility" | "editorUserIds" | "createdByUserId">,
  viewerUserId?: string,
): string {
  if (!isPersonalCaptain(c, viewerUserId)) return "Workspace";
  const editors = c.editorUserIds?.length ?? 0;
  return editors > 0 ? `${editors + 1} people` : "Personal";
}

/** Pinned first, then newest activity, with stable title/id tie-breaker. */
export function orderCaptains(captains: readonly CaptainCard[]): CaptainCard[] {
  return [...captains].sort((a, b) => {
    if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
    const at = Date.parse(a.lastActivityAt) || 0;
    const bt = Date.parse(b.lastActivityAt) || 0;
    if (at !== bt) return bt - at;
    return (a.title || a.id).localeCompare(b.title || b.id);
  });
}

export function matchesCaptainQuery(
  c: CaptainCard & { ownerName?: string },
  query: string,
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [
    c.title,
    c.captainDescription,
    c.targetName,
    c.runOn === "cloud" ? "cloud" : undefined,
    c.modelKey,
    c.harness,
    c.ownerName,
  ]
    .filter(Boolean)
    .join("\n")
    .toLowerCase()
    .includes(q);
}

/** Partition regular captains into "Your captains" and "Workspace captains" for the active scope. */
export function partitionCaptains(
  captains: readonly CaptainCard[],
  scope: CaptainListScope,
  viewerUserId?: string,
): CaptainSections {
  const regular = orderCaptains(captains.filter(isRegularCaptain));
  const shows = (target: CaptainListScope) => scope === "All" || scope === target;
  return {
    yours: shows("Yours") ? regular.filter((c) => isPersonalCaptain(c, viewerUserId)) : [],
    workspace: shows("Workspace") ? regular.filter((c) => !isPersonalCaptain(c, viewerUserId)) : [],
  };
}

/** Compact runtime + model + crew summary shown in the middle metadata column. */
export function captainRowMeta(
  c: Pick<CaptainCard, "runOn" | "targetName" | "modelKey" | "openCrewCount" | "crewCount" | "captainDescription">,
  modelLabel?: string,
): string {
  const runtime = c.runOn === "cloud" ? "Cloud" : c.targetName?.trim();
  const crew =
    c.openCrewCount > 0
      ? `${c.openCrewCount} active crew`
      : c.crewCount > 0
        ? `${c.crewCount} crew`
        : undefined;
  const parts = [runtime, modelLabel || c.modelKey, crew].filter(Boolean);
  if (parts.length > 0) return parts.join(" · ");
  return c.captainDescription?.trim() || "No activity yet";
}
