import { createCoreZustandStorage } from "@ton618/core";
import { useStore } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";

export type WorkspacePanelTab =
  | "overview"
  | "flows"
  | "outcomes"
  | "issues"
  | "drive"
  | "memory"
  | "integrations"
  | "automations"
  | "files"
  | "setup"
  | "changes"
  | "prs"
  | "subagent";

/** An issue opened as its own closable tab: `issue:<id or code>`. */
export type IssueTabId = `issue:${string}`;

/** A side chat opened as its own closable tab: `side:<sideId>`. */
export type SideTabId = `side:${string}`;

/** A captain flow opened as its own closable tab: `flow:<id or code>`. */
export type FlowTabId = `flow:${string}`;

/** An interactive cloud sandbox shell tab: `shell:<sandboxId>` (or `shell:<sandboxId>:<n>` for multiple shells). */
export type ShellTabId = `shell:${string}`;

/** A remote desktop tab for a cloud sandbox: `desktop:<sandboxId>` (`desktop:new` before wake). */
export type DesktopTabId = `desktop:${string}`;

export type WorkspacePanelTabId =
  | WorkspacePanelTab
  | IssueTabId
  | SideTabId
  | FlowTabId
  | ShellTabId
  | DesktopTabId;

export const WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
  "flows",
  "outcomes",
  "issues",
  "drive",
  "memory",
  "integrations",
  "automations",
  "files",
  "setup",
  "changes",
  "prs",
  "subagent",
];

/** Most bots whose panel tabs are remembered across reloads. */
export const WORKSPACE_PANEL_PERSIST_MAX_ENTRIES = 200;

export const WORKSPACE_PANEL_PERSIST_KEY = "ton618.workspace-panel";

const ISSUE_TAB_PREFIX = "issue:";
const SIDE_TAB_PREFIX = "side:";
const FLOW_TAB_PREFIX = "flow:";
const SHELL_TAB_PREFIX = "shell:";
const SHELL_PENDING_PREFIX = "pending:";
const DESKTOP_TAB_PREFIX = "desktop:";

export interface ParsedShellTabId {
  /** Empty while pending wake (before sandboxId is resolved). */
  sandboxId: string;
  /** 1-based shell instance number on this sandbox (supports several concurrent shells). */
  instance: number;
  /** True while waking/starting a sandbox before a sandboxId exists. */
  pending: boolean;
}

export function shellTabId(sandboxId: string, instance = 1): ShellTabId {
  const clean = sandboxId.trim();
  return instance > 1 ? `${SHELL_TAB_PREFIX}${clean}:${instance}` : `${SHELL_TAB_PREFIX}${clean}`;
}

export function isShellTabId(tab: string): tab is ShellTabId {
  return tab.startsWith(SHELL_TAB_PREFIX) && tab.length > SHELL_TAB_PREFIX.length;
}

export function parseShellTabId(tab: string): ParsedShellTabId | null {
  if (!isShellTabId(tab)) return null;
  const rest = tab.slice(SHELL_TAB_PREFIX.length).trim();
  if (!rest) return null;
  if (rest.startsWith(SHELL_PENDING_PREFIX)) {
    const n = Number.parseInt(rest.slice(SHELL_PENDING_PREFIX.length), 10);
    return { sandboxId: "", instance: Number.isFinite(n) && n > 0 ? n : 1, pending: true };
  }
  const sep = rest.lastIndexOf(":");
  if (sep > 0) {
    const maybeN = Number.parseInt(rest.slice(sep + 1), 10);
    if (Number.isFinite(maybeN) && maybeN > 1 && String(maybeN) === rest.slice(sep + 1)) {
      const id = rest.slice(0, sep).trim();
      if (!id) return null;
      return { sandboxId: id, instance: maybeN, pending: false };
    }
  }
  return { sandboxId: rest, instance: 1, pending: false };
}

/** Pick the next unused shell tab id for a sandbox (first = `shell:<id>`, additional = `shell:<id>:2`, ...). */
export function nextShellTabId(
  openTabs: readonly WorkspacePanelTabId[],
  sandboxId: string | null | undefined,
): ShellTabId {
  const clean = sandboxId?.trim() ?? "";
  if (!clean) {
    let n = 1;
    while (openTabs.includes(`${SHELL_TAB_PREFIX}${SHELL_PENDING_PREFIX}${n}`)) n += 1;
    return `${SHELL_TAB_PREFIX}${SHELL_PENDING_PREFIX}${n}`;
  }
  if (!openTabs.includes(shellTabId(clean, 1))) {
    return shellTabId(clean, 1);
  }
  let n = 2;
  while (openTabs.includes(shellTabId(clean, n))) n += 1;
  return shellTabId(clean, n);
}

