import type { GitFileStatus, TargetFileEntry } from "@galaxia/core";

export interface FileTreeNode {
  /** Relative path from workspace root (e.g. `packages/views/thread/turn-view.tsx`). */
  path: string;
  /** Display name; compacted single-child directories join segments with `/`. */
  name: string;
  isDir: boolean;
  children?: FileTreeNode[];
  /** Git status on files (when dirty). */
  gitStatus?: GitFileStatus | string;
  /** True on directories containing at least one changed file. */
  hasChangedDescendants?: boolean;
  /** Total descendant file count for directories. */
  fileCount?: number;
}

export interface FlatTreeRow {
  node: FileTreeNode;
  depth: number;
  isExpanded: boolean;
  parentPath: string | null;
}

interface MutableDir {
  name: string;
  path: string;
  dirs: Map<string, MutableDir>;
  files: FileTreeNode[];
}

function compareNodes(a: FileTreeNode, b: FileTreeNode): number {
  if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
  return a.name.localeCompare(b.name, undefined, {
    sensitivity: "base",
    numeric: true,
  });
}

function finalizeDir(dir: MutableDir, compactSingleDirs: boolean): FileTreeNode {
  let cur = dir;
  let displayName = cur.name;

  if (compactSingleDirs) {
    while (cur.files.length === 0 && cur.dirs.size === 1) {
      const onlyChild = cur.dirs.values().next().value as MutableDir;
      displayName = `${displayName}/${onlyChild.name}`;
      cur = onlyChild;
    }
  }

  const children: FileTreeNode[] = [];
  let hasChanged = false;
  let fileCount = 0;

  for (const sub of cur.dirs.values()) {
    const built = finalizeDir(sub, compactSingleDirs);
    if (built.hasChangedDescendants) hasChanged = true;
    fileCount += built.fileCount ?? 0;
    children.push(built);
  }

  for (const file of cur.files) {
    if (file.gitStatus) hasChanged = true;
    fileCount += 1;
    children.push(file);
  }

  children.sort(compareNodes);

  return {
    path: cur.path,
    name: displayName,
    isDir: true,
    children,
    hasChangedDescendants: hasChanged || undefined,
    fileCount,
  };
}

/**
 * Convert a flat list of relative file entries into a sorted hierarchical tree,
 * optionally compacting single-child folder chains (e.g. `src/internal/api`).
 */
export function buildFileTree(
  entries: readonly TargetFileEntry[],
  gitStatusByPath?: ReadonlyMap<string, GitFileStatus | string>,
  options: { compactSingleDirs?: boolean } = {},
): FileTreeNode[] {
  const compactSingleDirs = options.compactSingleDirs ?? true;
  const root: MutableDir = {
    name: "",
    path: "",
    dirs: new Map(),
    files: [],
  };

  const seenFiles = new Set<string>();

  for (const entry of entries) {
    const cleanPath = entry.path
      .replace(/\\/g, "/")
      .replace(/^\.\/+/, "")
      .replace(/\/+$/, "");
    if (!cleanPath || seenFiles.has(cleanPath)) continue;
    seenFiles.add(cleanPath);

    const parts = cleanPath.split("/").filter(Boolean);
    if (parts.length === 0) continue;

    let current = root;
    for (let i = 0; i < parts.length - 1; i += 1) {
      const seg = parts[i]!;
      let child = current.dirs.get(seg);
      if (!child) {
        const nextPath = current.path ? `${current.path}/${seg}` : seg;
        child = { name: seg, path: nextPath, dirs: new Map(), files: [] };
        current.dirs.set(seg, child);
      }
      current = child;
    }

    const leafName = parts[parts.length - 1]!;
    if (entry.isDir) {
      if (!current.dirs.has(leafName)) {
        const nextPath = current.path
          ? `${current.path}/${leafName}`
          : leafName;
        current.dirs.set(leafName, {
          name: leafName,
          path: nextPath,
          dirs: new Map(),
          files: [],
        });
      }
    } else {
      current.files.push({
        path: cleanPath,
        name: leafName,
        isDir: false,
        gitStatus: gitStatusByPath?.get(cleanPath),
      });
    }
  }

  const topNodes: FileTreeNode[] = [];
  for (const dir of root.dirs.values()) {
    topNodes.push(finalizeDir(dir, compactSingleDirs));
  }
  for (const file of root.files) {
    topNodes.push(file);
  }
  topNodes.sort(compareNodes);
  return topNodes;
}

/**
 * Filter a tree by substring against each node's path or display name.
 * Returns pruned nodes plus every ancestor directory path that should open.
 */
export function filterFileTree(
  nodes: readonly FileTreeNode[],
  rawQuery: string,
): { nodes: FileTreeNode[]; expandedPaths: Set<string> } {
  const query = rawQuery.trim().toLowerCase();
  const expandedPaths = new Set<string>();
  if (!query) {
    return { nodes: [...nodes], expandedPaths };
  }

  const visit = (list: readonly FileTreeNode[]): FileTreeNode[] => {
    const matched: FileTreeNode[] = [];
    for (const node of list) {
      const selfMatches =
        node.path.toLowerCase().includes(query) ||
        node.name.toLowerCase().includes(query);

      if (node.isDir) {
        const childMatches = node.children ? visit(node.children) : [];
        if (childMatches.length > 0) {
          expandedPaths.add(node.path);
          matched.push({ ...node, children: childMatches });
        } else if (selfMatches) {
          matched.push(node);
        }
      } else if (selfMatches) {
        matched.push(node);
      }
    }
    return matched;
  };

  return { nodes: visit(nodes), expandedPaths };
}

/**
 * Flatten currently visible tree rows according to the set of expanded directories.
 */
export function flattenVisibleTree(
  nodes: readonly FileTreeNode[],
  expandedPaths: ReadonlySet<string>,
): FlatTreeRow[] {
  const rows: FlatTreeRow[] = [];

  const walk = (
    list: readonly FileTreeNode[],
    depth: number,
    parentPath: string | null,
  ) => {
    for (const node of list) {
      const isExpanded = node.isDir && expandedPaths.has(node.path);
      rows.push({ node, depth, isExpanded, parentPath });
      if (isExpanded && node.children && node.children.length > 0) {
        walk(node.children, depth + 1, node.path);
      }
    }
  };

  walk(nodes, 0, null);
  return rows;
}

/** Pick default expanded top-level directories for a clean initial tree view. */
export function pickInitialExpandedDirs(
  nodes: readonly FileTreeNode[],
  maxAutoExpand = 2,
): Set<string> {
  const expanded = new Set<string>();
  for (const node of nodes) {
    if (!node.isDir) continue;
    if (expanded.size < maxAutoExpand || node.hasChangedDescendants) {
      expanded.add(node.path);
    }
  }
  return expanded;
}
