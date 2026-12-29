import { beforeEach, describe, expect, test } from "bun:test";
import {
  DEFAULT_CAPTAIN_PANEL_TABS,
  DEFAULT_WORKSPACE_PANEL_CAPTAIN,
  DEFAULT_WORKSPACE_PANEL_MINIMAL,
  DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
  DEFAULT_WORKSPACE_PANEL_WORKSTREAM,
  DEFAULT_WORKSTREAM_PANEL_TABS,
  WORKSPACE_PANEL_PERSIST_MAX_ENTRIES,
  WORKSPACE_PANEL_PERSIST_VERSION,
  closeIssueTabState,
  closeShellTabState,
  closeSideTabState,
  closeWorkspacePanelTabState,
  defaultWorkspacePanelState,
  getThreadWorkspacePanelState,
  getWorkspacePanelStore,
  isBotOnlyWorkspacePanelTab,
  migratePersistedWorkspacePanel,
  visiblePanelTabs,
  openFolderState,
  openFlowTabState,
  closeDesktopTabState,
  closeFlowTabState,
  parseDesktopTabId,
  parseFlowTabId,
  desktopTabId,
  deviceShellTabId,
  isDesktopTabId,
  isFlowTabId,
  openDesktopTabState,
  openDeviceShellTabState,
  replaceDesktopTabState,
  isIssueTabId,
  isShellTabId,
  isSideTabId,
  issueTabId,
  nextShellTabId,
  openIssuePanelState,
  openIssueTabState,
  openShellTabState,
  openSideTabState,
  openSubagentPanelState,
  openWorkspacePanelTabState,
  parseIssueTabId,
  parseShellTabId,
  parseSideTabId,
  partializeWorkspacePanelState,
  replaceIssueTabState,
  replaceShellTabState,
  sanitizePersistedWorkspacePanel,
  setActiveWorkspacePanelTabState,
  shellTabId,
  sideTabId,
  subscribeWorkspacePanelStore,
  type WorkspacePanelTab,
  type WorkspacePanelThreadState,
} from "./workspace-panel-store";