/** Placeholder id for a Desktop tab while its cloud sandbox is waking/starting. */
export const DESKTOP_PENDING_SANDBOX_ID = "new";

export function desktopTabId(sandboxId: string): DesktopTabId {
  return `${DESKTOP_TAB_PREFIX}${sandboxId.trim() || DESKTOP_PENDING_SANDBOX_ID}`;
}

export function isDesktopTabId(tab: string): tab is DesktopTabId {
  return tab.startsWith(DESKTOP_TAB_PREFIX) && tab.length > DESKTOP_TAB_PREFIX.length;
}

/** The sandbox id of a desktop tab (or `"new"` while waking), or null for any other tab. */
export function parseDesktopTabId(tab: string): string | null {
  if (!isDesktopTabId(tab)) return null;
  return tab.slice(DESKTOP_TAB_PREFIX.length) || null;
}

export function flowTabId(flowIdOrCode: string): FlowTabId {
  return `${FLOW_TAB_PREFIX}${flowIdOrCode.trim()}`;
}

export function isFlowTabId(tab: string): tab is FlowTabId {
  return tab.startsWith(FLOW_TAB_PREFIX) && tab.length > FLOW_TAB_PREFIX.length;
}

/** The flow id or code of a flow tab, or null for any other tab. */
export function parseFlowTabId(tab: string): string | null {
  if (!isFlowTabId(tab)) return null;
  return tab.slice(FLOW_TAB_PREFIX.length) || null;
}

export function issueTabId(issueIdOrCode: string): IssueTabId {
  return `${ISSUE_TAB_PREFIX}${issueIdOrCode.trim()}`;
}

export function isIssueTabId(tab: string): tab is IssueTabId {
  return tab.startsWith(ISSUE_TAB_PREFIX) && tab.length > ISSUE_TAB_PREFIX.length;
}

/** The issue id or code of an issue tab, or null for any other tab. */
export function parseIssueTabId(tab: string): string | null {
  if (!isIssueTabId(tab)) return null;
  return tab.slice(ISSUE_TAB_PREFIX.length) || null;
}

export function sideTabId(sideId: string): SideTabId {
  return `${SIDE_TAB_PREFIX}${sideId.trim()}`;
}

export function isSideTabId(tab: string): tab is SideTabId {
  return tab.startsWith(SIDE_TAB_PREFIX) && tab.length > SIDE_TAB_PREFIX.length;
}

/** The side chat id of a side tab, or null for any other tab. */
export function parseSideTabId(tab: string): string | null {
  if (!isSideTabId(tab)) return null;
  return tab.slice(SIDE_TAB_PREFIX.length) || null;
}

function isWorkspacePanelTab(tab: unknown): tab is WorkspacePanelTab {
  return (
    typeof tab === "string" &&
    (WORKSPACE_PANEL_TABS as readonly string[]).includes(tab)
  );
}

function isWorkspacePanelTabId(tab: unknown): tab is WorkspacePanelTabId {
  return (
    typeof tab === "string" &&
    (isWorkspacePanelTab(tab) ||
      (isIssueTabId(tab) && tab.trim() === tab) ||
      (isSideTabId(tab) && tab.trim() === tab) ||
      (isFlowTabId(tab) && tab.trim() === tab) ||
      (isShellTabId(tab) && tab.trim() === tab && parseShellTabId(tab) !== null) ||
      (isDesktopTabId(tab) && tab.trim() === tab))
  );
}

export interface WorkspacePanelDefaults {
  isBot?: boolean;
  hasProject?: boolean;
}

export interface WorkspacePanelThreadState {
  activeTab: WorkspacePanelTabId;
  openTabs: WorkspacePanelTabId[];
  activeSubagentTaskId?: string | null;
  focusedIssueId?: string | null;
  focusedBotFilePath?: string | null;
  focusedDrivePath?: string | null;
  focusedWorkspaceDir?: string | null;
  /** Set for bot pages; only bot entries are persisted. */
  isBot?: boolean;
}

export const DEFAULT_WORKSPACE_PANEL_WITH_ISSUES: WorkspacePanelThreadState = {
  activeTab: "overview",
  openTabs: ["overview", "issues"],
  activeSubagentTaskId: null,
  focusedIssueId: null,
  focusedBotFilePath: null,
  focusedWorkspaceDir: null,
};

export const DEFAULT_WORKSPACE_PANEL_MINIMAL: WorkspacePanelThreadState = {
  activeTab: "overview",
  openTabs: ["overview"],
  activeSubagentTaskId: null,
  focusedIssueId: null,
  focusedBotFilePath: null,
  focusedWorkspaceDir: null,
};

