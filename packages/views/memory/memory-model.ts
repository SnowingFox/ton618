import {
  CAPTAIN_MEMORY_KINDS,
  type CaptainMemory,
  type CaptainMemoryKind,
} from "@ton618/core";

export interface MemoryKindMeta {
  label: string;
  plural: string;
  description: string;
}

export const MEMORY_KIND_META: Record<CaptainMemoryKind, MemoryKindMeta> = {
  decision: {
    label: "Decision",
    plural: "Decisions",
    description: "Choices agreed on and why",
  },
  convention: {
    label: "Convention",
    plural: "Conventions",
    description: "Rules and patterns to follow",
  },
  preference: {
    label: "Preference",
    plural: "Preferences",
    description: "How the owner or team likes work done",
  },
  learning: {
    label: "Learning",
    plural: "Learnings",
    description: "Gotchas and lessons from prior work",
  },
  fact: {
    label: "Fact",
    plural: "Facts",
    description: "Durable context about this project or goal",
  },
};

export interface MemoryKindGroup {
  kind: CaptainMemoryKind;
  label: string;
  entries: CaptainMemory[];
}

function compareEntries(a: CaptainMemory, b: CaptainMemory): number {
  if (a.archived !== b.archived) return a.archived ? 1 : -1;
  if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
  if (a.updatedAt !== b.updatedAt) return a.updatedAt > b.updatedAt ? -1 : 1;
  if (a.createdAt !== b.createdAt) return a.createdAt > b.createdAt ? -1 : 1;
  return a.id.localeCompare(b.id);
}

/** Top N active entries for the right-pane Overview card (pinned first, then newest). */
export function selectOverviewMemories(
  entries: readonly CaptainMemory[],
  limit = 3,
): CaptainMemory[] {
  return entries
    .filter((entry) => !entry.archived)
    .slice()
    .sort(compareEntries)
    .slice(0, limit);
}

/** Filter entries by free-text search across text, detail, author, and kind label. */
export function filterMemories(
  entries: readonly CaptainMemory[],
  query: string,
): CaptainMemory[] {
  const q = query.trim().toLowerCase();
  if (!q) return entries.slice();
  return entries.filter((entry) => {
    const kindLabel = MEMORY_KIND_META[entry.kind]?.label.toLowerCase() ?? "";
    return (
      entry.text.toLowerCase().includes(q) ||
      (entry.detail?.toLowerCase().includes(q) ?? false) ||
      (entry.authorName?.toLowerCase().includes(q) ?? false) ||
      kindLabel.includes(q)
    );
  });
}

/** Group entries in canonical kind order, omitting empty groups and sorting pinned-first inside each group. */
export function groupMemoriesByKind(
  entries: readonly CaptainMemory[],
): MemoryKindGroup[] {
  const byKind = new Map<CaptainMemoryKind, CaptainMemory[]>();
  for (const kind of CAPTAIN_MEMORY_KINDS) {
    byKind.set(kind, []);
  }
  for (const entry of entries) {
    const bucket = byKind.get(entry.kind) ?? byKind.get("fact")!;
    bucket.push(entry);
  }
  const groups: MemoryKindGroup[] = [];
  for (const kind of CAPTAIN_MEMORY_KINDS) {
    const items = byKind.get(kind) ?? [];
    if (items.length === 0) continue;
    items.sort(compareEntries);
    groups.push({
      kind,
      label: MEMORY_KIND_META[kind].plural,
      entries: items,
    });
  }
  return groups;
}

/** Human-readable author/source tag shown in muted metadata. */
export function formatMemoryAuthor(entry: CaptainMemory): string {
  const name = entry.authorName?.trim();
  if (entry.source === "import") {
    return name && name !== "MEMORY.md" ? `${name} · imported` : "Imported";
  }
  if (entry.source === "agent") {
    return name ? `${name} · agent` : "Agent";
  }
  return name || "Owner";
}

const SHORT_DATE_FMT = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
});

/** Crisp short date label (`Dec 20`) for entry metadata. */
export function formatMemoryDate(iso: string | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return SHORT_DATE_FMT.format(new Date(ms));
}
