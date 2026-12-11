import { createCoreZustandStorage } from "@ton618/core";
import { useStore } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";

export type WorkspacePanelTab =
  | "overview"
  | "issues"
  | "files"
  | "setup"
  | "changes"
  | "prs"
  | "subagent";

/** An issue opened as its own closable tab: `issue:<id or code>`. */
export type IssueTabId = `issue:${string}`;

export type WorkspacePanelTabId = WorkspacePanelTab | IssueTabId;

export const WORKSPACE_PANEL_TABS: readonly WorkspacePanelTab[] = [
  "overview",
  "issues",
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

function isWorkspacePanelTab(tab: unknown): tab is WorkspacePanelTab {
  return (
    typeof tab === "string" &&
    (WORKSPACE_PANEL_TABS as readonly string[]).includes(tab)
  );
}

function isWorkspacePanelTabId(tab: unknown): tab is WorkspacePanelTabId {
  return (
    typeof tab === "string" &&
    (isWorkspacePanelTab(tab) || (isIssueTabId(tab) && tab.trim() === tab))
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
  if (tab === "overview") return prev;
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
 * Open an issue as its own tab, placed after "issues" and the issue tabs already
 * following it (so tabs keep their opening order). Empty id opens the Issues list.
 */
export function openIssueTabState(
  prev: WorkspacePanelThreadState,
  issueIdOrCode: string | null,
): WorkspacePanelThreadState {
  const clean = issueIdOrCode?.trim() || null;
  if (!clean) return openWorkspacePanelTabState(prev, "issues");
  const tab = issueTabId(clean);
  if (prev.openTabs.includes(tab)) {
    if (prev.activeTab === tab) return prev;
    return { ...prev, activeTab: tab };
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

/** Kept for callers: opening an issue now opens its own tab. */
export function openIssuePanelState(
  prev: WorkspacePanelThreadState,
  issueIdOrCode: string | null,
): WorkspacePanelThreadState {
  return openIssueTabState(prev, issueIdOrCode);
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
    issueIdOrCode: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openIssueTab: (
    threadId: string,
    issueIdOrCode: string | null,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeIssueTab: (
    threadId: string,
    issueIdOrCode: string,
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
        closeIssueTab: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => closeIssueTabState(cur, issueIdOrCode), defaults),
        setFocusedIssue: (threadId, issueIdOrCode, defaults) =>
          updateThread(threadId, (cur) => setFocusedIssueState(cur, issueIdOrCode), defaults),
        openBotFile: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => openBotFilePanelState(cur, path), defaults),
        setFocusedBotFile: (threadId, path, defaults) =>
          updateThread(threadId, (cur) => setFocusedBotFileState(cur, path), defaults),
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
