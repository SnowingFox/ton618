import { describe, expect, test } from "bun:test";
import {
  DEFAULT_THREAD_WORKSPACE,
  closeWorkspaceTabState,
  extractFileLineChanges,
  isSameTab,
  openBrowserTabState,
  openChangesTabState,
  openFileTabState,
  openFilesTabState,
  reconcileBrowserTabsState,
} from "./workspace-tabs";

describe("workspace-tabs state transitions", () => {
  test("opens Files, file tabs, and Changes without duplicating open file paths", () => {
    let state = DEFAULT_THREAD_WORKSPACE;
    state = openFilesTabState(state);
    expect(state.filesTabOpen).toBe(true);
    expect(state.activeTab).toEqual({ kind: "files" });

    state = openFileTabState(state, "./docker-compose.yml");
    state = openFileTabState(state, "packages/views/thread/turn-view.tsx");
    state = openFileTabState(state, "docker-compose.yml");

    expect(state.openFilePaths).toEqual([
      "docker-compose.yml",
      "packages/views/thread/turn-view.tsx",
    ]);
    expect(state.activeTab).toEqual({
      kind: "file",
      path: "docker-compose.yml",
    });

    state = openChangesTabState(state);
    expect(state.changesTabOpen).toBe(true);
    expect(state.activeTab).toEqual({ kind: "changes" });
  });

  test("closing active tabs selects sensible neighbor and falls back to thread", () => {
    let state = openFileTabState(
      openFileTabState(DEFAULT_THREAD_WORKSPACE, "a.ts"),
      "b.ts",
    );
    expect(state.activeTab).toEqual({ kind: "file", path: "b.ts" });

    state = closeWorkspaceTabState(state, { kind: "file", path: "b.ts" });
    expect(state.openFilePaths).toEqual(["a.ts"]);
    expect(state.activeTab).toEqual({ kind: "file", path: "a.ts" });

    state = closeWorkspaceTabState(state, { kind: "file", path: "a.ts" });
    expect(state.openFilePaths).toEqual([]);
    expect(state.activeTab).toEqual({ kind: "files" });

    state = closeWorkspaceTabState(state, { kind: "files" });
    expect(state.filesTabOpen).toBe(false);
    expect(state.activeTab).toEqual({ kind: "thread" });
  });

  test("extractFileLineChanges distinguishes modified vs pure added lines", () => {
    const patch = [
      "@@ -1,4 +1,5 @@",
      " line 1",
      "-old line 2",
      "+new line 2",
      "+added line 3",
      " line 4",
      "+pure add at 5",
    ].join("\n");

    const map = extractFileLineChanges({
      path: "demo.ts",
      status: "modified",
      additions: 3,
      deletions: 1,
      patch,
    });

    expect(map.get(1)).toBeUndefined();
    expect(map.get(2)).toBe("modify");
    expect(map.get(3)).toBe("add");
    expect(map.get(4)).toBeUndefined();
    expect(map.get(5)).toBe("add");
  });
});

describe("workspace-tabs browser tabs", () => {
  test("opening, re-selecting and closing a browser tab", () => {
    let state = openBrowserTabState(DEFAULT_THREAD_WORKSPACE, "t1");
    expect(state.activeTab).toEqual({ kind: "browser", tabId: "t1" });
    expect(openBrowserTabState(state, "t1")).toBe(state);
    expect(openBrowserTabState(state, "")).toBe(state);
    expect(isSameTab(state.activeTab, { kind: "browser", tabId: "t1" })).toBe(true);
    expect(isSameTab(state.activeTab, { kind: "browser", tabId: "t2" })).toBe(false);

    // Closing another browser tab keeps the selection; closing the active one returns to the thread.
    expect(closeWorkspaceTabState(state, { kind: "browser", tabId: "t2" })).toBe(state);
    state = closeWorkspaceTabState(state, { kind: "browser", tabId: "t1" });
    expect(state.activeTab).toEqual({ kind: "thread" });
  });

  test("a tab closed elsewhere moves the selection to the newest remaining tab", () => {
    const onT2 = openBrowserTabState(DEFAULT_THREAD_WORKSPACE, "t2");
    expect(reconcileBrowserTabsState(onT2, ["t1", "t2"])).toBe(onT2);
    expect(reconcileBrowserTabsState(onT2, ["t1", "t3"]).activeTab).toEqual({
      kind: "browser",
      tabId: "t3",
    });
    expect(reconcileBrowserTabsState(onT2, []).activeTab).toEqual({ kind: "thread" });
    // Non-browser selections are untouched.
    expect(reconcileBrowserTabsState(DEFAULT_THREAD_WORKSPACE, [])).toBe(
      DEFAULT_THREAD_WORKSPACE,
    );
  });
});
