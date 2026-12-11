import { beforeEach, describe, expect, test } from "bun:test";
import {
  DEFAULT_WORKSPACE_PANEL_MINIMAL,
  DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
  WORKSPACE_PANEL_PERSIST_MAX_ENTRIES,
  closeIssueTabState,
  closeWorkspacePanelTabState,
  defaultWorkspacePanelState,
  getThreadWorkspacePanelState,
  getWorkspacePanelStore,
  isIssueTabId,
  issueTabId,
  openBotFilePanelState,
  openIssuePanelState,
  openIssueTabState,
  openSubagentPanelState,
  openWorkspacePanelTabState,
  parseIssueTabId,
  partializeWorkspacePanelState,
  sanitizePersistedWorkspacePanel,
  setActiveWorkspacePanelTabState,
  subscribeWorkspacePanelStore,
  type WorkspacePanelThreadState,
} from "./workspace-panel-store";

describe("workspace-panel-store pure state transitions", () => {
  test("selects default tabs for bots/project-bound threads vs standalone threads", () => {
    expect(defaultWorkspacePanelState({ isBot: true })).toBe(
      DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
    );
    expect(defaultWorkspacePanelState({ hasProject: true })).toBe(
      DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
    );
    expect(defaultWorkspacePanelState({})).toBe(DEFAULT_WORKSPACE_PANEL_MINIMAL);
    expect(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES.openTabs).toEqual([
      "overview",
      "issues",
    ]);
    expect(DEFAULT_WORKSPACE_PANEL_MINIMAL.openTabs).toEqual(["overview"]);
  });

  test("openTab and setActiveTab add tabs without duplication and are idempotent", () => {
    let state = DEFAULT_WORKSPACE_PANEL_WITH_ISSUES;
    state = openWorkspacePanelTabState(state, "files");
    expect(state.openTabs).toEqual(["overview", "issues", "files"]);
    expect(state.activeTab).toBe("files");

    // Re-opening the active tab returns the exact same reference
    expect(openWorkspacePanelTabState(state, "files")).toBe(state);

    // Switching back to an already-open tab does not duplicate it
    state = setActiveWorkspacePanelTabState(state, "issues");
    expect(state.openTabs).toEqual(["overview", "issues", "files"]);
    expect(state.activeTab).toBe("issues");
  });

  test("closeTab refuses to close overview and selects neighbor when closing active tab", () => {
    let state = openWorkspacePanelTabState(
      openWorkspacePanelTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "files"),
      "setup",
    );
    expect(state.openTabs).toEqual(["overview", "issues", "files", "setup"]);
    expect(state.activeTab).toBe("setup");

    // Cannot close overview
    expect(closeWorkspacePanelTabState(state, "overview")).toBe(state);

    // Closing an inactive tab keeps activeTab unchanged
    state = closeWorkspacePanelTabState(state, "issues");
    expect(state.openTabs).toEqual(["overview", "files", "setup"]);
    expect(state.activeTab).toBe("setup");

    // Closing the active tab moves selection to its left neighbor
    state = closeWorkspacePanelTabState(state, "setup");
    expect(state.openTabs).toEqual(["overview", "files"]);
    expect(state.activeTab).toBe("files");

    state = closeWorkspacePanelTabState(state, "files");
    expect(state.openTabs).toEqual(["overview"]);
    expect(state.activeTab).toBe("overview");
  });

  test("openIssue, openBotFile, and openSubagent activate their tab and record focus targets", () => {
    let state = DEFAULT_WORKSPACE_PANEL_MINIMAL;

    state = openIssuePanelState(state, "ISS-42");
    expect(state.activeTab).toBe("issue:ISS-42");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:ISS-42"]);

    state = openBotFilePanelState(state, "./reports/summary.md");
    expect(state.activeTab).toBe("files");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:ISS-42", "files"]);
    expect(state.focusedBotFilePath).toBe("reports/summary.md");

    state = openSubagentPanelState(state, "task-9");
    expect(state.activeTab).toBe("subagent");
    expect(state.openTabs).toEqual([
      "overview",
      "issues",
      "issue:ISS-42",
      "files",
      "subagent",
    ]);
    expect(state.activeSubagentTaskId).toBe("task-9");

    // Closing subagent tab clears its focused task id
    state = closeWorkspacePanelTabState(state, "subagent");
    expect(state.activeSubagentTaskId).toBeNull();
    expect(state.activeTab).toBe("files");
  });
});

