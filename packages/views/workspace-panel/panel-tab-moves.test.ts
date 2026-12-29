import { describe, expect, test } from "bun:test";
import { browserPageTabId, documentTabId, parseBrowserPageTabId, parseDocumentTabId } from "./document-tab-ids";
import {
  MAX_RECENT_DOCUMENTS, keepTabState, lastClosedTab, moveDocumentsState, moveTabState, openDocumentTabState, reopenTabState, syncBrowserTabsState,
} from "./panel-tab-moves";
import { partializeWorkspacePanelState, sanitizePersistedWorkspacePanel } from "./workspace-panel-persistence";
import { closeWorkspacePanelTabState, openThreadTabState, openWorkspacePanelTabState, type WorkspacePanelThreadState } from "./workspace-panel-store";

// TON-623: which tab a document gets, which one takes over, and what a reload keeps.

const start: WorkspacePanelThreadState = { activeTab: "files", openTabs: ["overview", "files", "drive"] };
const file = (path: string) => documentTabId("file", path)!;
const doc = (state: WorkspacePanelThreadState, path: string, keep = false) => openDocumentTabState(state, file(path), { keep });

describe("document tab ids", () => {
  test("one file is one tab, however its path is written", () => {
    expect([documentTabId("file", "./src/a.ts"), documentTabId("file", "src\\a.ts "), documentTabId("drive", "/reports/x.md")]).toEqual(["file:src/a.ts", "file:src/a.ts", "drive:reports/x.md"]);
    expect(documentTabId("file", "/etc/hosts")).toBe("file:/etc/hosts");
    expect([documentTabId("file", " ./ "), documentTabId("drive", "/")]).toEqual([null, null]);
    expect(parseDocumentTabId("diff:a:b.ts")).toEqual({ kind: "diff", path: "a:b.ts" });
    expect([parseDocumentTabId("drive"), parseDocumentTabId("file:"), parseBrowserPageTabId(browserPageTabId("t1"))]).toEqual([null, null, "t1"]);
  });
});

describe("a document's tab", () => {
  test("opens behind the list it came from, and the next one takes its place", () => {
    const one = doc(start, "a.ts");
    expect(one).toMatchObject({ openTabs: ["overview", "files", "file:a.ts", "drive"], activeTab: "file:a.ts", previewTab: "file:a.ts" });
    const two = doc(one, "b.ts");
    expect(two).toMatchObject({ openTabs: ["overview", "files", "file:b.ts", "drive"], activeTab: "file:b.ts", previewTab: "file:b.ts" });
    expect(two.recentDocuments).toEqual(["file:b.ts", "file:a.ts"]);
  });

  test("stays once it is kept, and is never opened twice", () => {
    const kept = keepTabState(doc(start, "a.ts"), "file:a.ts");
    const both = doc(kept, "b.ts");
    expect(both.openTabs).toEqual(["overview", "files", "file:a.ts", "file:b.ts", "drive"]);
    expect(doc(both, "a.ts")).toMatchObject({ openTabs: both.openTabs, activeTab: "file:a.ts", previewTab: "file:b.ts" });
    expect(doc(start, "c.ts", true).previewTab).toBeUndefined();
    expect(doc(doc(start, "a.ts"), "a.ts", true).previewTab).toBeNull();
  });

  test("takes the place of the page behind +, as every tab does", () => {
    const onNew = openWorkspacePanelTabState(start, "new");
    expect(doc(onNew, "a.ts").openTabs).toEqual(["overview", "files", "drive", "file:a.ts"]);
    expect(openWorkspacePanelTabState(onNew, "drive")).toMatchObject({ openTabs: ["overview", "files", "drive"], activeTab: "drive" });
    expect(openThreadTabState(onNew, "th-1").openTabs).toEqual(["overview", "side:th-1", "files", "drive"]);
  });

  test("the recent ones are few and each only once", () => {
    const many = Array.from({ length: 12 }, (_, i) => `f${i}.ts`).reduce((s, f) => doc(s, f), start);
    const again = doc(many, "f6.ts");
    expect(again.recentDocuments).toHaveLength(MAX_RECENT_DOCUMENTS);
    expect(again.recentDocuments!.slice(0, 2)).toEqual(["file:f6.ts", "file:f11.ts"]);
    expect(new Set(again.recentDocuments).size).toBe(MAX_RECENT_DOCUMENTS);
  });
});

