import type { WorkspacePanelTab } from "./workspace-panel-store";

/** A page the `+` menu opens: a panel tab, the thread's live browser, an exposed preview, or an interactive cloud shell/desktop. */
export type PanelAddMenuPage = WorkspacePanelTab | "browser" | "preview" | "shell" | "desktop";

export type PanelAddMenuGroupId = "views" | "machine";

export interface PanelAddMenuEntry {
  id: PanelAddMenuPage;
  /** Muted count on the right of the row (only set when above zero). */
  count?: number;
  /** True when this singleton view already has an open tab in the strip. */
  open?: boolean;
}

export interface PanelAddMenuGroup {
  id: PanelAddMenuGroupId;
  entries: PanelAddMenuEntry[];
}

export interface PanelAddMenuInput {
  isBot: boolean;
  /** Team captain (workstream): omits Outcomes and Integrations. */
  isWorkstream?: boolean;
  /** Managed connector agent (`captainKind === "connector"`): enables Integrations tab (TON-606). */
  isConnector?: boolean;
  /** Optional thread fallback so callers spreading props don't need to pass `isConnector` separately. */
  thread?: { captainKind?: string };
  /** Tabs the strip shows right now. */
  visibleTabs: readonly string[];
  openIssueCount?: number;
  integrationAttention?: number;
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

function markOpen(
  entry: PanelAddMenuEntry,
  visibleTabs: readonly string[],
): PanelAddMenuEntry {
  return visibleTabs.includes(entry.id) ? { ...entry, open: true } : entry;
}

/**
 * Grouped entries below "New side thread" in the right pane's `+` menu:
 * 1. New side thread (rendered by WorkspacePanelTabBar above these groups)
 * 2. Views: every closable view for this thread kind so any closed tab (Flows, Outcomes, Issues,
 *    Drive, Memory, Integrations, Files, Pull requests, Changes, Automations, Subagents, Setup,
 *    Browser) can be reopened; already-open tabs carry `open: true` (rendered with a checkmark).
 * 3. Machine: Preview / Shell / Desktop (separated by a quiet hairline; hidden when provider lacks the capability)
 */
export function panelAddMenuGroups(input: PanelAddMenuInput): PanelAddMenuGroup[] {
  const issues = withCount("issues", input.openIssueCount ?? 0);
  const integrations = withCount("integrations", input.integrationAttention ?? 0);
  const prs = withCount("prs", input.openPRCount);
  const changes = input.hasCheckout ? [withCount("changes", input.changedCount)] : [];
  const subagents = input.subagentCount > 0 ? [withCount("subagent", input.subagentCount)] : [];

  const isConnector = Boolean(input.isConnector ?? input.thread?.captainKind === "connector");
  const rawViews: PanelAddMenuEntry[] = input.isBot
    ? [
        { id: "flows" },
        ...(!input.isWorkstream ? [{ id: "outcomes" as const }] : []),
        issues,
        { id: "drive" },
        { id: "memory" },
        ...(isConnector ? [integrations] : []),
        { id: "files" },
        prs,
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

  const views = rawViews.map((entry) => markOpen(entry, input.visibleTabs));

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
