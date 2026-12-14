import type { AdminPageEntry } from "../admin/admin-registry";

/** Admin pages that only make sense when a server feature is on. */
const PAGE_FEATURE: Record<string, "machines"> = { machines: "machines" };

export interface AdminPaletteFeatures {
  /** Cloud machines are enabled on this server (GET /machines/config `enabled`). */
  machines: boolean;
}

/**
 * Admin entries the command palette lists for `query` (TON-130 F12): pages for features that are
 * off are dropped, and with a query only pages whose title or keywords contain a word starting
 * with each query word are kept. cmdk's own fuzzy score matches letters anywhere, so "Smoke"
 * would otherwise surface "Admin: Machines" (s-m-o-k-e across its keywords).
 */
export function adminPaletteEntries(
  pages: readonly AdminPageEntry[],
  query: string,
  features: AdminPaletteFeatures,
): AdminPageEntry[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return pages.filter((page) => {
    const feature = PAGE_FEATURE[page.slug];
    if (feature && !features[feature]) return false;
    if (words.length === 0) return true;
    const hay = ["admin", page.title, ...page.keywords]
      .join(" ")
      .toLowerCase()
      .split(/[\s/-]+/)
      .filter(Boolean);
    return words.every((w) => hay.some((h) => h.startsWith(w)));
  });
}
