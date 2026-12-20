import type { WorkspacePanelTab } from "./workspace-panel-store";

/** A page the `+` menu opens: a panel tab, the thread's live browser, an exposed preview, or an interactive cloud shell/desktop. */
export type PanelAddMenuPage = WorkspacePanelTab | "browser" | "preview" | "shell" | "desktop";

export type PanelAddMenuGroupId = "views" | "machine";

export interface PanelAddMenuEntry {
  id: PanelAddMenuPage;
  /** Muted count on the right of the row (only set when above zero). */
  count?: number;
}

export interface PanelAddMenuGroup {
  id: PanelAddMenuGroupId;
  entries: PanelAddMenuEntry[];
}

export interface PanelAddMenuInput {
  isBot: boolean;
  /** Tabs the strip shows right now. */
  visibleTabs: readonly string[];
  openIssueCount?: number;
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
  /** Number of active agent-exposed sandbox previews on this thread (TON-253). */
  previewCount?: number;
}

function withCount(id: PanelAddMenuPage, n: number): PanelAddMenuEntry {
  return n > 0 ? { id, count: n } : { id };
}

/**
 * Grouped entries below "New side thread" in the right pane's `+` menu (UI-REVIEW B):
 * 1. New side thread (rendered by WorkspacePanelTabBar above these groups)
 * 2. Views: Issues / Files / Pull requests / Drive (+ contextual Changes, Automations, Subagents, Setup, Browser)
 * 3. Machine: Shell / Desktop (separated by a quiet hairline; hidden when provider lacks the capability)
 */
export function panelAddMenuGroups(input: PanelAddMenuInput): PanelAddMenuGroup[] {
  const issues = withCount("issues", input.openIssueCount ?? 0);
  const prs = withCount("prs", input.openPRCount);
  const changes = input.hasCheckout ? [withCount("changes", input.changedCount)] : [];
  const subagents = input.subagentCount > 0 ? [withCount("subagent", input.subagentCount)] : [];

  const views: PanelAddMenuEntry[] = input.isBot
    ? [
        issues,
        { id: "files" },
        prs,
        { id: "drive" },
        { id: "memory" },
        ...changes,
        { id: "automations" },
        ...subagents,
        { id: "setup" },
      ]
    : [
        issues,
        { id: "files" },
        prs,
        ...changes,
        ...subagents,
        ...(input.browserAvailable ? [{ id: "browser" as const }] : []),
      ];

  const machine: PanelAddMenuEntry[] = [
    ...(input.previewCount && input.previewCount > 0
      ? [withCount("preview", input.previewCount)]
      : []),
    ...(input.shellAvailable ? [{ id: "shell" as const }] : []),
    ...(input.desktopAvailable ? [{ id: "desktop" as const }] : []),
  ];

  const groups: PanelAddMenuGroup[] = [];
  if (views.length > 0) groups.push({ id: "views", entries: views });
  if (machine.length > 0) groups.push({ id: "machine", entries: machine });
  return groups;
}

/** Flat ordered entries across all groups below "New side thread". */
export function panelAddMenuEntries(input: PanelAddMenuInput): PanelAddMenuEntry[] {
  return panelAddMenuGroups(input).flatMap((group) => group.entries);
}
