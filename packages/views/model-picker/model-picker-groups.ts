import type {
  EffortLevel,
  FavoriteModelSlot,
  ModelCatalogEntry,
  ModelConnectTarget,
  ModelGroupingMode,
} from "@ton618/core";
import { getModelRouteMeta, resolveModelBrandLogo, resolveRouteLogo } from "../common/format";
import { modelEntryKey, modelNameKey } from "./model-compat";

export type GroupKind =
  | "favorites"
  | "featured"
  | "route"
  | "provider"
  | "search"
  | "older";

export interface PickerRow {
  /** `${groupId}:${entryKey}` — unique per rendered row, so the same model in two groups never double-highlights. */
  rowId: string;
  entry: ModelCatalogEntry;
  showMeta: boolean;
  scopeLabel?: string;
}

export interface PickerGroup {
  id: string;
  label: string;
  kind: GroupKind;
  logo?: string;
  rows: PickerRow[];
}

const BRAND_LABELS: Record<string, string> = {
  anthropic: "Anthropic",
  openai: "OpenAI",
  google: "Google",
  deepseek: "DeepSeek",
  grok: "xAI",
  kimi: "Moonshot AI",
  zai: "Z.ai",
  qwen: "Qwen",
  minimax: "MiniMax",
  cursor: "Cursor",
  mistral: "Mistral",
  openrouter: "OpenRouter",
  magpie: "Magpie",
};
const BRAND_ORDER = Object.keys(BRAND_LABELS);
const ROUTE_KIND_ORDER = ["subscription", "magpie", "byok", "builtin", "official"];

export const POPOVER_WIDTH = 320;
export const CARD_WIDTH = 288;
export const CARD_GAP = 11;
export const RAIL_WIDTH = 37;
export const VIEWPORT_MARGIN = 8;

export function kindRank(entry: ModelCatalogEntry): number {
  const idx = ROUTE_KIND_ORDER.indexOf(entry.routeKind);
  return idx === -1 ? ROUTE_KIND_ORDER.length : idx;
}

/** Settings → Models deep link that opens a provider's connect sheet. */
export function connectPath(target: ModelConnectTarget): string {
  return `/settings/models?connect=${encodeURIComponent(target)}`;
}

function brandLabel(id: string): string {
  return Object.hasOwn(BRAND_LABELS, id)
    ? BRAND_LABELS[id]!
    : id.charAt(0).toUpperCase() + id.slice(1);
}