export function defaultWorkspacePanelState(
  defaults?: WorkspacePanelDefaults,
): WorkspacePanelThreadState {
  if (defaults?.isBot || defaults?.hasProject) {
    return DEFAULT_WORKSPACE_PANEL_WITH_ISSUES;
  }
  return DEFAULT_WORKSPACE_PANEL_MINIMAL;
}

export function getThreadWorkspacePanelState(
  byThread: Record<string, WorkspacePanelThreadState>,
  threadId: string | undefined,
  defaults?: WorkspacePanelDefaults,
): WorkspacePanelThreadState {
  if (!threadId) return defaultWorkspacePanelState(defaults);
  return byThread[threadId] ?? defaultWorkspacePanelState(defaults);
}

export function openWorkspacePanelTabState(
  prev: WorkspacePanelThreadState,
  tab: WorkspacePanelTabId,
): WorkspacePanelThreadState {
  const hasTab = prev.openTabs.includes(tab);
  if (hasTab && prev.activeTab === tab) return prev;
  return {
    ...prev,
    activeTab: tab,
    openTabs: hasTab ? prev.openTabs : [...prev.openTabs, tab],
  };
}

export function setActiveWorkspacePanelTabState(
  prev: WorkspacePanelThreadState,
  tab: WorkspacePanelTabId,
): WorkspacePanelThreadState {
  return openWorkspacePanelTabState(prev, tab);
}

export function closeWorkspacePanelTabState(
  prev: WorkspacePanelThreadState,
  tab: WorkspacePanelTabId,
): WorkspacePanelThreadState {
  if (tab === "overview" || tab === "integrations" || tab === "flows" || tab === "outcomes" || tab === "drive" || tab === "memory") return prev;
  const idx = prev.openTabs.indexOf(tab);
  if (idx === -1) return prev;
  const nextTabs = prev.openTabs.filter((item) => item !== tab);
  if (nextTabs.length === 0) {
    nextTabs.push("overview");
  }
  let nextActive = prev.activeTab;
  if (prev.activeTab === tab) {
    const fallbackIdx = Math.max(0, Math.min(idx - 1, nextTabs.length - 1));
    nextActive = nextTabs[fallbackIdx] ?? "overview";
  }
  return {
    ...prev,
    openTabs: nextTabs,
    activeTab: nextActive,
    ...(tab === "subagent" ? { activeSubagentTaskId: null } : {}),
    ...(tab === "issues" ? { focusedIssueId: null } : {}),
    ...(tab === "files" ? { focusedBotFilePath: null } : {}),
  };
}

/**
 * What an issue tab is opened with: a bare id or code (`TON-3`), or a resolved issue
 * `{ id, code }`. Resolved refs canonicalise to `issue:<id>` and also match a tab that was
 * opened by code, so a deep link (`?issue=TON-3`) and a list click never open two tabs.
 */
export type IssueTabRef = string | { id: string; code?: string | null } | null;

function issueTabKeys(ref: IssueTabRef): { canonical: string; aliases: string[] } | null {
  if (!ref) return null;
  if (typeof ref === "string") {
    const clean = ref.trim();
    return clean ? { canonical: clean, aliases: [] } : null;
  }
  const id = ref.id?.trim();
  const code = ref.code?.trim();
  if (!id) return code ? { canonical: code, aliases: [] } : null;
  return { canonical: id, aliases: code && code !== id ? [code] : [] };
}

/**
 * Rename the issue tab `issue:<from>` to `issue:<to>` in place (keeping its position and
 * active state). When `issue:<to>` is already open the `from` tab is dropped instead, and
 * activation moves to the surviving tab. No-op when `from` is not open or equals `to`.
 */
export function replaceIssueTabState(
  prev: WorkspacePanelThreadState,
  from: string,
  to: string,
): WorkspacePanelThreadState {
  const fromClean = from.trim();
  const toClean = to.trim();
  if (!fromClean || !toClean || fromClean === toClean) return prev;
  const fromTab = issueTabId(fromClean);
  const toTab = issueTabId(toClean);
  const idx = prev.openTabs.indexOf(fromTab);
  if (idx === -1) return prev;
  const hasTo = prev.openTabs.includes(toTab);
  const openTabs = hasTo
    ? prev.openTabs.filter((tab) => tab !== fromTab)
    : prev.openTabs.map((tab) => (tab === fromTab ? toTab : tab));
  const activeTab = prev.activeTab === fromTab ? toTab : prev.activeTab;
  return { ...prev, openTabs, activeTab };
}

/**
 * Open an issue as its own tab, placed after "issues" and the issue tabs already
 * following it (so tabs keep their opening order). Empty id opens the Issues list.
 * A resolved `{ id, code }` reuses a tab opened by code (renaming it to the id).
 */
