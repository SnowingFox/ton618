/**
 * Pure helpers for the workspace panel tablist (WAI-ARIA tabs pattern with a
 * roving tabindex and automatic activation). Kept DOM-free so the keyboard
 * behaviour can be tested directly.
 */

/** Arrow/Home/End keys that move the active tab. */
export function isWorkspaceTabNavKey(key: string): boolean {
  return key === "ArrowRight" || key === "ArrowLeft" || key === "Home" || key === "End";
}

/**
 * The tab a navigation key should activate, wrapping around the ends. Returns
 * null for keys that do not move the tab (or an unknown current tab).
 */
export function workspaceTabNavTarget(
  tabs: readonly string[],
  current: string | null | undefined,
  key: string,
): string | null {
  if (tabs.length === 0) return null;
  const index = current == null ? -1 : tabs.indexOf(current);
  switch (key) {
    case "ArrowRight": {
      if (index < 0) return tabs[0] ?? null;
      return tabs[(index + 1) % tabs.length] ?? null;
    }
    case "ArrowLeft": {
      if (index < 0) return tabs[tabs.length - 1] ?? null;
      return tabs[(index - 1 + tabs.length) % tabs.length] ?? null;
    }
    case "Home":
      return tabs[0] ?? null;
    case "End":
      return tabs[tabs.length - 1] ?? null;
    default:
      return null;
  }
}

/**
 * Tabs that expose a Close affordance. "Overview" is permanent and "Issues" is
 * pinned; every other tab (including issue detail tabs) can be closed.
 */
export function isWorkspaceTabClosable(tab: string): boolean {
  return tab !== "overview" && tab !== "issues";
}
