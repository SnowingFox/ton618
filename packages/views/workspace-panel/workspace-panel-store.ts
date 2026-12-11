import * as React from "react";

export type WorkspacePanelTab =
  | "overview"
  | "issues"
  | "files"
  | "setup"
  | "changes"
  | "prs"
  | "subagent";

export interface WorkspacePanelDefaults {
  isBot?: boolean;
  hasProject?: boolean;
}

export interface WorkspacePanelThreadState {
  activeTab: WorkspacePanelTab;
  openTabs: WorkspacePanelTab[];
  activeSubagentTaskId?: string | null;
  focusedIssueId?: string | null;
  focusedBotFilePath?: string | null;
  focusedWorkspaceDir?: string | null;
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
  tab: WorkspacePanelTab,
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
  tab: WorkspacePanelTab,
): WorkspacePanelThreadState {
  return openWorkspacePanelTabState(prev, tab);
}

export function closeWorkspacePanelTabState(
  prev: WorkspacePanelThreadState,
  tab: WorkspacePanelTab,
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

export function openIssuePanelState(
  prev: WorkspacePanelThreadState,
  issueIdOrCode: string | null,
): WorkspacePanelThreadState {
  const clean = issueIdOrCode?.trim() || null;
  const next = openWorkspacePanelTabState(prev, "issues");
  if (next === prev && prev.focusedIssueId === clean) return prev;
  return {
    ...next,
    focusedIssueId: clean,
  };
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

export interface WorkspacePanelStore {
  byThread: Record<string, WorkspacePanelThreadState>;
  setActiveTab: (
    threadId: string,
    tab: WorkspacePanelTab,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openTab: (
    threadId: string,
    tab: WorkspacePanelTab,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  closeTab: (
    threadId: string,
    tab: WorkspacePanelTab,
    defaults?: WorkspacePanelDefaults,
  ) => void;
  openIssue: (
    threadId: string,
    issueIdOrCode: string | null,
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

let stateByThread: Record<string, WorkspacePanelThreadState> = {};
const listeners = new Set<() => void>();

function emit(): void {
  snapshotRef = { byThread: stateByThread, ...STORE_ACTIONS };
  for (const listener of listeners) listener();
}

function updateThread(
  threadId: string,
  updater: (cur: WorkspacePanelThreadState) => WorkspacePanelThreadState,
  defaults?: WorkspacePanelDefaults,
): void {
  if (!threadId) return;
  const cur = stateByThread[threadId] ?? defaultWorkspacePanelState(defaults);
  const next = updater(cur);
  if (next === cur) return;
  stateByThread = { ...stateByThread, [threadId]: next };
  emit();
}

export function subscribeWorkspacePanelStore(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const STORE_ACTIONS: Omit<WorkspacePanelStore, "byThread"> = {
  setActiveTab: (threadId, tab, defaults) =>
    updateThread(threadId, (cur) => setActiveWorkspacePanelTabState(cur, tab), defaults),
  openTab: (threadId, tab, defaults) =>
    updateThread(threadId, (cur) => openWorkspacePanelTabState(cur, tab), defaults),
  closeTab: (threadId, tab, defaults) =>
    updateThread(threadId, (cur) => closeWorkspacePanelTabState(cur, tab), defaults),
  openIssue: (threadId, issueIdOrCode, defaults) =>
    updateThread(threadId, (cur) => openIssuePanelState(cur, issueIdOrCode), defaults),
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
    if (!threadId || !(threadId in stateByThread)) return;
    const { [threadId]: _removed, ...rest } = stateByThread;
    stateByThread = rest;
    emit();
  },
  resetAll: () => {
    if (Object.keys(stateByThread).length === 0) return;
    stateByThread = {};
    emit();
  },
};

let snapshotRef: WorkspacePanelStore = {
  byThread: stateByThread,
  ...STORE_ACTIONS,
};

export function getWorkspacePanelStore(): WorkspacePanelStore {
  return snapshotRef;
}

export function useWorkspacePanelStore<T>(
  selector: (store: WorkspacePanelStore) => T,
): T {
  const store = React.useSyncExternalStore(
    subscribeWorkspacePanelStore,
    getWorkspacePanelStore,
    getWorkspacePanelStore,
  );
  return selector(store);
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