describe("workspace-panel-store external store", () => {
  beforeEach(() => {
    getWorkspacePanelStore().resetAll();
  });

  test("isolates per-thread state and notifies subscribers on changes", () => {
    let notifications = 0;
    const unsub = subscribeWorkspacePanelStore(() => {
      notifications += 1;
    });

    const store = getWorkspacePanelStore();
    store.openIssue("bot-1", "TON-7", { isBot: true });
    store.openBotFile("bot-1", "SOUL.md", { isBot: true });
    store.openSubagent("thread-2", "sub-1", { isBot: false, hasProject: false });

    const snap = getWorkspacePanelStore();
    const botState = getThreadWorkspacePanelState(snap.byThread, "bot-1", {
      isBot: true,
    });
    const threadState = getThreadWorkspacePanelState(snap.byThread, "thread-2");

    expect(botState.activeTab).toBe("files");
    expect(botState.focusedBotFilePath).toBe("SOUL.md");
    expect(botState.openTabs).toEqual(["overview", "issues", "issue:TON-7", "files"]);
    expect(botState.isBot).toBe(true);

    expect(threadState.activeTab).toBe("subagent");
    expect(threadState.activeSubagentTaskId).toBe("sub-1");
    expect(threadState.openTabs).toEqual(["overview", "subagent"]);
    expect(threadState.isBot).toBeUndefined();
    expect(notifications).toBe(3);

    // No-op transition should not notify
    store.closeTab("bot-1", "overview", { isBot: true });
    expect(notifications).toBe(3);

    store.resetThread("thread-2");
    expect(getWorkspacePanelStore().byThread["thread-2"]).toBeUndefined();
    expect(notifications).toBe(4);

    unsub();
  });
});

describe("workspace-panel-store issue tabs", () => {
  test("issue tab id helpers round-trip", () => {
    expect(issueTabId(" TON-1 ")).toBe("issue:TON-1");
    expect(isIssueTabId("issue:TON-1")).toBe(true);
    expect(isIssueTabId("issue:")).toBe(false);
    expect(isIssueTabId("issues")).toBe(false);
    expect(parseIssueTabId("issue:abc-123")).toBe("abc-123");
    expect(parseIssueTabId("overview")).toBeNull();
  });

  test("opens issue tabs after Issues in opening order and dedupes", () => {
    let state = openWorkspacePanelTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "files");
    state = openIssueTabState(state, "TON-1");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:TON-1", "files"]);
    expect(state.activeTab).toBe("issue:TON-1");

    state = openIssueTabState(state, "TON-2");
    expect(state.openTabs).toEqual([
      "overview",
      "issues",
      "issue:TON-1",
      "issue:TON-2",
      "files",
    ]);
    expect(state.activeTab).toBe("issue:TON-2");

    // Re-opening activates without duplicating; re-opening the active one is a no-op.
    state = openIssueTabState(state, "TON-1");
    expect(state.openTabs).toHaveLength(5);
    expect(state.activeTab).toBe("issue:TON-1");
    expect(openIssueTabState(state, "TON-1")).toBe(state);

    // Empty ids open the Issues list.
    expect(openIssueTabState(state, "  ").activeTab).toBe("issues");
  });

  test("adds the Issues tab first when it is closed", () => {
    const state = openIssueTabState(DEFAULT_WORKSPACE_PANEL_MINIMAL, "TON-5");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:TON-5"]);
    expect(state.activeTab).toBe("issue:TON-5");
  });

  test("closing an issue tab activates its left neighbour", () => {
    let state = openIssueTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "TON-1");
    state = openIssueTabState(state, "TON-2");
    state = closeIssueTabState(state, "TON-2");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:TON-1"]);
    expect(state.activeTab).toBe("issue:TON-1");

    state = setActiveWorkspacePanelTabState(state, "overview");
    state = closeIssueTabState(state, "TON-1");
    expect(state.openTabs).toEqual(["overview", "issues"]);
    expect(state.activeTab).toBe("overview");
    expect(closeIssueTabState(state, "TON-404")).toBe(state);
  });

  test("openIssue store action opens an issue tab", () => {
    const store = getWorkspacePanelStore();
    store.resetAll();
    store.openIssue("bot-7", "TON-3", { isBot: true });
    const state = getThreadWorkspacePanelState(
      getWorkspacePanelStore().byThread,
      "bot-7",
      { isBot: true },
    );
    expect(state.activeTab).toBe("issue:TON-3");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:TON-3"]);

    getWorkspacePanelStore().closeIssueTab("bot-7", "TON-3", { isBot: true });
    expect(getWorkspacePanelStore().byThread["bot-7"]?.activeTab).toBe("issues");
    getWorkspacePanelStore().resetAll();
  });
});

