import type {
  EffortLevel,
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
 * Codes for entries the picker lists but doesn't let you pick (TON-144): a CLI subscription found
 * on a device that you haven't connected, or one signed out there. Other unavailable entries
 * (Official supply) stay selectable and fail at run time with a fix.
 */
const BLOCKING_CODES = new Set(["not_connected", "signed_out"]);

/**
 * Why a compatible entry can't be picked here, as a short muted label in the shared setup-state
 * words (TON-146 R2): "Found" (a CLI login found on a device, one Connect away) or "Signed out";
 * undefined when it can be picked. The fix lives in Settings > Models.
 */
export function unpickableReason(
  entry: Pick<ModelCatalogEntry, "unavailable" | "unavailableCode" | "unavailableReason" | "signedOut">,
): string | undefined {
  if (entry.signedOut || entry.unavailableCode === "signed_out") return "Signed out";
  if (entry.unavailable && entry.unavailableCode && BLOCKING_CODES.has(entry.unavailableCode)) {
    return "Found";
  }
  return undefined;
}

/**
 * A compatible entry can be picked unless its route needs a click first (a found CLI
 * subscription, TON-144). Other unavailable routes fail at run time with an actionable error.
 */
export function isModelSelectable(
  entry: Pick<ModelCatalogEntry, "harnesses" | "unavailable" | "unavailableCode" | "unavailableReason" | "signedOut">,
  harness: HarnessId,
): boolean {
  return isModelCompatible(entry, harness) && !unpickableReason(entry);
}

/** The catalog hints this entry's route can run now (used only to prefer a default). */
export function isModelRunnable(entry: Pick<ModelCatalogEntry, "unavailable">): boolean {
  return !entry.unavailable;
}

/**
 * Whether pickers list this entry. A subscription whose CLI is signed out on the user's computer
 * (no web sign-in) is not offered (TON-130); the current model is always listed so a thread
 * already on it still shows what it runs.
 */
export function isModelOffered(
  entry: Pick<ModelCatalogEntry, "key" | "routeId" | "signedOut" | "unavailable" | "unavailableCode" | "unavailableReason">,
  current?: CurrentModelRef | null,
): boolean {
  if (!unpickableReason(entry)) return true;
  return Boolean(
    current?.modelKey && entry.key === current.modelKey && entry.routeId === (current.routeId ?? entry.routeId),
  );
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
 * Below the current model, runnable entries win when there are any. Returns `undefined` when
 * no model supports the harness.
 */
export function pickCompatibleModel(
  models: readonly ModelCatalogEntry[],
  harness: HarnessId,
  current?: CurrentModelRef | null,
  favorites: readonly FavoriteModelSlot[] = [],
): ModelCatalogEntry | undefined {
  const allCompatible = models.filter(
    (m) => isModelCompatible(m, harness) && isModelOffered(m, current),
  );
  if (allCompatible.length === 0) return undefined;
  // Defaults prefer a model that can run if any can; otherwise the catalog order stands and the
  // turn errors at run time. The current model is kept either way (it was the user's choice).
  const runnable = allCompatible.filter(isModelRunnable);
  const compatible = runnable.length > 0 ? runnable : allCompatible;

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
    const exact = allCompatible.find(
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
/**
 * The model to begin with in Cloud, when the current one is a Claude or Codex sign-in: those run only on a person's own
 * computer. Undefined when the current one is fine, or when there is no model for Cloud.
 */
export function cloudModelInstead(
  models: readonly ModelCatalogEntry[],
  harness: HarnessId,
  current: CurrentModelRef,
  favorites: readonly FavoriteModelSlot[] = [],
): ModelCatalogEntry | undefined {
  const entry = findModelEntry(models, current.modelKey, current.routeId);
  if (entry && entry.routeKind !== "subscription") return undefined;
  const usable = models.filter((m) => m.routeKind !== "subscription" && isModelRunnable(m) && isModelSelectable(m, harness));
  return pickCompatibleModel(usable, harness, current, favorites);
}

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

export function clampEffort(
  efforts: readonly EffortLevel[],
  effort: EffortLevel,
): EffortLevel {
  if (efforts.length === 0 || efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? effort;
}
