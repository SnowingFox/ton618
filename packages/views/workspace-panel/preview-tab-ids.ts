/** A sandbox preview opened as its own closable right-pane tab: `preview:<previewId>`. */
export type PreviewTabId = `preview:${string}`;

const PREVIEW_TAB_PREFIX = "preview:";

export function previewTabId(previewId: string): PreviewTabId {
  return `${PREVIEW_TAB_PREFIX}${previewId.trim()}`;
}

export function isPreviewTabId(tab: string): tab is PreviewTabId {
  return tab.startsWith(PREVIEW_TAB_PREFIX) && tab.length > PREVIEW_TAB_PREFIX.length;
}

/** The preview token ID of a preview tab, or null for any other tab. */
export function parsePreviewTabId(tab: string): string | null {
  if (!isPreviewTabId(tab)) return null;
  const id = tab.slice(PREVIEW_TAB_PREFIX.length).trim();
  return id || null;
}

/** Resolve the preview iframe URL against the current app origin or configured API base. */
export function resolvePreviewFrameUrl(
  previewId: string,
  kind: "port" | "html",
  apiBaseUrl?: string,
): string {
  const suffix = kind === "port" ? `/sandbox-preview/${encodeURIComponent(previewId)}/` : `/sandbox-preview/${encodeURIComponent(previewId)}`;
  const base = apiBaseUrl?.trim().replace(/\/+$/, "");
  if (!base) return suffix;
  return `${base}${suffix}`;
}