export function clampEffort(
  efforts: readonly EffortLevel[],
  effort: EffortLevel,
): EffortLevel {
  if (efforts.length === 0 || efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? effort;
}

function searchTier(entry: ModelCatalogEntry, q: string): number {
  const name = entry.name.toLowerCase();
  if (name.startsWith(q)) return 0;
  if (name.split(/[\s\-_/.@]+/).some((w) => w.startsWith(q))) return 1;
  return 2;
}

// Route names already distinguish most duplicates. Only add a scope where
// the same visible model and connection names occur in both groups.
export function scopeLabels(entries: readonly ModelCatalogEntry[]) {
  const key = (m: ModelCatalogEntry) =>
    JSON.stringify([modelNameKey(m.name), getModelRouteMeta(m)]);
  const seen = new Map<string, string>();
  const duplicates = new Set<string>();
  for (const entry of entries) {
    if (!entry.routeScope) continue;
    const id = key(entry);
    if (seen.has(id) && seen.get(id) !== entry.routeScope) duplicates.add(id);
    seen.set(id, entry.routeScope);
  }
  return (entry: ModelCatalogEntry) => {
    if (!entry.routeScope || !duplicates.has(key(entry))) return undefined;
    return entry.routeScope === "personal" ? "Personal" : "Workspace";
  };
}

function labelDuplicateScopes(groups: PickerGroup[], olderRows: PickerRow[]) {
  const rows = groups.flatMap((g) => g.rows).concat(olderRows);
  const label = scopeLabels(rows.map((row) => row.entry));
  for (const row of rows) row.scopeLabel = label(row.entry);
  return { groups, olderRows };
}

export function buildPickerGroups({
  harnessModels,
  favorites,
  modelGrouping,
  query,
}: {
  harnessModels: readonly ModelCatalogEntry[];
  favorites: readonly FavoriteModelSlot[];
  modelGrouping: ModelGroupingMode;
  query: string;
}): { groups: PickerGroup[]; olderRows: PickerRow[] } {
  const result: PickerGroup[] = [];
  if (query) {
    const matches = harnessModels
      .filter((m) =>
        [m.name, m.key, m.provider, m.routeLabel, m.badge ?? ""].some((v) =>
          v.toLowerCase().includes(query),
        ),
      )
      .map((m, i) => ({ m, i }))
      .sort(
        (a, b) =>
          searchTier(a.m, query) - searchTier(b.m, query) ||
          Number(Boolean(a.m.older)) - Number(Boolean(b.m.older)) ||
          kindRank(a.m) - kindRank(b.m) ||
          a.i - b.i,
      )
      .map(({ m }) => m);
    result.push({
      id: "search",
      label: "Results",
      kind: "search",
      rows: matches.map((entry) => ({
        rowId: `search:${modelEntryKey(entry)}`,
        entry,
        showMeta: true,
      })),
    });
    return labelDuplicateScopes(result, []);
  }

  const current = harnessModels.filter((m) => !m.older);
  const older = harnessModels.filter((m) => m.older);

  const favoriteEntries = favorites
    .map((fav) =>
      current.find((m) => m.key === fav.modelKey && m.routeId === fav.routeId),
    )
    .filter((m): m is ModelCatalogEntry => Boolean(m));
  if (favoriteEntries.length > 0) {
    result.push({
      id: "favorites",
      label: "Favorites",
      kind: "favorites",
      rows: favoriteEntries.map((entry) => ({
        rowId: `favorites:${modelEntryKey(entry)}`,
        entry,
        showMeta: true,
      })),
    });
  }

  const featured = current.filter((m) => m.featured);
  if (featured.length > 0) {
    result.push({
      id: "featured",
      label: "Featured",
      kind: "featured",
      rows: featured
        .map((m, i) => ({ m, i }))
        .sort((a, b) => kindRank(a.m) - kindRank(b.m) || a.i - b.i)
        .map(({ m: entry }) => ({
          rowId: `featured:${modelEntryKey(entry)}`,
          entry,
          showMeta: true,
        })),
    });
  }

  const buckets = new Map<string, PickerGroup>();
  for (const entry of current) {
    const byRoute = modelGrouping === "route";
    const brand = resolveModelBrandLogo(entry);
    // The Official catalog lists one model per maker (anthropic/…, openai/…, qwen/…), so
    // even when grouping by route it splits into one group per maker.
    const official = byRoute && entry.routeKind === "official";
    const id = official
      ? `route:official:${brand}`
      : byRoute
        ? `route:${entry.routeId}`
        : `provider:${brand}`;
    let group = buckets.get(id);
    if (!group) {
      group = {
        id,
        label: official
          ? `${brandLabel(brand)} · ${entry.routeLabel || "Official"}`
          : byRoute
            ? entry.routeLabel
            : brandLabel(brand),
        kind: byRoute && !official ? "route" : "provider",
        logo:
          byRoute && !official
            ? resolveRouteLogo(entry.routeKind, entry.routeId, entry.provider)
            : brand,
        rows: [],
      };
      buckets.set(id, group);
    }
    group.rows.push({
      rowId: `${id}:${modelEntryKey(entry)}`,
      entry,
      showMeta: !(byRoute && entry.routeKind !== "magpie"),
    });
  }

  const bucketList = [...buckets.values()];
  const brandRank = (g: PickerGroup) => {
    const i = BRAND_ORDER.indexOf(g.logo ?? "");
    return i === -1 ? 99 : i;
  };
  for (const group of bucketList) {
    group.rows = group.rows
      .map((r, i) => ({ r, i }))
      .sort((a, b) => kindRank(a.r.entry) - kindRank(b.r.entry) || a.i - b.i)
      .map(({ r }) => r);
  }
  bucketList.sort((a, b) => {
    if (modelGrouping === "route") {
      const ka = a.rows[0] ? kindRank(a.rows[0].entry) : 99;
      const kb = b.rows[0] ? kindRank(b.rows[0].entry) : 99;
      return (
        ka - kb ||
        brandRank(a) - brandRank(b) ||
        a.label.localeCompare(b.label)
      );
    }
    return brandRank(a) - brandRank(b) || a.label.localeCompare(b.label);
  });
  result.push(...bucketList);

  return labelDuplicateScopes(
    result,
    older.map((entry) => ({
      rowId: `older:${modelEntryKey(entry)}`,
      entry,
      showMeta: true,
    })),
  );
}

export function listAlternateRoutes(
  harnessModels: readonly ModelCatalogEntry[],
  cardModel: ModelCatalogEntry | undefined,
): ModelCatalogEntry[] {
  if (!cardModel) return [];
  const name = modelNameKey(cardModel.name);
  return harnessModels
    .filter((m) => modelNameKey(m.name) === name)
    .map((m, i) => ({ m, i }))
    .sort((a, b) => kindRank(a.m) - kindRank(b.m) || a.i - b.i)
    .map(({ m }) => m)
    .slice(0, 4);
}
