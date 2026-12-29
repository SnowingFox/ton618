import { describe, expect, test } from "bun:test";
import type { DriveEntry } from "@ton618/core";
import { driveRows, foldersAbove, foldersToOpenFirst, listedRows, projectTree, rowWindow, searchRows, treeKeyMove, type FolderListing, type TreeItem } from "./tree-rows-model";
import { canMoveInto } from "./use-tree-drop";

const entry = (path: string) => ({ path, name: path.split("/").at(-1)!, isDir: false });
const drive = (path: string, kind: DriveEntry["kind"] = "file") => ({ id: path, path, name: path.split("/").at(-1)!, kind }) as DriveEntry;
const paths = (rows: readonly { type: string }[]) => rows.map((r) => (r.type === "item" ? (r as TreeItem).path : r.type));

describe("the project's tree", () => {
  const tree = projectTree(["b.ts", "a10.ts", "a2.ts", "src/x.ts", "docs/y.md"].map(entry), new Map([["src/x.ts", "modified"]]));

  test("folders first, names as people count, changes marked up to the top", () => {
    const rows = listedRows(tree, new Set(["src"]), 1);
    expect(paths(rows)).toEqual(["docs", "src", "src/x.ts", "a2.ts", "a10.ts", "b.ts"]);
    expect(rows.map((r) => [r.depth, Boolean(r.changedInside), r.status])).toEqual([[1, false, undefined], [1, true, undefined], [2, false, "modified"], [1, false, undefined], [1, false, undefined], [1, false, undefined]]);
  });

  test("opens the way to a few changes by itself, not to hundreds", () => {
    expect([...foldersToOpenFirst(["src/pay/a.ts", "b.ts"])]).toEqual(["src", "src/pay"]);
    expect(foldersToOpenFirst(Array.from({ length: 40 }, (_, i) => `d${i}/a.ts`)).size).toBe(0);
    expect(foldersAbove("a")).toEqual([]);
  });

  test("a search puts names before paths, and every word counts", () => {
    const files = ["src/index/other.ts", "lib/my-index.ts", "src/index.ts", "src/pay/index.test.ts"].map(entry);
    expect(paths(searchRows(files, "index", 0, () => ({})))).toEqual(["src/index.ts", "src/pay/index.test.ts", "lib/my-index.ts", "src/index/other.ts"]);
    expect(searchRows(files, "pay INDEX", 0, () => ({})).map((r) => r.detail)).toEqual(["src/pay"]);
    expect(searchRows(files, "nothing", 0, () => ({}))).toEqual([]);
  });

  test("5,000 files become rows in a moment", () => {
    const many = Array.from({ length: 5000 }, (_, i) => entry(`src/d${i % 100}/f${i}.ts`));
    const began = performance.now();
    const rows = listedRows(projectTree(many, new Map()), new Set(["src", ...Array.from({ length: 100 }, (_, i) => `src/d${i}`)]), 0);
    expect(rows).toHaveLength(5101);
    expect(performance.now() - began).toBeLessThan(400);
  });
});

describe("a Drive's tree, read folder by folder", () => {
  const rowsOf = (listings: [string, FolderListing][], expanded: string[], draftIn?: string, full = 1000) =>
    driveRows({ listings: new Map(listings), expanded: new Set(expanded), base: 0, full, describe: () => "", draftIn });

  test("shows what is loading, empty, failed or cut off in its folder", () => {
    const top = { entries: [drive("a.md"), drive("reports", "folder"), drive("empty", "folder"), drive("broken", "folder"), drive("owner", "folder")] };
    const rows = rowsOf([["", top], ["empty", { entries: [] }], ["broken", { error: new Error("no") }]], ["reports", "empty", "broken"]);
    expect(rows.map((r) => (r.type === "item" ? r.name : r.type === "note" ? (r.text ?? "loading") : r.type))).toEqual(["Owner uploads", "broken", "Couldn't load this folder", "empty", "Empty", "reports", "loading", "a.md"]);
    const cut = rowsOf([["", { entries: [drive("a.md"), drive("b.md")] }]], [], undefined, 2).at(-1)!;
    expect(cut.type === "note" && cut.text).toContain("Search finds the rest");
  });

  test("a new folder is named inside of the folder it goes into", () => {
    expect(paths(rowsOf([["", { entries: [drive("reports", "folder")] }], ["reports", { entries: [] }]], ["reports"], "reports"))).toEqual(["reports", "draft"]);
  });

  test("nothing moves to where it is, or into itself", () => {
    expect([canMoveInto("a/b.md", "a"), canMoveInto("a", "a"), canMoveInto("a", "a/c"), canMoveInto("a", ""), canMoveInto("a", "ab"), canMoveInto("a/b.md", "")]).toEqual([false, false, false, false, true, true]);
  });
});

describe("moving in the tree", () => {
  const rows = driveRows({ listings: new Map([["", { entries: [drive("d", "folder"), drive("e", "folder"), drive("z.md")] }], ["d", { entries: [drive("d/x.md")] }], ["e", { entries: [] }]]), expanded: new Set(["d", "e"]), base: 0, full: 99, describe: () => "" });

  test("arrows skip lines that are no files, open and close folders, and lead to the parent", () => {
    expect(paths(rows)).toEqual(["d", "d/x.md", "e", "note", "z.md"]);
    expect([treeKeyMove(rows, 2, "ArrowDown"), treeKeyMove(rows, 4, "ArrowUp"), treeKeyMove(rows, 0, "ArrowUp"), treeKeyMove(rows, 1, "End"), treeKeyMove(rows, 4, "Home")]).toEqual([{ focus: 4 }, { focus: 2 }, {}, { focus: 4 }, { focus: 0 }]);
    expect([treeKeyMove(rows, 0, "ArrowRight"), treeKeyMove(rows, 2, "ArrowRight"), treeKeyMove(rows, 0, "ArrowLeft"), treeKeyMove(rows, 1, "ArrowLeft"), treeKeyMove(rows, 1, "x")]).toEqual([{ focus: 1 }, {}, { toggle: "d" }, { focus: 0 }, null]);
  });

  test("only the rows in view are drawn, with some beyond", () => {
    expect(rowWindow({ count: 5000, rowHeight: 28, top: 28_000, height: 840, beyond: 10 })).toEqual([990, 1040]);
    expect(rowWindow({ count: 5, rowHeight: 28, top: -300, height: 840 })).toEqual([0, 5]);
    expect(rowWindow({ count: 5, rowHeight: 28, top: 9000, height: 840 })).toEqual([5, 5]);
  });
});
