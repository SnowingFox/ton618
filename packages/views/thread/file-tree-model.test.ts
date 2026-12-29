import { describe, expect, test } from "bun:test";
import type { TargetFileEntry } from "@ton618/core";
import {
  buildFileTree,
  flattenVisibleTree,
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
});
