import type { TurnAttachment } from "@galaxia/core";
import { mentionDisplayText, withMentionToken } from "./mention-tokens";

/** Categories in the `@` menu, in display order. */
export type MentionCategoryId =
  | "people"
  | "captains"
  | "threads"
  | "issues"
  | "prs"
  | "skills"
  | "subagents"
  | "devices"
  | "files";

export interface MentionCategory {
  id: MentionCategoryId;
  label: string;
  description: string;
  /** Typed after `@` to open this category: `@captain:` lists captains (TON-186). */
  prefix: string;
}

export const MENTION_CATEGORIES: readonly MentionCategory[] = [
  { id: "people", label: "People", description: "Tag someone in the workspace", prefix: "person" },
  { id: "captains", label: "Captains", description: "Hand work to a Captain and its crew", prefix: "captain" },
  { id: "threads", label: "Threads", description: "Reference another thread", prefix: "thread" },
  { id: "issues", label: "Issues", description: "Issues in this workspace", prefix: "issue" },
  { id: "prs", label: "Pull requests", description: "Open and recent pull requests", prefix: "pr" },
  { id: "skills", label: "Skills", description: "Skills available to the agent", prefix: "skill" },
  { id: "subagents", label: "Subagents", description: "Agents this thread launched", prefix: "subagent" },
  { id: "devices", label: "Devices", description: "Your computers and SSH hosts", prefix: "device" },
  { id: "files", label: "Files", description: "Files and folders in the workspace", prefix: "file" },
];

/** Prefix words (singular, plural and a common typo) that open a category. */
const PREFIX_CATEGORY: Readonly<Record<string, MentionCategoryId>> = {
  person: "people",
  persons: "people",
  people: "people",
  captain: "captains",
  captains: "captains",
  captins: "captains",
  thread: "threads",
  threads: "threads",
  issue: "issues",
  issues: "issues",
  pr: "prs",
  prs: "prs",
  skill: "skills",
  skills: "skills",
  subagent: "subagents",
  subagents: "subagents",
  device: "devices",
  devices: "devices",
  file: "files",
  files: "files",
};

/**
 * Splits the text typed after `@` into a category and a search: `captain:ton` opens Captains
 * filtered by `galaxia`; anything else is a search across every category.
 */
export function parseMentionQuery(query: string): {
  category: MentionCategoryId | null;
  query: string;
  /** Length of the `kind:` part (0 without one). */
  prefixLength: number;
} {
  const m = /^([a-z]+):/i.exec(query);
  const category = m ? PREFIX_CATEGORY[m[1]!.toLowerCase()] : undefined;
  if (!m || !category) return { category: null, query, prefixLength: 0 };
  return { category, query: query.slice(m[0].length), prefixLength: m[0].length };
}

/** The `kind:` text that opens a category (`captains` → `captain:`). */
export function mentionCategoryPrefix(id: MentionCategoryId): string {
  return `${MENTION_CATEGORIES.find((c) => c.id === id)?.prefix ?? id}:`;
}

/** One selectable thing in the `@` menu. */
export interface MentionEntity {
  /** Unique within the menu: `${category}:${id}`. */
  key: string;
  category: MentionCategoryId;
  /** Primary text (name, title, path basename). */
  label: string;
  /** Muted secondary text (email, "You, 2 in crew", parent folder, description). */
  subtitle?: string;
  /** The entity's short handle (no spaces), searched like the label: `galaxia`, `TH-12`, `37`. */
  token: string;
  /** Extra words searched besides the label and token (codes, emails, branch). */
  keywords?: string;
  /**
   * Attachment added to the turn so the agent knows what the token refers to. Its `token` is
   * the prefixed form written in the message (`captain:galaxia`).
   */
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

/**
 * Text inserted in the composer for an entity, with a trailing space: a skill is `@name`; every
 * other kind is its chip (the icon slot and the name, no prefix), sent as `@captain:galaxia`.
 */
export function mentionInsertText(entity: MentionEntity): string {
  if (entity.category === "skills") return `@${entity.token.replace(/\s+/g, "-")} `;
  return `${mentionDisplayText(mentionAttachment(entity))} `;
}

/** The entity's attachment with its prefixed token (also for recents saved before tokens). */
export function mentionAttachment(entity: MentionEntity): TurnAttachment {
  return entity.category === "skills" ? entity.attachment : withMentionToken(entity.attachment);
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

export { isMentionAttachmentKind } from "./mention-tokens";