export function openIssueTabState(
  prev: WorkspacePanelThreadState,
  issue: IssueTabRef,
): WorkspacePanelThreadState {
  const keys = issueTabKeys(issue);
  if (!keys) return openWorkspacePanelTabState(prev, "issues");
  const tab = issueTabId(keys.canonical);
  if (prev.openTabs.includes(tab)) {
    // Drop any code-keyed duplicate left over from before the code resolved.
    let next = prev;
    for (const alias of keys.aliases) next = replaceIssueTabState(next, alias, keys.canonical);
    if (next.activeTab === tab) return next;
    return { ...next, activeTab: tab };
  }
  for (const alias of keys.aliases) {
    if (prev.openTabs.includes(issueTabId(alias))) {
      const renamed = replaceIssueTabState(prev, alias, keys.canonical);
      return renamed.activeTab === tab ? renamed : { ...renamed, activeTab: tab };
    }
  }

  const tabs = [...prev.openTabs];
  let issuesIdx = tabs.indexOf("issues");
  if (issuesIdx === -1) {
    const overviewIdx = tabs.indexOf("overview");
    issuesIdx = overviewIdx === -1 ? 0 : overviewIdx + 1;
    tabs.splice(issuesIdx, 0, "issues");
  }
  let insertAt = issuesIdx + 1;
  while (insertAt < tabs.length && isIssueTabId(tabs[insertAt]!)) insertAt += 1;
  tabs.splice(insertAt, 0, tab);
  return { ...prev, openTabs: tabs, activeTab: tab };
}

export function closeIssueTabState(
  prev: WorkspacePanelThreadState,
  issueIdOrCode: string,
): WorkspacePanelThreadState {
  const clean = issueIdOrCode.trim();
  if (!clean) return prev;
  return closeWorkspacePanelTabState(prev, issueTabId(clean));
}

export function openSideTabState(
  prev: WorkspacePanelThreadState,
  sideId: string,
): WorkspacePanelThreadState {
  const clean = sideId.trim();
  if (!clean) return prev;
  return openWorkspacePanelTabState(prev, sideTabId(clean));
}

export function closeSideTabState(
  prev: WorkspacePanelThreadState,
  sideId: string,
): WorkspacePanelThreadState {
  const clean = sideId.trim();
  if (!clean) return prev;
  return closeWorkspacePanelTabState(prev, sideTabId(clean));
}

/** Tabs that only exist on captain (bot) panels. */
export const BOT_ONLY_WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "setup",
  "integrations",
  "flows",
  "outcomes",
  "drive",
  "memory",
  "automations",
];

/**
 * Resident tabs are always first, even for saved layouts predating them: Overview, Flows,
 * Outcomes, Issues, Drive, Memory, then an open Subagent tab (it ranks above Integrations), then Integrations
 * (TON-176: Outcomes is resident; TON-222: Drive is resident; TON-245: Memory is resident on captains & workstreams).
 */
export function visiblePanelTabs(
  tabs: readonly WorkspacePanelTabId[],
  isBot: boolean,
  isWorkstream = false,
): WorkspacePanelTabId[] {
  if (!isBot) return tabs.filter((tab) => !isBotOnlyWorkspacePanelTab(tab));
  const resident: WorkspacePanelTabId[] = tabs.includes("subagent")
    ? ["overview", "flows", "outcomes", "issues", "drive", "memory", "subagent", "integrations"]
    : ["overview", "flows", "outcomes", "issues", "drive", "memory", "integrations"];
  // A workstream (TON-228) keeps only the core collaboration tabs.
  const own = isWorkstream ? resident.filter((tab) => tab !== "outcomes" && tab !== "integrations") : resident;
  return [...own, ...tabs.filter((tab) => !resident.includes(tab))];
}

/** Open a flow as its own tab (after the resident tabs, in opening order). */
export function openFlowTabState(
  prev: WorkspacePanelThreadState,
  flowIdOrCode: string,
): WorkspacePanelThreadState {
  const clean = flowIdOrCode.trim();
  if (!clean) return prev;
  return openWorkspacePanelTabState(prev, flowTabId(clean));
}

export function closeFlowTabState(
  prev: WorkspacePanelThreadState,
  flowIdOrCode: string,
): WorkspacePanelThreadState {
  const clean = flowIdOrCode.trim();
  if (!clean) return prev;
  return closeWorkspacePanelTabState(prev, flowTabId(clean));
}

