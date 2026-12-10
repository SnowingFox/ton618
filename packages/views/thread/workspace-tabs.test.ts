import { describe, expect, test } from "bun:test";
import {
  DEFAULT_THREAD_WORKSPACE,
  closeWorkspaceTabState,
  extractFileLineChanges,
  openChangesTabState,
  openFileTabState,
  openFilesTabState,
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
