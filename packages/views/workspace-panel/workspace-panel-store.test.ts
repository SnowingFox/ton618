import { beforeEach, describe, expect, test } from "bun:test";
import {
  DEFAULT_WORKSPACE_PANEL_MINIMAL,
  DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
  closeWorkspacePanelTabState,
  defaultWorkspacePanelState,
  getThreadWorkspacePanelState,
  getWorkspacePanelStore,
  openBotFilePanelState,
  openIssuePanelState,
  openSubagentPanelState,
  openWorkspacePanelTabState,
  setActiveWorkspacePanelTabState,
  subscribeWorkspacePanelStore,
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
    expect(state.activeTab).toBe("issues");
    expect(state.openTabs).toEqual(["overview", "issues"]);
    expect(state.focusedIssueId).toBe("ISS-42");

    state = openBotFilePanelState(state, "./reports/summary.md");
    expect(state.activeTab).toBe("files");
    expect(state.openTabs).toEqual(["overview", "issues", "files"]);
    expect(state.focusedBotFilePath).toBe("reports/summary.md");

    state = openSubagentPanelState(state, "task-9");
    expect(state.activeTab).toBe("subagent");
    expect(state.openTabs).toEqual(["overview", "issues", "files", "subagent"]);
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
    expect(botState.focusedIssueId).toBe("TON-7");
    expect(botState.focusedBotFilePath).toBe("SOUL.md");
    expect(botState.openTabs).toEqual(["overview", "issues", "files"]);

    expect(threadState.activeTab).toBe("subagent");
    expect(threadState.activeSubagentTaskId).toBe("sub-1");
    expect(threadState.openTabs).toEqual(["overview", "subagent"]);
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