describe("workspace-panel-store persistence", () => {
  const botEntry = (extra: Partial<WorkspacePanelThreadState> = {}) =>
    ({
      ...DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
      openTabs: ["overview", "issues", "issue:TON-1"],
      activeTab: "issue:TON-1",
      isBot: true,
      ...extra,
    }) satisfies WorkspacePanelThreadState;

  test("partialize keeps bot entries only and strips transient fields", () => {
    const out = partializeWorkspacePanelState({
      "bot-1": botEntry({
        focusedIssueId: "TON-1",
        activeSubagentTaskId: "task-1",
        focusedBotFilePath: "SOUL.md",
        focusedWorkspaceDir: "src",
      }),
      "thread-1": { ...DEFAULT_WORKSPACE_PANEL_MINIMAL },
    });
    expect(Object.keys(out.byThread)).toEqual(["bot-1"]);
    expect(out.byThread["bot-1"]).toEqual({
      activeTab: "issue:TON-1",
      openTabs: ["overview", "issues", "issue:TON-1"],
      isBot: true,
      focusedBotFilePath: "SOUL.md",
    });
  });

  test("partialize caps to the most recently updated bots", () => {
    const byThread: Record<string, WorkspacePanelThreadState> = {};
    for (let i = 0; i < WORKSPACE_PANEL_PERSIST_MAX_ENTRIES + 3; i += 1) {
      byThread[`bot-${i}`] = botEntry();
    }
    const keys = Object.keys(partializeWorkspacePanelState(byThread).byThread);
    expect(keys).toHaveLength(WORKSPACE_PANEL_PERSIST_MAX_ENTRIES);
    expect(keys[0]).toBe("bot-3");
  });

  test("store updates re-insert the thread so recency survives the cap", () => {
    const store = getWorkspacePanelStore();
    store.resetAll();
    store.openTab("bot-a", "files", { isBot: true });
    store.openTab("bot-b", "files", { isBot: true });
    store.openTab("bot-a", "prs", { isBot: true });
    expect(Object.keys(getWorkspacePanelStore().byThread)).toEqual(["bot-b", "bot-a"]);
    store.resetAll();
  });

  test("sanitize drops garbage and repairs tab lists", () => {
    const out = sanitizePersistedWorkspacePanel({
      byThread: {
        good: {
          activeTab: "issue:TON-2",
          openTabs: ["issues", "issue:TON-2", "bogus", "issue:", 4, "issues"],
          focusedBotFilePath: "NOTES.md",
        },
        badActive: { activeTab: "nope", openTabs: ["overview", "files"] },
        noTabs: { activeTab: "overview" },
        arr: [1, 2],
        str: "x",
      },
    });
    expect(Object.keys(out)).toEqual(["good", "badActive"]);
    expect(out.good?.openTabs).toEqual(["overview", "issues", "issue:TON-2"]);
    expect(out.good?.activeTab).toBe("issue:TON-2");
    expect(out.good?.focusedBotFilePath).toBe("NOTES.md");
    expect(out.good?.isBot).toBe(true);
    expect(out.badActive?.activeTab).toBe("overview");

    expect(sanitizePersistedWorkspacePanel(null)).toEqual({});
    expect(sanitizePersistedWorkspacePanel({ byThread: [] })).toEqual({});
    expect(sanitizePersistedWorkspacePanel("junk")).toEqual({});
  });
});
