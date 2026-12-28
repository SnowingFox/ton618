import { visibleAdminPages, type AdminPageEntry } from "../admin/admin-registry";

export interface AdminPaletteFeatures {
  /** Cloud machines are enabled on this server (GET /machines/config `enabled`). */
  machines: boolean;
  /** Caller is the server operator (can see operator-only infrastructure pages). */
  operator?: boolean;
}

/**
 * Admin entries the command palette lists for `query` (TON-130 F12): operator-only pages and
 * pages for features that are off are dropped, and with a query only pages whose title or
 * keywords contain a word starting with each query word are kept.
 */
export function adminPaletteEntries(
  pages: readonly AdminPageEntry[],
  query: string,
  features: AdminPaletteFeatures,
): AdminPageEntry[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const visible = visibleAdminPages(
    { operator: features.operator ?? true, machines: features.machines },
    pages,
  );
  return visible.filter((page) => {
    if (words.length === 0) return true;
    const hay = ["admin", page.title, ...page.keywords]
      .join(" ")
      .toLowerCase()
      .split(/[\s/-]+/)
      .filter(Boolean);
    return words.every((w) => hay.some((h) => h.startsWith(w)));
  });
}