describe("order, closing and coming back", () => {
  const open: WorkspacePanelThreadState = { activeTab: "drive", openTabs: ["overview", "files", "drive", "issues"] };

  test("a tab moves anywhere but in front of Overview, and one that was put somewhere stays", () => {
    expect(moveTabState(open, "issues", "files").openTabs).toEqual(["overview", "issues", "files", "drive"]);
    expect(moveTabState(open, "files", "issues").openTabs).toEqual(["overview", "drive", "issues", "files"]);
    for (const [tab, over] of [["issues", "overview"], ["overview", "issues"], ["files", "files"], ["memory", "files"]] as const) expect(moveTabState(open, tab, over)).toBe(open);
    expect(moveTabState(doc(start, "a.ts"), "file:a.ts", "drive").previewTab).toBeNull();
  });

  test("a closed tab comes back to its place; one opened again since is not brought back twice", () => {
    const closed = closeWorkspacePanelTabState(closeWorkspacePanelTabState(open, "files"), "issues");
    const back = reopenTabState(closed);
    expect(back).toMatchObject({ openTabs: ["overview", "drive", "issues"], activeTab: "issues" });
    expect(reopenTabState(back)).toMatchObject({ openTabs: ["overview", "files", "drive", "issues"], activeTab: "files" });
    const opened = openWorkspacePanelTabState(closeWorkspacePanelTabState(open, "files"), "files");
    expect(lastClosedTab(opened)).toBeUndefined();
    expect(reopenTabState(opened)).toBe(opened);
  });

  test("a terminal, a desktop and a browser page are over once they are closed", () => {
    for (const tab of ["shell:sbx_1", "desktop:sbx_1", "browser:t1", "new"] as const) {
      expect(lastClosedTab(closeWorkspacePanelTabState({ ...open, openTabs: [...open.openTabs, tab] }, tab))).toBeUndefined();
    }
  });
});

describe("the browser's pages", () => {
  test("an agent's page gets a tab without taking the view, and one closed elsewhere leaves to its neighbour", () => {
    const two = syncBrowserTabsState(start, ["browser:t1", "browser:t2"]);
    expect(two).toMatchObject({ openTabs: ["overview", "files", "drive", "browser:t1", "browser:t2"], activeTab: "files" });
    expect(syncBrowserTabsState(two, ["browser:t1", "browser:t2"])).toBe(two);
    const one = syncBrowserTabsState({ ...two, activeTab: "browser:t2" }, ["browser:t1"]);
    expect([one.openTabs.at(-1), one.activeTab]).toEqual(["browser:t1", "browser:t1"]);
    expect(syncBrowserTabsState({ ...two, activeTab: "browser:t2" }, []).activeTab).toBe("drive");
  });
});

describe("files that get another path", () => {
  const drive = (path: string) => documentTabId("drive", path)!;
  const open: WorkspacePanelThreadState = {
    activeTab: drive("reports/a.md"), openTabs: ["overview", "drive", drive("reports/a.md"), drive("reports-old/b.md"), file("reports/a.md")],
    previewTab: drive("reports/a.md"), recentDocuments: [drive("reports/a.md"), drive("reports-old/b.md")], closedTabs: [{ tab: drive("reports/c.md"), at: 2 }],
  };

  test("a renamed folder takes the tabs of its files along, and only those", () => {
    const moved = moveDocumentsState(open, "drive", "reports", "archive/2026");
    expect(moved.openTabs).toEqual(["overview", "drive", "drive:archive/2026/a.md", "drive:reports-old/b.md", "file:reports/a.md"]);
    expect([moved.activeTab, moved.previewTab, moved.closedTabs?.[0]?.tab]).toEqual(["drive:archive/2026/a.md", "drive:archive/2026/a.md", "drive:archive/2026/c.md"]);
    expect(moveDocumentsState(open, "drive", "other", "x")).toBe(open);
  });

  test("a Drive that is refused leaves no name of it anywhere", () => {
    const gone = moveDocumentsState(open, "drive", "", null);
    expect(gone).toMatchObject({ openTabs: ["overview", "drive", "file:reports/a.md"], activeTab: "drive", previewTab: null, recentDocuments: [], closedTabs: [] });
  });
});

describe("a reload", () => {
  const reload = (state: WorkspacePanelThreadState) => sanitizePersistedWorkspacePanel(JSON.parse(JSON.stringify(partializeWorkspacePanelState({ t: state })))).t;

  test("keeps files, their order, which one is replaceable and what was recent, on any thread", () => {
    const back = reload(moveTabState(doc(doc(start, "a.ts", true), "b.ts"), "drive", "files"))!;
    expect(back).toMatchObject({ openTabs: ["overview", "drive", "files", "file:a.ts", "file:b.ts"], activeTab: "file:b.ts", previewTab: "file:b.ts", recentDocuments: ["file:b.ts", "file:a.ts"], isBot: false });
    expect(back.closedTabs).toBeUndefined();
  });

  test("leaves out the page behind + and pages of the browser", () => {
    const back = reload({ ...doc(start, "a.ts"), openTabs: ["overview", "new", "file:a.ts", "browser:t1"], activeTab: "browser:t1" })!;
    expect(back).toMatchObject({ openTabs: ["overview", "file:a.ts"], activeTab: "overview" });
  });
});
