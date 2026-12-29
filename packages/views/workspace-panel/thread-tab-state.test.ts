import { describe, expect, test } from "bun:test";
import {
  MAX_SAVED_THREAD_TABS,
  WORKSPACE_PANEL_PERSIST_MAX_ENTRIES,
  partializeWorkspacePanelState,
  sanitizePersistedWorkspacePanel,
} from "./workspace-panel-persistence";
import {
  closeSideTabState,
  dropRestoredTabState,
  openSideTabState,
  openThreadTabState,
  openWorkspacePanelTabState,
  type WorkspacePanelThreadState,
} from "./workspace-panel-store";

const start = { activeTab: "overview", openTabs: ["overview", "flows", "issues", "drive"] } as unknown as WorkspacePanelThreadState;

test("a thread opens right beside Overview, and an open one comes back there", () => {
  const one = openThreadTabState(start, "crew-1");
  expect(one.openTabs).toEqual(["overview", "side:crew-1", "flows", "issues", "drive"]);
  expect(one.activeTab).toBe("side:crew-1");
  const two = openThreadTabState(one, "crew-2");
  expect(two.openTabs.slice(0, 3)).toEqual(["overview", "side:crew-2", "side:crew-1"]);
  const again = openThreadTabState(openWorkspacePanelTabState(two, "overview"), "crew-1");
  expect(again.openTabs).toEqual(["overview", "side:crew-1", "side:crew-2", "flows", "issues", "drive"]);
  expect(again.activeTab).toBe("side:crew-1");
});

test("a side thread still opens at the end", () => {
  expect(openSideTabState(start, "side-1").openTabs.at(-1)).toBe("side:side-1");
});

// TON-219: tabs opened from a link survive a reload, on any thread's page.
describe("saved thread tabs", () => {
  const reload = (byThread: Record<string, WorkspacePanelThreadState>) =>
    sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(partializeWorkspacePanelState(byThread))));
  const page = { ...start, openTabs: ["overview", "issues"] } as WorkspacePanelThreadState;
  const opened = (count: number, from = page) =>
    Array.from({ length: count }, (_, i) => `th-${i + 1}`).reduce(openThreadTabState, from);

  test("an ordinary thread keeps its thread tabs and the one that was open", () => {
    const back = reload({ "th-page": opened(2) })["th-page"]!;
    expect(back.openTabs).toEqual(["overview", "side:th-2", "side:th-1", "issues"]);
    expect(back.activeTab).toBe("side:th-2");
    expect(back.isBot).toBe(false);
  });

  test("an ordinary thread saves what was opened on it, and nothing when it only has its first tabs (TON-623)", () => {
    expect(reload({ "th-page": openWorkspacePanelTabState(page, "issues") })).toEqual({});
    const mixed = openWorkspacePanelTabState(opened(1), "files");
    expect(reload({ "th-page": mixed })["th-page"]).toMatchObject({ openTabs: ["overview", "side:th-1", "issues", "files"], activeTab: "files" });
  });

  test("the newest linked threads are saved, the open one always, and side threads are never dropped", () => {
    const many = openSideTabState(opened(MAX_SAVED_THREAD_TABS + 3), "my-side-thread");
    const back = reload({ "th-page": many })["th-page"]!;
    const linked = back.openTabs.filter((t) => t.startsWith("side:th-"));
    expect(linked).toHaveLength(MAX_SAVED_THREAD_TABS);
    expect(linked[0]).toBe(`side:th-${MAX_SAVED_THREAD_TABS + 3}`);
    expect(back.openTabs).toContain("side:my-side-thread");
    // The oldest one is in front: it stays, and the count does too.
    const oldest = reload({ "th-page": openWorkspacePanelTabState(many, "side:th-1") })["th-page"]!;
    expect(oldest.activeTab).toBe("side:th-1");
    expect(oldest.openTabs.filter((t) => t.startsWith("side:th-"))).toHaveLength(MAX_SAVED_THREAD_TABS);
  });

  test("a captain keeps its other tabs, and a closed thread tab is gone after a reload", () => {
    const captain = { ...opened(1, start), isBot: true };
    expect(reload({ cap: captain }).cap).toMatchObject({ isBot: true, openTabs: ["overview", "side:th-1", "flows", "issues", "drive"] });
    expect(reload({ cap: closeSideTabState(captain, "th-1") }).cap!.openTabs).toEqual(["overview", "flows", "issues", "drive"]);
  });

  test("only a tab that came back from a reload drops out by itself", () => {
    const fresh = opened(1);
    expect(dropRestoredTabState(fresh, "th-1")).toBe(fresh);
    const back = reload({ "th-page": opened(2) })["th-page"]!;
    const dropped = dropRestoredTabState(back, "th-2");
    expect(dropped.openTabs).toEqual(["overview", "side:th-1", "issues"]);
    expect(dropped.activeTab).not.toBe("side:th-2");
    // Clicked again after the reload: it stays, so the person sees why it can't be shown.
    const again = openThreadTabState(back, "th-2");
    expect(dropRestoredTabState(again, "th-2")).toBe(again);
  });

  test("ordinary threads never push a captain's saved tabs out", () => {
    const byThread: Record<string, WorkspacePanelThreadState> = { cap: { ...start, isBot: true } };
    for (let i = 0; i < WORKSPACE_PANEL_PERSIST_MAX_ENTRIES + 5; i += 1) byThread[`th-page-${i}`] = opened(1);
    const back = reload(byThread);
    expect(back.cap).toBeDefined();
    expect(Object.keys(back).length).toBeLessThanOrEqual(WORKSPACE_PANEL_PERSIST_MAX_ENTRIES + 1);
  });
});