/** Open a new interactive shell tab (supports multiple concurrent shells on one sandbox). */
export function openShellTabState(
  prev: WorkspacePanelThreadState,
  sandboxId: string | null | undefined,
): { state: WorkspacePanelThreadState; tabId: ShellTabId } {
  const tabId = nextShellTabId(prev.openTabs, sandboxId);
  return { state: openWorkspacePanelTabState(prev, tabId), tabId };
}

/**
 * Re-key a shell tab (e.g. `shell:pending:1` -> `shell:sbx_...` after wake resolves, or replacing
 * an ended sandbox tab with a newly woken sandbox) in place while keeping its position and active state.
 */
export function replaceShellTabState(
  prev: WorkspacePanelThreadState,
  fromTab: ShellTabId,
  nextSandboxId: string,
): WorkspacePanelThreadState {
  const clean = nextSandboxId.trim();
  if (!clean) return prev;
  const idx = prev.openTabs.indexOf(fromTab);
  if (idx === -1) return prev;
  const parsedFrom = parseShellTabId(fromTab);
  if (parsedFrom && !parsedFrom.pending && parsedFrom.sandboxId === clean) return prev;
  const others = prev.openTabs.filter((t) => t !== fromTab);
  const toTab = nextShellTabId(others, clean);
  const openTabs = prev.openTabs.map((t) => (t === fromTab ? toTab : t));
  const activeTab = prev.activeTab === fromTab ? toTab : prev.activeTab;
  return { ...prev, openTabs, activeTab };
}

export function closeShellTabState(
  prev: WorkspacePanelThreadState,
  tabId: ShellTabId,
): WorkspacePanelThreadState {
  return closeWorkspacePanelTabState(prev, tabId);
}

/**
 * Open (or focus) the cloud sandbox's remote desktop tab (`desktop:<sandboxId>`). If a desktop
 * tab is already open for this thread, focus or re-key it instead of creating a second desktop tab.
 */
export function openDesktopTabState(
  prev: WorkspacePanelThreadState,
  sandboxId?: string | null,
): WorkspacePanelThreadState {
  const clean = sandboxId?.trim() || DESKTOP_PENDING_SANDBOX_ID;
  const target = desktopTabId(clean);
  if (prev.openTabs.includes(target)) {
    return prev.activeTab === target ? prev : { ...prev, activeTab: target };
  }
  const existing = prev.openTabs.find((t) => isDesktopTabId(t));
  if (existing) {
    if (existing === target) {
      return prev.activeTab === existing ? prev : { ...prev, activeTab: existing };
    }
    // Re-key an existing desktop tab in place (e.g. dead sandbox -> pending `"new"` or newer live sandbox id).
    const openTabs = prev.openTabs.map((t) => (t === existing ? target : t));
    return { ...prev, openTabs, activeTab: target };
  }
  return openWorkspacePanelTabState(prev, target);
}

/** Re-key a desktop tab in place (e.g. `desktop:new` -> `desktop:sbx_...` after wake). */
export function replaceDesktopTabState(
  prev: WorkspacePanelThreadState,
  from: string,
  to: string,
): WorkspacePanelThreadState {
  const fromClean = from.trim();
  const toClean = to.trim();
  if (!fromClean || !toClean || fromClean === toClean) return prev;
  const fromTab = desktopTabId(fromClean);
  const toTab = desktopTabId(toClean);
  if (!prev.openTabs.includes(fromTab)) return prev;
  const hasTo = prev.openTabs.includes(toTab);
  const openTabs = hasTo
    ? prev.openTabs.filter((t) => t !== fromTab)
    : prev.openTabs.map((t) => (t === fromTab ? toTab : t));
  const activeTab = prev.activeTab === fromTab ? toTab : prev.activeTab;
  return { ...prev, openTabs, activeTab };
}

export function closeDesktopTabState(
  prev: WorkspacePanelThreadState,
  sandboxId: string,
): WorkspacePanelThreadState {
  const clean = sandboxId.trim();
  if (!clean) return prev;
  return closeWorkspacePanelTabState(prev, desktopTabId(clean));
}

export function isBotOnlyWorkspacePanelTab(tab: string): boolean {
  return (BOT_ONLY_WORKSPACE_PANEL_TABS as readonly string[]).includes(tab);
}

/** Kept for callers: opening an issue now opens its own tab. */
export function openIssuePanelState(
  prev: WorkspacePanelThreadState,
  issue: IssueTabRef,
): WorkspacePanelThreadState {
  return openIssueTabState(prev, issue);
}

export function setFocusedIssueState(
  prev: WorkspacePanelThreadState,
  issueIdOrCode: string | null,
): WorkspacePanelThreadState {
  const clean = issueIdOrCode?.trim() || null;
  if (prev.focusedIssueId === clean) return prev;
  return { ...prev, focusedIssueId: clean };
}

