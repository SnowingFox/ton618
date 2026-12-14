import type { TurnAttachment } from "@ton618/core";

/** Categories in the `@` menu, in display order. */
export type MentionCategoryId =
  | "people"
  | "captains"
  | "threads"
  | "prs"
  | "skills"
  | "subagents"
  | "devices"
  | "files";

export interface MentionCategory {
  id: MentionCategoryId;
  label: string;
  description: string;
}

export const MENTION_CATEGORIES: readonly MentionCategory[] = [
  { id: "people", label: "People", description: "Tag someone in the workspace" },
  { id: "captains", label: "Captains", description: "Hand work to a Captain and its crew" },
  { id: "threads", label: "Threads", description: "Reference another thread" },
  { id: "prs", label: "Pull requests", description: "Open and recent pull requests" },
  { id: "skills", label: "Skills", description: "Skills available to the agent" },
  { id: "subagents", label: "Subagents", description: "Agents this thread launched" },
  { id: "devices", label: "Devices", description: "Cloud machines and paired computers" },
  { id: "files", label: "Files", description: "Files and folders in the workspace" },
];

/** One selectable thing in the `@` menu. */
export interface MentionEntity {
  /** Unique within the menu: `${category}:${id}`. */
  key: string;
  category: MentionCategoryId;
  /** Primary text (name, title, path basename). */
  label: string;
  /** Muted secondary text (email, "You, 2 in crew", parent folder, description). */
  subtitle?: string;
  /** Text inserted after `@` (no spaces), e.g. `TH-12`, `ton618#37`, `src/app.ts`. */
  token: string;
  /** Extra words searched besides the label and token (codes, emails, branch). */
  keywords?: string;
  /** Attachment added to the turn so the agent knows what the token refers to. */
  attachment: TurnAttachment;
  /** Category-specific payload for rendering (avatar, file kind, device status). */
  meta?: Record<string, unknown>;
}

/** A row in the menu: either a category to drill into, or an entity to insert. */
export type MentionRow =
  | { kind: "category"; category: MentionCategory }
  | { kind: "entity"; entity: MentionEntity; section?: string };

/** Match quality of `q` (lowercased, trimmed) against text: lower is better, Infinity = no match. */
export function matchScore(text: string, q: string): number {
  if (!q) return 0;
  const t = text.toLowerCase();
  if (t === q) return 0;
  if (t.startsWith(q)) return 1;
  const words = t.split(/[\s\-_/.#@:()]+/).filter(Boolean);
  if (words.some((w) => w.startsWith(q))) return 2;
  if (t.includes(q)) return 3;
  return Number.POSITIVE_INFINITY;
}

function entityScore(e: MentionEntity, q: string): number {
  return Math.min(
    matchScore(e.label, q),
    matchScore(e.token, q) + 0.5,
    e.keywords ? matchScore(e.keywords, q) + 1 : Number.POSITIVE_INFINITY,
  );
}

/** Entities of one category matching `query`, best first (input order breaks ties). */
export function rankEntities(
  entities: readonly MentionEntity[],
  query: string,
  limit = 50,
): MentionEntity[] {
  const q = query.trim().toLowerCase();
  if (!q) return entities.slice(0, limit);
  return entities
    .map((e, i) => ({ e, i, s: entityScore(e, q) }))
    .filter((x) => Number.isFinite(x.s))
    .sort((a, b) => a.s - b.s || a.i - b.i)
    .slice(0, limit)
    .map((x) => x.e);
}

/**
 * Rows for the menu:
 * - no category open and no query: the category list;
 * - a category open: its entities filtered by `query`;
 * - a query with no category open: matching categories first, then up to `perCategory`
 *   matching entities from each category, ordered by match quality then category order.
 */
export function buildMentionRows({
  query,
  category,
  entities,
  perCategory = 6,
  recent,
}: {
  query: string;
  category: MentionCategoryId | null;
  entities: Partial<Record<MentionCategoryId, readonly MentionEntity[]>>;
  perCategory?: number;
  /** Recently mentioned entities, shown above the categories when nothing is typed. */
  recent?: readonly MentionEntity[];
}): MentionRow[] {
  const q = query.trim().toLowerCase();
  if (category) {
    return rankEntities(entities[category] ?? [], q).map((entity) => ({ kind: "entity", entity }));
  }
  if (!q) {
    const recentRows: MentionRow[] = (recent ?? []).slice(0, 3).map((entity) => ({ kind: "entity", entity, section: "Recent" }));
    return [...recentRows, ...MENTION_CATEGORIES.map((c): MentionRow => ({ kind: "category", category: c }))];
  }
  const rows: MentionRow[] = MENTION_CATEGORIES.filter(
    (c) => Number.isFinite(matchScore(c.label, q)) || Number.isFinite(matchScore(c.id, q)),
  ).map((c) => ({ kind: "category", category: c }));

  const scored: { e: MentionEntity; s: number; c: number; i: number }[] = [];
  MENTION_CATEGORIES.forEach((c, ci) => {
    rankEntities(entities[c.id] ?? [], q, perCategory).forEach((e, i) => {
      scored.push({ e, s: entityScore(e, q), c: ci, i });
    });
  });
  scored.sort((a, b) => a.s - b.s || a.c - b.c || a.i - b.i);
  for (const x of scored) rows.push({ kind: "entity", entity: x.e });
  return rows;
}

/** Text inserted for an entity: `@token ` (tokens never contain spaces). */
export function mentionInsertText(entity: MentionEntity): string {
  return `@${entity.token.replace(/\s+/g, "-")} `;
}

/** Last path segment and its parent folder (`src/app/main.ts` → `main.ts`, `src/app`). */
export function splitPath(path: string): { name: string; parent: string } {
  const clean = path.replace(/\/+$/, "");
  const i = clean.lastIndexOf("/");
  return i < 0 ? { name: clean, parent: "" } : { name: clean.slice(i + 1), parent: clean.slice(0, i) };
}

/** Readable token for a person or captain name: spaces become dashes. */
export function nameToken(name: string): string {
  return name.trim().replace(/\s+/g, "-") || "someone";
}

/** Attachment kinds that represent an @-mentioned entity (rendered inline, not as a chip). */
export function isMentionAttachmentKind(kind: string): boolean {
  return (
    kind === "mention" ||
    kind === "thread" ||
    kind === "issue" ||
    kind === "pr" ||
    kind === "captain" ||
    kind === "person" ||
    kind === "device" ||
    kind === "subagent"
  );
}