describe("workspace-panel-store pure state transitions", () => {
  test("selects default tabs for captains, workstreams, project-bound threads, and standalone threads", () => {
    expect(defaultWorkspacePanelState({ isBot: true })).toBe(
      DEFAULT_WORKSPACE_PANEL_CAPTAIN,
    );
    expect(defaultWorkspacePanelState({ isBot: true, isWorkstream: true })).toBe(
      DEFAULT_WORKSPACE_PANEL_WORKSTREAM,
    );
    expect(defaultWorkspacePanelState({ hasProject: true })).toBe(
      DEFAULT_WORKSPACE_PANEL_WITH_ISSUES,
    );
    expect(defaultWorkspacePanelState({})).toBe(DEFAULT_WORKSPACE_PANEL_MINIMAL);
    expect(DEFAULT_WORKSPACE_PANEL_CAPTAIN.openTabs).toEqual([...DEFAULT_CAPTAIN_PANEL_TABS]);
    expect(DEFAULT_WORKSPACE_PANEL_WORKSTREAM.openTabs).toEqual([...DEFAULT_WORKSTREAM_PANEL_TABS]);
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

  test("closeTab refuses ONLY overview and allows closing every other static tab", () => {
    const closableTabs: WorkspacePanelTab[] = [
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
    let state: WorkspacePanelThreadState = DEFAULT_WORKSPACE_PANEL_MINIMAL;
    for (const tab of closableTabs) {
      state = openWorkspacePanelTabState(state, tab);
    }
    state = openFolderState(state, "drive", "owner/2026-12-29/");
    expect(state.focusedDrivePath).toBe("owner/2026-12-29");

    // Overview is the ONLY non-closable tab.
    expect(closeWorkspacePanelTabState(state, "overview")).toBe(state);

    // Every other tab closes cleanly.
    for (const tab of closableTabs) {
      state = closeWorkspacePanelTabState(state, tab);
      expect(state.openTabs).not.toContain(tab);
    }
    expect(state.openTabs).toEqual(["overview"]);
    expect(state.activeTab).toBe("overview");
    expect(state.focusedDrivePath).toBeNull();
  });

  test("closing a tab on a workstream skips hidden Outcomes/Integrations when selecting left neighbor", () => {
    // Mirrors a v1-migrated workstream entry whose stored openTabs include captain defaults.
    const state: WorkspacePanelThreadState = {
      ...DEFAULT_WORKSPACE_PANEL_CAPTAIN,
      activeTab: "issues",
      isBot: true,
    };
    const closed = closeWorkspacePanelTabState(state, "issues", {
      isBot: true,
      isWorkstream: true,
    });
    expect(closed.openTabs).toEqual(["overview", "flows", "drive", "memory"]);
    expect(closed.activeTab).toBe("flows");
  });

  test("openIssue, openFolder, and openSubagent activate their tab and record focus targets", () => {
    let state = DEFAULT_WORKSPACE_PANEL_MINIMAL;

    state = openIssuePanelState(state, "ISS-42");
    expect(state.activeTab).toBe("issue:ISS-42");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:ISS-42"]);

    state = openFolderState(state, "files", "./src/checkout/");
    expect(state.activeTab).toBe("files");
    expect(state.openTabs).toEqual(["overview", "issues", "issue:ISS-42", "files"]);
    expect(state.focusedWorkspaceDir).toBe("src/checkout");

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
    store.openDocument("bot-1", "home", "SOUL.md", { keep: true }, { isBot: true });
    store.openSubagent("thread-2", "sub-1", { isBot: false, hasProject: false });

    const snap = getWorkspacePanelStore();
    const botState = getThreadWorkspacePanelState(snap.byThread, "bot-1", {
      isBot: true,
    });
    const threadState = getThreadWorkspacePanelState(snap.byThread, "thread-2");

    expect(botState.activeTab).toBe("home:SOUL.md");
    expect(botState.openTabs).toEqual([
      "overview",
      "flows",
      "outcomes",
      "issues",
      "issue:TON-7",
      "home:SOUL.md",
      "drive",
      "memory",
    ]);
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

  test("a resolved {id, code} reuses a tab opened by code instead of duplicating it", () => {
    // Deep link opened the issue by code; a list click then opens it by id.
    let state = openIssueTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "TON-3");
    state = openIssueTabState(state, "TON-9");
    state = openIssueTabState(state, { id: "uuid-3", code: "TON-3" });
    expect(state.openTabs).toEqual(["overview", "issues", "issue:uuid-3", "issue:TON-9"]);
    expect(state.activeTab).toBe("issue:uuid-3");

    // Re-opening by id+code is now a plain activation / no-op.
    expect(openIssueTabState(state, { id: "uuid-3", code: "TON-3" }).activeTab).toBe(
      "issue:uuid-3",
    );
    state = setActiveWorkspacePanelTabState(state, "issue:uuid-3");
    expect(openIssueTabState(state, { id: "uuid-3", code: "TON-3" })).toBe(state);
  });

  test("a resolved ref opens a new id-keyed tab and drops a stale code duplicate", () => {
    let state = openIssueTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, { id: "uuid-1", code: "TON-1" });
    expect(state.openTabs).toEqual(["overview", "issues", "issue:uuid-1"]);
    // Both keys somehow open (e.g. restored from storage): opening by ref collapses them.
    state = { ...state, openTabs: [...state.openTabs, "issue:TON-1"], activeTab: "overview" };
    state = openIssueTabState(state, { id: "uuid-1", code: "TON-1" });
    expect(state.openTabs).toEqual(["overview", "issues", "issue:uuid-1"]);
    expect(state.activeTab).toBe("issue:uuid-1");
    // A ref without an id falls back to the code; an empty ref opens the Issues list.
    expect(openIssueTabState(DEFAULT_WORKSPACE_PANEL_MINIMAL, { id: "", code: "TON-4" }).activeTab).toBe(
      "issue:TON-4",
    );
    expect(openIssueTabState(state, { id: " ", code: null }).activeTab).toBe("issues");
  });

  test("replaceIssueTabState re-keys in place and dedupes", () => {
    let state = openIssueTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "TON-1");
    state = openIssueTabState(state, "TON-2");
    state = openWorkspacePanelTabState(state, "files");
    state = setActiveWorkspacePanelTabState(state, "issue:TON-1");

    const renamed = replaceIssueTabState(state, "TON-1", "uuid-1");
    expect(renamed.openTabs).toEqual(["overview", "issues", "issue:uuid-1", "issue:TON-2", "files"]);
    expect(renamed.activeTab).toBe("issue:uuid-1");

    // Target already open: the code tab is dropped and activation moves to the survivor.
    const merged = replaceIssueTabState(
      { ...renamed, openTabs: [...renamed.openTabs, "issue:TON-1"], activeTab: "issue:TON-1" },
      "TON-1",
      "uuid-1",
    );
    expect(merged.openTabs).toEqual(["overview", "issues", "issue:uuid-1", "issue:TON-2", "files"]);
    expect(merged.activeTab).toBe("issue:uuid-1");

    // No-ops return the same object.
    expect(replaceIssueTabState(renamed, "TON-404", "uuid-404")).toBe(renamed);
    expect(replaceIssueTabState(renamed, "uuid-1", "uuid-1")).toBe(renamed);
    expect(replaceIssueTabState(renamed, "", "uuid-1")).toBe(renamed);
  });

  test("replaceIssueTab store action renames a deep-linked tab and never creates state", () => {
    const store = getWorkspacePanelStore();
    store.resetAll();
    store.replaceIssueTab("bot-9", "TON-3", "uuid-3", { isBot: true });
    expect(getWorkspacePanelStore().byThread["bot-9"]).toBeUndefined();

    store.openIssueTab("bot-9", "TON-3", { isBot: true });
    store.replaceIssueTab("bot-9", "TON-3", "uuid-3", { isBot: true });
    store.openIssueTab("bot-9", { id: "uuid-3", code: "TON-3" }, { isBot: true });
    const state = getWorkspacePanelStore().byThread["bot-9"]!;
    expect(state.openTabs).toEqual([
      "overview",
      "flows",
      "outcomes",
      "issues",
      "issue:uuid-3",
      "drive",
      "memory",
    ]);
    expect(state.activeTab).toBe("issue:uuid-3");
    getWorkspacePanelStore().resetAll();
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
    expect(state.openTabs).toEqual([
      "overview",
      "flows",
      "outcomes",
      "issues",
      "issue:TON-3",
      "drive",
      "memory",
    ]);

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
        focusedWorkspaceDir: "src",
        closedTabs: [{ tab: "files", at: 1 }],
      }),
      "thread-1": { ...DEFAULT_WORKSPACE_PANEL_MINIMAL },
    });
    expect(Object.keys(out.byThread)).toEqual(["bot-1"]);
    expect(out.byThread["bot-1"]).toEqual({
      activeTab: "issue:TON-1",
      openTabs: ["overview", "issues", "issue:TON-1"],
      isBot: true,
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
          openTabs: ["issues", "issue:TON-2", "bogus", "issue:", 4, "issues", "file:", "drive:a.md"],
          recentDocuments: ["drive:a.md", "files", 7],
        },
        badActive: { activeTab: "nope", openTabs: ["overview", "files"] },
        noTabs: { activeTab: "overview" },
        arr: [1, 2],
        str: "x",
      },
    });
    expect(Object.keys(out)).toEqual(["good", "badActive"]);
    expect(out.good?.openTabs).toEqual(["overview", "issues", "issue:TON-2", "drive:a.md"]);
    expect(out.good?.activeTab).toBe("issue:TON-2");
    expect(out.good?.recentDocuments).toEqual(["drive:a.md"]);
    expect(out.good?.isBot).toBe(true);
    expect(out.badActive?.activeTab).toBe("overview");

    expect(sanitizePersistedWorkspacePanel(null)).toEqual({});
    expect(sanitizePersistedWorkspacePanel({ byThread: [] })).toEqual({});
    expect(sanitizePersistedWorkspacePanel("junk")).toEqual({});
  });

  test("shell tabs: open several shells, re-key pending wake in place, close, and drop pending on reload", () => {
    expect(shellTabId("sbx_1")).toBe("shell:sbx_1");
    expect(shellTabId("sbx_1", 2)).toBe("shell:sbx_1:2");
    expect(isShellTabId("shell:sbx_1")).toBe(true);
    expect(parseShellTabId("shell:sbx_1")).toEqual({ mode: "cloud", sandboxId: "sbx_1", nodeId: "", instance: 1, pending: false });
    expect(parseShellTabId("shell:sbx_1:2")).toEqual({ mode: "cloud", sandboxId: "sbx_1", nodeId: "", instance: 2, pending: false });
    expect(parseShellTabId("shell:pending:1")).toEqual({ mode: "cloud", sandboxId: "", nodeId: "", instance: 1, pending: true });
    expect(deviceShellTabId("dev-1")).toBe("shell:device:dev-1");
    expect(parseShellTabId("shell:device:dev-1")).toEqual({ mode: "device", sandboxId: "", nodeId: "dev-1", instance: 1, pending: false });
    expect(parseShellTabId("shell:device:")).toBeNull();

    let state = DEFAULT_WORKSPACE_PANEL_MINIMAL;
    const first = openShellTabState(state, null);
    expect(first.tabId).toBe("shell:pending:1");
    state = first.state;
    expect(state.activeTab).toBe("shell:pending:1");

    // Re-key pending tab in place once wake resolves sandbox id.
    state = replaceShellTabState(state, "shell:pending:1", "sbx_abc");
    expect(state.openTabs).toEqual(["overview", "shell:sbx_abc"]);
    expect(state.activeTab).toBe("shell:sbx_abc");

    // Opening a second shell on the same sandbox gets :2.
    const second = openShellTabState(state, "sbx_abc");
    expect(second.tabId).toBe("shell:sbx_abc:2");
    expect(nextShellTabId(second.state.openTabs, "sbx_abc")).toBe("shell:sbx_abc:3");
    state = second.state;
    expect(state.openTabs).toEqual(["overview", "shell:sbx_abc", "shell:sbx_abc:2"]);

    // Closing the second shell returns focus to the first shell.
    state = closeShellTabState(state, "shell:sbx_abc:2");
    expect(state.openTabs).toEqual(["overview", "shell:sbx_abc"]);
    expect(state.activeTab).toBe("shell:sbx_abc");

    // Sanitize drops ephemeral pending tabs on reload while keeping resolved shell tabs.
    const sanitized = sanitizePersistedWorkspacePanel({
      byThread: {
        bot1: {
          activeTab: "shell:pending:1",
          openTabs: ["overview", "shell:pending:1", "shell:sbx_abc"],
        },
      },
    });
    expect(sanitized.bot1?.openTabs).toEqual(["overview", "shell:sbx_abc"]);
    expect(sanitized.bot1?.activeTab).toBe("overview");

    // Device shell tabs (TON-246): single session per thread+user — reuses existing tab instead of opening Shell 2.
    let devState = DEFAULT_WORKSPACE_PANEL_MINIMAL;
    const d1 = openDeviceShellTabState(devState, "dev-mac-1");
    expect(d1.tabId).toBe("shell:device:dev-mac-1");
    expect(d1.state.openTabs).toEqual(["overview", "shell:device:dev-mac-1"]);
    expect(d1.state.activeTab).toBe("shell:device:dev-mac-1");

    // Clicking Shell again while on Overview focuses the existing device shell tab instead of duplicating.
    devState = setActiveWorkspacePanelTabState(d1.state, "overview");
    const d2 = openDeviceShellTabState(devState, "dev-mac-1");
    expect(d2.tabId).toBe("shell:device:dev-mac-1");
    expect(d2.state.openTabs).toEqual(["overview", "shell:device:dev-mac-1"]);
    expect(d2.state.activeTab).toBe("shell:device:dev-mac-1");

    // Switching device node re-keys the single device shell tab in place.
    const d3 = openDeviceShellTabState(d2.state, "dev-mac-2");
    expect(d3.tabId).toBe("shell:device:dev-mac-2");
    expect(d3.state.openTabs).toEqual(["overview", "shell:device:dev-mac-2"]);
    expect(d3.state.activeTab).toBe("shell:device:dev-mac-2");
  });

  test("side chat tab helpers open, close, and survive persistence sanitization", () => {
    expect(sideTabId(" side_1 ")).toBe("side:side_1");
    expect(isSideTabId("side:side_1")).toBe(true);
    expect(isSideTabId("side:")).toBe(false);
    expect(isSideTabId("overview")).toBe(false);
    expect(parseSideTabId("side:side_1")).toBe("side_1");
    expect(parseSideTabId("issue:TON-1")).toBeNull();

    let state = openSideTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "side_1");
    expect(state.openTabs).toEqual(["overview", "issues", "side:side_1"]);
    expect(state.activeTab).toBe("side:side_1");
    expect(openSideTabState(state, "side_1")).toBe(state);
    expect(openSideTabState(state, "  ")).toBe(state);

    state = openSideTabState(state, "side_2");
    expect(state.openTabs).toEqual(["overview", "issues", "side:side_1", "side:side_2"]);
    state = closeSideTabState(state, "side_2");
    expect(state.openTabs).toEqual(["overview", "issues", "side:side_1"]);
    expect(state.activeTab).toBe("side:side_1");

    const sanitized = sanitizePersistedWorkspacePanel({
      byThread: {
        bot1: {
          activeTab: "side:side_1",
          openTabs: ["overview", "side:side_1", "side:"],
        },
      },
    });
    expect(sanitized.bot1?.openTabs).toEqual(["overview", "side:side_1"]);
    expect(sanitized.bot1?.activeTab).toBe("side:side_1");

    const store = getWorkspacePanelStore();
    store.resetAll();
    store.openSideTab("th-9", "side_abc");
    expect(getWorkspacePanelStore().byThread["th-9"]?.activeTab).toBe("side:side_abc");
    store.closeSideTab("th-9", "side_abc");
    expect(getWorkspacePanelStore().byThread["th-9"]?.activeTab).toBe("overview");
    store.resetAll();
  });

  test("integrations tab opens, closes cleanly, is bot-only, and survives persistence sanitization", () => {
    const opened = openWorkspacePanelTabState(DEFAULT_WORKSPACE_PANEL_WITH_ISSUES, "integrations");
    expect(opened.activeTab).toBe("integrations");
    expect(opened.openTabs).toEqual(["overview", "issues", "integrations"]);
    expect(isBotOnlyWorkspacePanelTab("integrations")).toBe(true);
    expect(isBotOnlyWorkspacePanelTab("setup")).toBe(true);
    expect(isBotOnlyWorkspacePanelTab("issues")).toBe(false);

    const persisted = partializeWorkspacePanelState({ "bot-1": { ...opened, isBot: true } });
    const restored = sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(persisted)));
    expect(restored["bot-1"]?.openTabs).toEqual(["overview", "issues", "integrations"]);
    expect(restored["bot-1"]?.activeTab).toBe("integrations");

    const closed = closeWorkspacePanelTabState(opened, "integrations");
    expect(closed.openTabs).toEqual(["overview", "issues"]);
    expect(closed.activeTab).toBe("issues");
    // visiblePanelTabs pins only overview first and never re-injects closed tabs.
    expect(visiblePanelTabs(["overview", "files"], true)).toEqual(["overview", "files"]);
    expect(visiblePanelTabs(["files", "issues"], true)).toEqual(["overview", "files", "issues"]);
    // Regular captains drop Integrations; managed connector agents keep it (TON-606).
    expect(visiblePanelTabs(["overview", "issues", "issue:TON-3", "integrations"], true)).toEqual([
      "overview",
      "issues",
      "issue:TON-3",
    ]);
    expect(visiblePanelTabs(["overview", "issues", "issue:TON-3", "integrations"], true, false, true)).toEqual([
      "overview",
      "issues",
      "issue:TON-3",
      "integrations",
    ]);
    expect(visiblePanelTabs(opened.openTabs, false)).toEqual(["overview", "issues"]);
  });

  test("Flows, Outcomes, Issues, Drive, and Memory default open on regular captains; Integrations only on connector agents (TON-320, TON-606)", () => {
    let state = defaultWorkspacePanelState({ isBot: true });
    expect(visiblePanelTabs(state.openTabs, true)).toEqual([
      "overview",
      "flows",
      "outcomes",
      "issues",
      "drive",
      "memory",
    ]);

    const connectorState = defaultWorkspacePanelState({ isBot: true, isConnector: true });
    expect(visiblePanelTabs(connectorState.openTabs, true, false, true)).toEqual([
      "overview",
      "integrations",
      "flows",
      "issues",
      "drive",
      "memory",
    ]);

    for (const tab of ["flows", "outcomes", "issues", "drive", "memory"] as const) {
      state = closeWorkspacePanelTabState(state, tab);
      expect(state.openTabs).not.toContain(tab);
      expect(visiblePanelTabs(state.openTabs, true)).not.toContain(tab);
    }
    expect(state.openTabs).toEqual(["overview"]);
    expect(visiblePanelTabs(state.openTabs, true)).toEqual(["overview"]);

    // Closing persists across reloads without re-injecting closed tabs.
    const persisted = partializeWorkspacePanelState({ "bot-1": { ...state, isBot: true } });
    const restored = sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(persisted)));
    expect(restored["bot-1"]?.openTabs).toEqual(["overview"]);

    // Reopening from `+` puts the tab back and activates it.
    state = openWorkspacePanelTabState(state, "memory");
    state = openWorkspacePanelTabState(state, "flows");
    expect(visiblePanelTabs(state.openTabs, true)).toEqual(["overview", "memory", "flows"]);
    expect(state.activeTab).toBe("flows");

    // Never shown on a plain thread.
    expect(visiblePanelTabs(["overview", "flows", "outcomes", "drive", "memory"], false)).toEqual([
      "overview",
    ]);
  });

  test("the page behind + is temporary: a reload returns to Overview, and the other tabs stay", () => {
    const files = openWorkspacePanelTabState(DEFAULT_WORKSPACE_PANEL_CAPTAIN, "files");
    const opened = openWorkspacePanelTabState(files, "new");
    expect(openWorkspacePanelTabState(opened, "new")).toBe(opened);
    expect(closeWorkspacePanelTabState(opened, "new").activeTab).toBe("files");
    const restored = sanitizePersistedWorkspacePanel(partializeWorkspacePanelState({ cap: { ...opened, isBot: true } }));
    expect(restored.cap?.openTabs).toEqual([...DEFAULT_WORKSPACE_PANEL_CAPTAIN.openTabs, "files"]);
    expect(restored.cap?.activeTab).toBe("overview");
  });

  test("a panel saved on the former Activity tab opens on Overview and keeps its other tabs (TON-464)", () => {
    const saved = { byThread: { cap: { activeTab: "activity", openTabs: ["overview", "activity", "files", "issue:TON-7"], isBot: true } } };
    const cap = sanitizePersistedWorkspacePanel(saved).cap;
    expect([cap?.activeTab, cap?.openTabs]).toEqual(["overview", ["overview", "files", "issue:TON-7"]]);
  });

  test("workstream default tabs omit Outcomes and Integrations and respect closures", () => {
    const start = defaultWorkspacePanelState({ isBot: true, isWorkstream: true });
    expect(visiblePanelTabs(start.openTabs, true, true)).toEqual([
      "overview",
      "flows",
      "issues",
      "drive",
      "memory",
    ]);
    // Workstream visibility strips Outcomes and Integrations even if present in raw openTabs.
    expect(
      visiblePanelTabs(["overview", "flows", "outcomes", "issues", "integrations", "memory"], true, true),
    ).toEqual(["overview", "flows", "issues", "memory"]);

    const closed = closeWorkspacePanelTabState(start, "flows", { isBot: true, isWorkstream: true });
    expect(visiblePanelTabs(closed.openTabs, true, true)).toEqual([
      "overview",
      "issues",
      "drive",
      "memory",
    ]);
  });

  test("persisted v1->v2 migration seeds former resident tabs once, while v2 keeps closed tabs closed", () => {
    const v1 = {
      byThread: {
        "bot-legacy": {
          activeTab: "files",
          openTabs: ["overview", "issues", "issue:TON-3", "files"],
          isBot: true,
          focusedBotFilePath: "README.md",
        },
      },
    };
    const migrated = migratePersistedWorkspacePanel(v1, 1);
    expect(migrated.byThread["bot-legacy"]).toEqual({
      activeTab: "files",
      openTabs: [
        "overview",
        "flows",
        "outcomes",
        "issues",
        "drive",
        "memory",
        "issue:TON-3",
        "files",
        // The file that was open beside the tabs before TON-623 has a tab now.
        "home:README.md",
      ],
      isBot: true,
    });

    const v2 = {
      byThread: {
        "bot-trimmed": {
          activeTab: "overview",
          openTabs: ["overview", "memory"],
          isBot: true,
        },
      },
    };
    const kept = migratePersistedWorkspacePanel(v2, WORKSPACE_PANEL_PERSIST_VERSION);
    expect(kept.byThread["bot-trimmed"]?.openTabs).toEqual(["overview", "memory"]);
  });

  test("Automations opens as a closable captain-only tab", () => {
    const opened = openWorkspacePanelTabState(defaultWorkspacePanelState({ isBot: true }), "automations");
    expect(opened.activeTab).toBe("automations");
    expect(visiblePanelTabs(opened.openTabs, true)).toEqual([
      "overview",
      "flows",
      "outcomes",
      "issues",
      "drive",
      "memory",
      "automations",
    ]);
    expect(isBotOnlyWorkspacePanelTab("automations")).toBe(true);
    expect(visiblePanelTabs(opened.openTabs, false)).toEqual(["overview", "issues"]);
    const persisted = partializeWorkspacePanelState({ "bot-1": { ...opened, isBot: true } });
    const restored = sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(persisted)));
    expect(restored["bot-1"]?.openTabs).toContain("automations");
    const closed = closeWorkspacePanelTabState(opened, "automations");
    expect(closed.openTabs).not.toContain("automations");
    expect(closed.activeTab).toBe("memory");
  });

  test("Subagent preserves open order and is closable on both captains and plain threads", () => {
    expect(visiblePanelTabs(["overview", "issues", "integrations", "files", "subagent"], true, false, true)).toEqual([
      "overview",
      "issues",
      "integrations",
      "files",
      "subagent",
    ]);
    expect(visiblePanelTabs(["overview", "subagent"], false)).toEqual(["overview", "subagent"]);
  });

  test("flows open as their own closable tabs", () => {
    const start = defaultWorkspacePanelState({ isBot: true });
    const opened = openFlowTabState(start, "FL-3");
    expect(opened.openTabs).toContain("flow:FL-3");
    expect(opened.activeTab).toBe("flow:FL-3");
    expect(parseFlowTabId("flow:FL-3")).toBe("FL-3");
    expect(isFlowTabId("issue:TON-1")).toBe(false);
    const persisted = partializeWorkspacePanelState({ "bot-1": { ...opened, isBot: true } });
    const restored = sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(persisted)));
    expect(restored["bot-1"]?.openTabs).toContain("flow:FL-3");
    const closed = closeFlowTabState(opened, "FL-3");
    expect(closed.openTabs).not.toContain("flow:FL-3");
    expect(closed.activeTab).not.toBe("flow:FL-3");
  });

  test("desktop tabs open, dedupe, re-key from pending to sandbox id, and close cleanly", () => {
    expect(desktopTabId(" sbx_123 ")).toBe("desktop:sbx_123");
    expect(desktopTabId("")).toBe("desktop:new");
    expect(isDesktopTabId("desktop:sbx_123")).toBe(true);
    expect(isDesktopTabId("desktop:")).toBe(false);
    expect(parseDesktopTabId("desktop:sbx_123")).toBe("sbx_123");
    expect(parseDesktopTabId("overview")).toBeNull();

    let state = openDesktopTabState(DEFAULT_WORKSPACE_PANEL_MINIMAL, null);
    expect(state.openTabs).toEqual(["overview", "desktop:new"]);
    expect(state.activeTab).toBe("desktop:new");

    // Re-key pending tab to real sandbox id once wake succeeds.
    state = replaceDesktopTabState(state, "new", "sbx_abc");
    expect(state.openTabs).toEqual(["overview", "desktop:sbx_abc"]);
    expect(state.activeTab).toBe("desktop:sbx_abc");

    // Opening Desktop again focuses existing tab without duplicating.
    const again = openDesktopTabState(state, "sbx_abc");
    expect(again).toBe(state);

    // Opening Desktop with a newer sandbox id updates in place.
    const rotated = openDesktopTabState(state, "sbx_def");
    expect(rotated.openTabs).toEqual(["overview", "desktop:sbx_def"]);
    expect(rotated.activeTab).toBe("desktop:sbx_def");

    // Re-opening Desktop when no live sandbox exists re-keys the stale tab to pending "new".
    const resetToNew = openDesktopTabState(rotated, null);
    expect(resetToNew.openTabs).toEqual(["overview", "desktop:new"]);
    expect(resetToNew.activeTab).toBe("desktop:new");

    // Persistence drops transient `desktop:new` while keeping real sandbox ids.
    const sanitized = sanitizePersistedWorkspacePanel({
      byThread: {
        bot1: {
          activeTab: "desktop:new",
          openTabs: ["overview", "desktop:new", "desktop:sbx_abc"],
        },
      },
    });
    expect(sanitized.bot1?.openTabs).toEqual(["overview", "desktop:sbx_abc"]);
    expect(sanitized.bot1?.activeTab).toBe("overview");

    const closed = closeDesktopTabState(rotated, "sbx_def");
    expect(closed.openTabs).toEqual(["overview"]);
    expect(closed.activeTab).toBe("overview");
  });
});