export function openBotFilePanelState(
  prev: WorkspacePanelThreadState,
  path: string | null,
): WorkspacePanelThreadState {
  const clean = path?.trim().replace(/\\/g, "/").replace(/^\.\/+/, "") || null;
  const next = openWorkspacePanelTabState(prev, "files");
  if (next === prev && prev.focusedBotFilePath === clean) return prev;
  return {
    ...next,
    focusedBotFilePath: clean,
  };
}

export function setFocusedBotFileState(
  prev: WorkspacePanelThreadState,
  path: string | null,
): WorkspacePanelThreadState {
  const clean = path?.trim().replace(/\\/g, "/").replace(/^\.\/+/, "") || null;
  if (prev.focusedBotFilePath === clean) return prev;
  return { ...prev, focusedBotFilePath: clean };
}

export function openDriveFilePanelState(
  prev: WorkspacePanelThreadState,
  path: string | null,
): WorkspacePanelThreadState {
  const clean = path?.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "") || null;
  const next = openWorkspacePanelTabState(prev, "drive");
  if (next === prev && prev.focusedDrivePath === clean) return prev;
  return {
    ...next,
    focusedDrivePath: clean,
  };
}

export function setFocusedDrivePathState(
  prev: WorkspacePanelThreadState,
  path: string | null,
): WorkspacePanelThreadState {
  const clean = path?.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "") || null;
  if (prev.focusedDrivePath === clean) return prev;
  return { ...prev, focusedDrivePath: clean };
}

export function openSubagentPanelState(
  prev: WorkspacePanelThreadState,
  taskId: string | null,
): WorkspacePanelThreadState {
  const clean = taskId?.trim() || null;
  const next = openWorkspacePanelTabState(prev, "subagent");
  if (next === prev && prev.activeSubagentTaskId === clean) return prev;
  return {
    ...next,
    activeSubagentTaskId: clean,
  };
}

export function setFocusedWorkspaceDirState(
  prev: WorkspacePanelThreadState,
  dir: string | null,
): WorkspacePanelThreadState {
  const clean = dir?.trim() || null;
  if (prev.focusedWorkspaceDir === clean) return prev;
  return { ...prev, focusedWorkspaceDir: clean };
}

/* -------------------------------------------------------------------------- */
/* Persistence (bot entries only)                                             */
/* -------------------------------------------------------------------------- */

export interface PersistedWorkspacePanelThreadState {
  activeTab: WorkspacePanelTabId;
  openTabs: WorkspacePanelTabId[];
  isBot: true;
  focusedBotFilePath?: string | null;
}

export interface PersistedWorkspacePanelState {
  byThread: Record<string, PersistedWorkspacePanelThreadState>;
}

/**
 * What is written to storage: bot entries only, without transient focus state, capped
 * to the most recently updated 200 (insertion order is recency).
 */
export function partializeWorkspacePanelState(
  byThread: Record<string, WorkspacePanelThreadState>,
): PersistedWorkspacePanelState {
  const botEntries = Object.entries(byThread).filter(([, entry]) => entry?.isBot);
  const kept = botEntries.slice(
    Math.max(0, botEntries.length - WORKSPACE_PANEL_PERSIST_MAX_ENTRIES),
  );
  const out: Record<string, PersistedWorkspacePanelThreadState> = {};
  for (const [threadId, entry] of kept) {
    out[threadId] = {
      activeTab: entry.activeTab,
      openTabs: [...entry.openTabs],
      isBot: true,
      ...(entry.focusedBotFilePath
        ? { focusedBotFilePath: entry.focusedBotFilePath }
        : {}),
    };
  }
  return { byThread: out };
}

function sanitizePersistedEntry(value: unknown): WorkspacePanelThreadState | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  if (!Array.isArray(raw.openTabs)) return null;
  const tabs: WorkspacePanelTabId[] = ["overview"];
  for (const tab of raw.openTabs) {
    if (!isWorkspacePanelTabId(tab) || tabs.includes(tab)) continue;
    // Drop ephemeral pending shell/desktop tabs on reload (the wake never completed).
    if (isShellTabId(tab) && parseShellTabId(tab)?.pending) continue;
    if (tab === desktopTabId(DESKTOP_PENDING_SANDBOX_ID)) continue;
    tabs.push(tab);
  }
  const activeTab =
    isWorkspacePanelTabId(raw.activeTab) && tabs.includes(raw.activeTab)
      ? raw.activeTab
      : "overview";
  const focusedBotFilePath =
    typeof raw.focusedBotFilePath === "string" && raw.focusedBotFilePath.trim()
      ? raw.focusedBotFilePath
      : null;
  return {
    activeTab,
    openTabs: tabs,
    activeSubagentTaskId: null,
    focusedIssueId: null,
    focusedBotFilePath,
    focusedWorkspaceDir: null,
    isBot: true,
  };
}

