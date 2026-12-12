import { describe, expect, test } from "bun:test";
import {
  isWorkspaceTabClosable,
  isWorkspaceTabNavKey,
  workspaceTabNavTarget,
} from "./workspace-tab-nav";

const TABS = ["overview", "issues", "files", "prs", "issue:abc"];

describe("workspace tab keyboard navigation", () => {
  test("moves to the next and previous tab with wrap-around", () => {
    expect(workspaceTabNavTarget(TABS, "issues", "ArrowRight")).toBe("files");
    expect(workspaceTabNavTarget(TABS, "issue:abc", "ArrowRight")).toBe("overview");
    expect(workspaceTabNavTarget(TABS, "overview", "ArrowLeft")).toBe("issue:abc");
    expect(workspaceTabNavTarget(TABS, "files", "ArrowLeft")).toBe("issues");
  });

  test("Home and End jump to the ends and other keys do not move", () => {
    expect(workspaceTabNavTarget(TABS, "prs", "Home")).toBe("overview");
    expect(workspaceTabNavTarget(TABS, "prs", "End")).toBe("issue:abc");
    expect(workspaceTabNavTarget(TABS, "prs", "Enter")).toBeNull();
    expect(workspaceTabNavTarget([], "overview", "ArrowRight")).toBeNull();
  });

  test("an active tab that is not visible starts from the front", () => {
    expect(workspaceTabNavTarget(TABS, "setup", "ArrowRight")).toBe("overview");
    expect(workspaceTabNavTarget(TABS, "setup", "ArrowLeft")).toBe("issue:abc");
  });

  test("only navigation keys are handled", () => {
    for (const key of ["ArrowRight", "ArrowLeft", "Home", "End"]) {
      expect(isWorkspaceTabNavKey(key)).toBe(true);
    }
    for (const key of ["Delete", "Enter", "a", "ArrowUp"]) {
      expect(isWorkspaceTabNavKey(key)).toBe(false);
    }
  });

  test("overview and issues are pinned; other tabs are closable", () => {
    expect(isWorkspaceTabClosable("overview")).toBe(false);
    expect(isWorkspaceTabClosable("issues")).toBe(false);
    expect(isWorkspaceTabClosable("files")).toBe(true);
    expect(isWorkspaceTabClosable("issue:abc")).toBe(true);
  });
});
