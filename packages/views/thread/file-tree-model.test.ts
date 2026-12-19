import { describe, expect, test } from "bun:test";
import type { TargetFileEntry } from "@galaxia/core";
import {
  buildFileTree,
  filterFileTree,
  flattenVisibleTree,
  pickInitialExpandedDirs,
} from "./file-tree-model";

function entry(path: string, isDir = false): TargetFileEntry {
  const name = path.split("/").pop() ?? path;
  return { path, name, isDir };
}

describe("file-tree-model", () => {
  test("builds sorted hierarchy, compacts single-child directories, and propagates git status", () => {
    const entries: TargetFileEntry[] = [
      entry("README.md"),
      entry("package.json"),
      entry("src/app/views/Home.tsx"),
      entry("src/app/views/Settings.tsx"),
      entry("server/main.go"),
    ];
    const gitStatus = new Map<string, string>([
      ["src/app/views/Home.tsx", "modified"],
      ["README.md", "added"],
    ]);

    const tree = buildFileTree(entries, gitStatus);

    // Directories first, sorted alphabetically, then files alphabetically
    expect(tree.map((n) => n.name)).toEqual([
      "server",
      "src/app/views",
      "package.json",
      "README.md",
    ]);

    const viewsDir = tree[1]!;
    expect(viewsDir.isDir).toBe(true);
    expect(viewsDir.path).toBe("src/app/views");
    expect(viewsDir.hasChangedDescendants).toBe(true);
    expect(viewsDir.fileCount).toBe(2);
    expect(viewsDir.children?.map((c) => c.name)).toEqual([
      "Home.tsx",
      "Settings.tsx",
    ]);
    expect(viewsDir.children?.[0]?.gitStatus).toBe("modified");
    expect(tree[3]?.gitStatus).toBe("added");
  });

  test("filters tree by query and auto-expands matching ancestor directories", () => {
    const tree = buildFileTree([
      entry("apps/web/src/App.tsx"),
      entry("apps/cli/src/cli.ts"),
      entry("README.md"),
    ]);

    const filtered = filterFileTree(tree, "cli.ts");
    expect(filtered.nodes).toHaveLength(1);
    expect(filtered.nodes[0]?.path).toBe("apps");
    expect(filtered.expandedPaths.has("apps")).toBe(true);
    expect(filtered.expandedPaths.has("apps/cli/src")).toBe(true);

    const flat = flattenVisibleTree(filtered.nodes, filtered.expandedPaths);
    expect(flat.map((r) => `${r.depth}:${r.node.name}`)).toEqual([
      "0:apps",
      "1:cli/src",
      "2:cli.ts",
    ]);
  });

  test("flattens visible rows respecting expanded directory set", () => {
    const tree = buildFileTree([
      entry("a/one.ts"),
      entry("b/two.ts"),
      entry("root.ts"),
    ]);

    const collapsed = flattenVisibleTree(tree, new Set());
    expect(collapsed.map((r) => r.node.path)).toEqual(["a", "b", "root.ts"]);

    const openA = flattenVisibleTree(tree, new Set(["a"]));
    expect(openA.map((r) => `${r.depth}:${r.node.path}`)).toEqual([
      "0:a",
      "1:a/one.ts",
      "0:b",
      "0:root.ts",
    ]);
  });

  test("auto-expands first folders and folders with changed files", () => {
    const tree = buildFileTree(
      [entry("a/1.ts"), entry("b/2.ts"), entry("c/3.ts"), entry("d/4.ts")],
      new Map([["d/4.ts", "modified"]]),
    );
    const expanded = pickInitialExpandedDirs(tree, 2);
    expect(expanded.has("a")).toBe(true);
    expect(expanded.has("b")).toBe(true);
    expect(expanded.has("c")).toBe(false);
    expect(expanded.has("d")).toBe(true);
  });
});