/** Validates stored panel state: unknown tabs and malformed entries are dropped. */
export function sanitizePersistedWorkspacePanel(
  value: unknown,
): Record<string, WorkspacePanelThreadState> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const byThread = (value as { byThread?: unknown }).byThread;
  if (!byThread || typeof byThread !== "object" || Array.isArray(byThread)) return {};
  const entries = Object.entries(byThread as Record<string, unknown>);
  const out: Record<string, WorkspacePanelThreadState> = {};
  for (const [threadId, raw] of entries.slice(
    Math.max(0, entries.length - WORKSPACE_PANEL_PERSIST_MAX_ENTRIES),
  )) {
    if (!threadId) continue;
    const entry = sanitizePersistedEntry(raw);
    if (entry) out[threadId] = entry;
  }
  return out;
}

/* -------------------------------------------------------------------------- */
/* Store                                                                      */
/* -------------------------------------------------------------------------- */

export interface WorkspacePanelStore {
  byThread: Record<string, WorkspacePanelThreadState>;
  setActiveTab: (
    threadId: string,
    tab: WorkspacePanelTabId,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openTab: (
    threadId: string,
    tab: WorkspacePanelTabId,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeTab: (
    threadId: string,
    tab: WorkspacePanelTabId,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  /** Alias of `openIssueTab`. */
  openIssue: (
    threadId: string,
    issue: IssueTabRef,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openIssueTab: (
    threadId: string,
    issue: IssueTabRef,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  /** Re-key an issue tab opened by code to the issue's id (dedupes; see `replaceIssueTabState`). */
  replaceIssueTab: (
    threadId: string,
    from: string,
    to: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeIssueTab: (
    threadId: string,
    issueIdOrCode: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openSideTab: (
    threadId: string,
    sideId: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeSideTab: (
    threadId: string,
    sideId: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openFlowTab: (
    threadId: string,
    flowIdOrCode: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeFlowTab: (
    threadId: string,
    flowIdOrCode: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openShellTab: (
    threadId: string,
    sandboxId?: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => ShellTabId;
  replaceShellTab: (
    threadId: string,
    fromTab: ShellTabId,
    nextSandboxId: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeShellTab: (
    threadId: string,
    tabId: ShellTabId,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openDesktopTab: (
    threadId: string,
    sandboxId?: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  replaceDesktopTab: (
    threadId: string,
    from: string,
    to: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeDesktopTab: (
    threadId: string,
    sandboxId: string,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  setFocusedIssue: (
    threadId: string,
    issueIdOrCode: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openBotFile: (
    threadId: string,
    path: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  setFocusedBotFile: (
    threadId: string,
    path: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openDriveFile: (
    threadId: string,
    path: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  setFocusedDrivePath: (
    threadId: string,
    path: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openSubagent: (
    threadId: string,
    taskId: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  setFocusedWorkspaceDir: (
    threadId: string,
    dir: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  resetThread: (threadId: string) => void;
  resetAll: () => void;
}

const workspacePanelStore = createStore<WorkspacePanelStore>()(
  persist(
    (set, get) => {
      const updateThread = (
        threadId: string,
        updater: (cur: WorkspacePanelThreadState) => WorkspacePanelThreadState,
        defaults?: WorkspacePanelDefaults,
      ): void => {
        if (!threadId) return;
        const byThread = get().byThread;
        const cur = byThread[threadId] ?? defaultWorkspacePanelState(defaults);
        const updated = updater(cur);
        if (updated === cur) return;
        const next =
          defaults?.isBot && !updated.isBot ? { ...updated, isBot: true } : updated;
        // Re-insert so insertion order tracks recency (persistence keeps the newest).
        const { [threadId]: _previous, ...rest } = byThread;
        set({ byThread: { ...rest, [threadId]: next } });
      };

      return {
        byThread: {},
        setActiveTab: (threadId, tab, defaults) =>
          updateThread(threadId, (cur) => setActiveWorkspacePanelTabState(cur, tab), defaults),
        openTab: (threadId, tab, defaults) =>
          updateThread(threadId, (cur) => openWorkspacePanelTabState(cur, tab), defaults),
        closeTab: (threadId, tab, defaults) =>
          updateThread(threadId, (cur) => closeWorkspacePanelTabState(cur, tab), defaults),
        openIssue: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => openIssueTabState(cur, issueIdOrCode), defaults),
        openIssueTab: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => openIssueTabState(cur, issueIdOrCode), defaults),
        replaceIssueTab: (threadId, from, to, defaults) => {
          // Only touch threads that already have state: a rename never creates an entry.
          if (!threadId || !get().byThread[threadId]) return;
          updateThread(threadId, (cur) => replaceIssueTabState(cur, from, to), defaults);
        },
        closeIssueTab: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => closeIssueTabState(cur, issueIdOrCode), defaults),
        openSideTab: (threadId, sideId, defaults) =>
          updateThread(threadId, (cur) => openSideTabState(cur, sideId), defaults),
        closeSideTab: (threadId, sideId, defaults) =>
          updateThread(threadId, (cur) => closeSideTabState(cur, sideId), defaults),
        openFlowTab: (threadId, flowIdOrCode, defaults) =>
          updateThread(threadId, (cur) => openFlowTabState(cur, flowIdOrCode), defaults),
        closeFlowTab: (threadId, flowIdOrCode, defaults) =>
          updateThread(threadId, (cur) => closeFlowTabState(cur, flowIdOrCode), defaults),
        openShellTab: (threadId, sandboxId, defaults) => {
          let opened: ShellTabId = nextShellTabId([], sandboxId);
          updateThread(
            threadId,
            (cur) => {
              const res = openShellTabState(cur, sandboxId);
              opened = res.tabId;
              return res.state;
            },
            defaults,
          );
          return opened;
        },
        replaceShellTab: (threadId, fromTab, nextSandboxId, defaults) => {
          if (!threadId || !get().byThread[threadId]) return;
          updateThread(threadId, (cur) => replaceShellTabState(cur, fromTab, nextSandboxId), defaults);
        },
        closeShellTab: (threadId, tabId, defaults) =>
          updateThread(threadId, (cur) => closeShellTabState(cur, tabId), defaults),
        openDesktopTab: (threadId, sandboxId, defaults) =>
          updateThread(threadId, (cur) => openDesktopTabState(cur, sandboxId), defaults),
        replaceDesktopTab: (threadId, from, to, defaults) => {
          if (!threadId || !get().byThread[threadId]) return;
          updateThread(threadId, (cur) => replaceDesktopTabState(cur, from, to), defaults);
        },
        closeDesktopTab: (threadId, sandboxId, defaults) =>
          updateThread(threadId, (cur) => closeDesktopTabState(cur, sandboxId), defaults),
        setFocusedIssue: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => setFocusedIssueState(cur, issueIdOrCode), defaults),
        openBotFile: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => openBotFilePanelState(cur, path), defaults),
        setFocusedBotFile: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => setFocusedBotFileState(cur, path), defaults),
        openDriveFile: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => openDriveFilePanelState(cur, path), defaults),
        setFocusedDrivePath: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => setFocusedDrivePathState(cur, path), defaults),
        openSubagent: (threadId, taskId, defaults) =>
          updateThread(threadId, (cur) => openSubagentPanelState(cur, taskId), defaults),
        setFocusedWorkspaceDir: (threadId, dir, defaults) =>
          updateThread(threadId, (cur) => setFocusedWorkspaceDirState(cur, dir), defaults),
        resetThread: (threadId) => {
          const byThread = get().byThread;
          if (!threadId || !(threadId in byThread)) return;
          const { [threadId]: _removed, ...rest } = byThread;
          set({ byThread: rest });
        },
        resetAll: () => {
          if (Object.keys(get().byThread).length === 0) return;
          set({ byThread: {} });
        },
      };
    },
    {
      name: WORKSPACE_PANEL_PERSIST_KEY,
      version: 1,
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state): PersistedWorkspacePanelState =>
        partializeWorkspacePanelState(state.byThread),
      merge: (persisted, current) => ({
        ...current,
        byThread: {
          ...sanitizePersistedWorkspacePanel(persisted),
          ...current.byThread,
        },
      }),
    },
  ),
);

export function subscribeWorkspacePanelStore(listener: () => void): () => void {
  return workspacePanelStore.subscribe(() => listener());
}

export function getWorkspacePanelStore(): WorkspacePanelStore {
  return workspacePanelStore.getState();
}

export function useWorkspacePanelStore<T>(
  selector: (store: WorkspacePanelStore) => T,
): T {
  return useStore(workspacePanelStore, selector);
}

export function useThreadWorkspacePanelState(
  threadId: string | undefined,
  defaults?: WorkspacePanelDefaults,
): WorkspacePanelThreadState {
  const isBot = defaults?.isBot;
  const hasProject = defaults?.hasProject;
  return useWorkspacePanelStore((store) =>
    getThreadWorkspacePanelState(store.byThread, threadId, { isBot, hasProject }),
  );
}
