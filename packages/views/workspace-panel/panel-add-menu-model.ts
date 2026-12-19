import type { WorkspacePanelTab } from "./workspace-panel-store";

/** A page the `+` menu opens: a panel tab, the thread's live browser, or an interactive cloud shell/desktop. */
export type PanelAddMenuPage = WorkspacePanelTab | "browser" | "shell" | "desktop";

export interface PanelAddMenuEntry {
  id: PanelAddMenuPage;
  /** Muted count on the right of the row (only set when above zero). */
  count?: number;
}

export interface PanelAddMenuInput {
  isBot: boolean;
  /** Tabs the strip shows right now (the menu never repeats a resident one). */
  visibleTabs: readonly string[];
  subagentCount: number;
  openPRCount: number;
  changedCount: number;
  /** The thread has a git checkout (Changes has something to show). */
  hasCheckout: boolean;
  browserAvailable: boolean;
  /** Cloud sandbox supports interactive PTY shell (TON-224; provider capability gated). */
  shellAvailable?: boolean;
  /** Cloud thread whose provider supports on-demand remote desktop (TON-225). */
  desktopAvailable?: boolean;
}

/** Tabs that cannot be closed: once in the strip they never need a menu row. */
const RESIDENT_TABS: readonly string[] = ["overview", "flows", "outcomes", "issues", "drive", "integrations"];

function withCount(id: PanelAddMenuPage, n: number): PanelAddMenuEntry {
  return n > 0 ? { id, count: n } : { id };
}

/**
 * The pages below "New side thread" in the panel's `+` menu (TON-176), a short list like a side
 * pane's "New tab": no tab that is always in the strip, Subagents only when there are any,
 * Changes only with a checkout. Captains: Automations, Pull requests, Subagents, Files, Changes,
 * Setup. Other threads: Subagents, Files, Changes, Pull requests, Browser.
 */
export function panelAddMenuEntries(input: PanelAddMenuInput): PanelAddMenuEntry[] {
  const subagents = input.subagentCount > 0 ? [withCount("subagent", input.subagentCount)] : [];
  const changes = input.hasCheckout ? [withCount("changes", input.changedCount)] : [];
  const shell = input.shellAvailable ? [{ id: "shell" as const }] : [];
  const desktop = input.desktopAvailable ? [{ id: "desktop" as const }] : [];
  const entries: PanelAddMenuEntry[] = input.isBot
    ? [
        { id: "automations" },
        withCount("prs", input.openPRCount),
        ...subagents,
        { id: "files" },
        ...changes,
        ...shell,
        ...desktop,
        { id: "setup" },
      ]
    : [
        // A plain thread without a project has no Issues tab in its strip; keep a way in.
        ...(input.visibleTabs.includes("issues") ? [] : [{ id: "issues" as const }]),
        ...subagents,
        { id: "files" },
        ...changes,
        withCount("prs", input.openPRCount),
        ...shell,
        ...desktop,
        ...(input.browserAvailable ? [{ id: "browser" as const }] : []),
      ];
  return entries.filter((e) => !(RESIDENT_TABS.includes(e.id) && input.visibleTabs.includes(e.id)));
}
