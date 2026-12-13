import type {
  FavoriteModelSlot,
  HarnessId,
  ModelCatalogEntry,
} from "@ton618/core";

/** Identity of a catalog entry: the same model key can be served by several routes. */
export function modelEntryKey(
  entry: Pick<ModelCatalogEntry, "key" | "routeId">,
): string {
  return `${entry.key}::${entry.routeId}`;
}

/**
 * Strict harness compatibility: a model is only usable with a harness that is
 * listed in its `harnesses`. Entries without a harness list are never offered,
 * so e.g. DeepSeek/Claude/Gemini are never sent to Codex.
 */
export function isModelCompatible(
  entry: Pick<ModelCatalogEntry, "harnesses">,
  harness: HarnessId,
): boolean {
  return Array.isArray(entry.harnesses) && entry.harnesses.includes(harness);
}

/**
 * A compatible entry can only be picked when it isn't disabled. Disabled entries (Official
 * without a gateway, a subscription that isn't connected) stay listed with a Connect action.
 */
export function isModelSelectable(
  entry: Pick<ModelCatalogEntry, "harnesses" | "disabled">,
  harness: HarnessId,
): boolean {
  return isModelCompatible(entry, harness) && !entry.disabled;
}

export function filterCompatibleModels(
  models: readonly ModelCatalogEntry[],
  harness: HarnessId,
): ModelCatalogEntry[] {
  return models.filter((m) => isModelCompatible(m, harness));
}

export interface CurrentModelRef {
  modelKey?: string | null;
  routeId?: string | null;
}

function normalizeName(name: string): string {
  return name.toLowerCase().replace(/[\s_-]+/g, " ").trim();
}

/** Name identity used to group the same model served by different routes. */
export function modelNameKey(name: string): string {
  return normalizeName(name);
}

interface RoutePreference {
  routeId?: string;
  routeKind?: string;
}

/** First candidate on the same route, then the same route kind, then the first. */
function preferRoute(
  candidates: readonly ModelCatalogEntry[],
  pref: RoutePreference,
): ModelCatalogEntry | undefined {
  if (candidates.length === 0) return undefined;
  if (pref.routeId) {
    const sameRoute = candidates.find((m) => m.routeId === pref.routeId);
    if (sameRoute) return sameRoute;
  }
  if (pref.routeKind) {
    const sameKind = candidates.find((m) => m.routeKind === pref.routeKind);
    if (sameKind) return sameKind;
  }
  return candidates[0];
}

/**
 * Pick the best model for `harness`, given what is currently selected.
 *
 * Order: the current model itself (if compatible) → the same model key on another
 * route → the same model name on another route → a favorite → a featured model →
 * the first compatible model. Within a tier the current route (then the current
 * route kind, e.g. subscription vs Magpie) wins ties.
 * Disabled entries are never picked. Returns `undefined` when no runnable model supports the harness.
 */
export function pickCompatibleModel(
  models: readonly ModelCatalogEntry[],
  harness: HarnessId,
  current?: CurrentModelRef | null,
  favorites: readonly FavoriteModelSlot[] = [],
): ModelCatalogEntry | undefined {
  // Never auto-pick an entry that can't run yet.
  const compatible = models.filter((m) => isModelSelectable(m, harness));
  if (compatible.length === 0) return undefined;

  const currentKey = current?.modelKey ?? undefined;
  const currentRoute = current?.routeId ?? undefined;
  const currentEntry = currentKey
    ? findModelEntry(models, currentKey, currentRoute)
    : undefined;
  const pref: RoutePreference = {
    routeId: currentRoute,
    routeKind: currentEntry?.routeKind,
  };

  if (currentKey) {
    const exact = compatible.find(
      (m) => m.key === currentKey && m.routeId === currentRoute,
    );
    if (exact) return exact;

    const sameKey = preferRoute(
      compatible.filter((m) => m.key === currentKey),
      pref,
    );
    if (sameKey) return sameKey;

    if (currentEntry) {
      const name = normalizeName(currentEntry.name);
      const sameName = compatible.filter((m) => normalizeName(m.name) === name);
      const pick =
        preferRoute(
          sameName.filter((m) => m.featured),
          pref,
        ) ?? preferRoute(sameName, pref);
      if (pick) return pick;
    }
  }

  for (const fav of favorites) {
    const hit = compatible.find(
      (m) => m.key === fav.modelKey && m.routeId === fav.routeId,
    );
    if (hit) return hit;
  }

  const featured = preferRoute(
    compatible.filter((m) => m.featured && !m.older),
    pref,
  );
  if (featured) return featured;

  return (
    preferRoute(
      compatible.filter((m) => !m.older),
      pref,
    ) ?? compatible[0]
  );
}

/** Resolve the active catalog entry among `models` (no fallback to other models). */
export function findModelEntry(
  models: readonly ModelCatalogEntry[],
  modelKey: string | null | undefined,
  routeId: string | null | undefined,
): ModelCatalogEntry | undefined {
  if (!modelKey) return undefined;
  return (
    models.find((m) => m.key === modelKey && m.routeId === routeId) ??
    models.find((m) => m.key === modelKey)
  );
}
