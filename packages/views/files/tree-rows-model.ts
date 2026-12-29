import type { DriveEntry, TargetFileEntry } from "@ton618/core";
import { OWNER_UPLOADS_DIR, driveEntryDisplayName } from "../drive/drive-model";
import { buildFileTree, flattenVisibleTree, type FileTreeNode } from "../thread/file-tree-model";

/** A file or a folder as a row of the tree. */
export interface TreeItem {
  type: "item";
  path: string;
  name: string;
  isDir: boolean;
  depth: number;
  parent: string | null;
  expanded: boolean;
  /** Git status of a changed file. */
  status?: string;
  /** Something in this folder changed. */
  changedInside?: boolean;
  /** Muted text behind the name: the folder of a search result. */
  detail?: string;
  /** Muted text at the end of the row. */
  meta?: string;
  entry?: DriveEntry;
}

/** A line of the tree that is no file: still loading, empty, failed, or more than fits. */
export interface TreeNote {
  type: "note";
  key: string;
  depth: number;
  text?: string;
  retry?: () => void;
}

/** Where the name of a new folder is typed. */
export interface TreeDraft {
  type: "draft";
  parent: string;
  depth: number;
}

export type TreeRow = TreeItem | TreeNote | TreeDraft;

export function treeRowKey(row: TreeRow): string {
  return row.type === "item" ? `i:${row.path}` : row.type === "note" ? `n:${row.key}` : "draft";
}

export function parentOf(path: string): string {
  const slash = path.lastIndexOf("/");
  return slash === -1 ? "" : path.slice(0, slash);
}

/** Every folder above `path`, the outermost first. */
export function foldersAbove(path: string): string[] {
  const parts = path.split("/").slice(0, -1);
  return parts.map((_, i) => parts.slice(0, i + 1).join("/"));
}

/** Changes in more files than this open no folders by themselves: the tree would start as one long list. */
const MAX_FILES_TO_OPEN_FOR = 12;

/** The folders that lead to changed files, so that they are in sight when the tree opens first. */
export function foldersToOpenFirst(changed: Iterable<string>): Set<string> {
  const paths = [...changed];
  return new Set(paths.length > MAX_FILES_TO_OPEN_FOR ? [] : paths.flatMap(foldersAbove));
}

export function projectTree(entries: readonly TargetFileEntry[], git: ReadonlyMap<string, string>): FileTreeNode[] {
  return buildFileTree(entries, git, { compactSingleDirs: false });
}

/** The rows of a listing that came as a whole. */
export function listedRows(tree: readonly FileTreeNode[], expanded: ReadonlySet<string>, base: number): TreeItem[] {
  return flattenVisibleTree(tree, expanded).map(({ node, depth, isExpanded, parentPath }) => ({
    type: "item", path: node.path, name: node.name, isDir: node.isDir, depth: depth + base, parent: parentPath, expanded: isExpanded,
    status: node.gitStatus, changedInside: node.hasChangedDescendants,
  }));
}

/** What one folder of a Drive answered so far. */
export interface FolderListing {
  entries?: readonly DriveEntry[];
  error?: Error | null;
  retry?: () => void;
}

const byName = (a: DriveEntry, b: DriveEntry) =>
  Number(b.path === OWNER_UPLOADS_DIR) - Number(a.path === OWNER_UPLOADS_DIR) || Number(b.kind === "folder") - Number(a.kind === "folder") || a.name.localeCompare(b.name, undefined, { sensitivity: "base", numeric: true });

/** The rows of a Drive, which is read folder by folder. A listing that is full says so. */
export function driveRows({ listings, expanded, base, full, describe, draftIn }: {
  listings: ReadonlyMap<string, FolderListing>;
  expanded: ReadonlySet<string>;
  base: number;
  /** Most entries the server sends for one folder. */
  full: number;
  describe: (entry: DriveEntry) => string;
  /** The folder that gets a new one. */
  draftIn?: string | null;
}): TreeRow[] {
  const rows: TreeRow[] = [];
  const walk = (folder: string, depth: number) => {
    if (draftIn === folder) rows.push({ type: "draft", parent: folder, depth });
    const listing = listings.get(folder);
    const entries = listing?.entries;
    if (!entries) {
      const failed = listing?.error;
      rows.push({ type: "note", key: folder, depth, ...(failed ? { text: "Couldn't load this folder", retry: listing?.retry } : {}) });
      return;
    }
    if (entries.length === 0 && draftIn !== folder) rows.push({ type: "note", key: folder, depth, text: folder ? "Empty" : "No files yet" });
    for (const entry of [...entries].sort(byName)) {
      const isDir = entry.kind === "folder";
      const open = isDir && expanded.has(entry.path);
      rows.push({ type: "item", path: entry.path, name: driveEntryDisplayName(entry), isDir, depth, parent: folder || null, expanded: open, meta: describe(entry), entry });
      if (open) walk(entry.path, depth + 1);
    }
    if (entries.length >= full) rows.push({ type: "note", key: `${folder}/…`, depth, text: `First ${full.toLocaleString("en-US")} shown. Search finds the rest.` });
  };
  walk("", base);
  return rows;
}

/** 0 for a name that begins with the words, then a name with them, then a path with them; -1 for no match. */
function matchRank(path: string, terms: readonly string[]): number {
  const lower = path.toLowerCase();
  if (!terms.every((t) => lower.includes(t))) return -1;
  const name = lower.slice(lower.lastIndexOf("/") + 1);
  return name.startsWith(terms[0]!) ? 0 : terms.every((t) => name.includes(t)) ? 1 : 2;
}

export function searchTerms(query: string): string[] {
  return query.toLowerCase().split(/\s+/).filter(Boolean);
}

/** Search results: the best names first, each with the folder it is in. */
export function searchRows<T extends { path: string }>(items: readonly T[], query: string, base: number, toItem: (item: T) => Partial<TreeItem>): TreeItem[] {
  const terms = searchTerms(query);
  if (terms.length === 0) return [];
  const hits: { item: T; rank: number }[] = [];
  for (const item of items) {
    const rank = matchRank(item.path, terms);
    if (rank !== -1) hits.push({ item, rank });
  }
  hits.sort((a, b) => a.rank - b.rank || a.item.path.length - b.item.path.length || a.item.path.localeCompare(b.item.path));
  return hits.map(({ item }) => ({
    type: "item", path: item.path, name: item.path.slice(item.path.lastIndexOf("/") + 1), isDir: false, depth: base, parent: parentOf(item.path) || null, expanded: false,
    detail: parentOf(item.path), ...toItem(item),
  }));
}

/** The rows to draw for a scroll position, with some beyond both edges. */
export function rowWindow({ count, rowHeight, top, height, beyond = 12 }: { count: number; rowHeight: number; top: number; height: number; beyond?: number }): [number, number] {
  const from = Math.max(0, Math.floor(top / rowHeight) - beyond);
  return [Math.min(from, count), Math.max(0, Math.min(count, Math.ceil((top + height) / rowHeight) + beyond))];
}

/** Where a key leads from row `index`: another row, a folder to open or close, or nothing. */
export function treeKeyMove(rows: readonly TreeRow[], index: number, key: string): { focus?: number; toggle?: string } | null {
  const row = rows[index];
  if (row?.type !== "item") return null;
  const next = (from: number, step: 1 | -1) => {
    for (let i = from; i >= 0 && i < rows.length; i += step) if (rows[i]!.type === "item") return { focus: i };
    return {};
  };
  switch (key) {
    case "ArrowDown": return next(index + 1, 1);
    case "ArrowUp": return next(index - 1, -1);
    case "Home": return next(0, 1);
    case "End": return next(rows.length - 1, -1);
    case "ArrowRight":
      if (!row.isDir) return {};
      if (!row.expanded) return { toggle: row.path };
      return rows[index + 1]?.type === "item" && (rows[index + 1] as TreeItem).parent === row.path ? { focus: index + 1 } : {};
    case "ArrowLeft": {
      if (row.expanded) return { toggle: row.path };
      const parent = rows.findIndex((r) => r.type === "item" && r.path === row.parent);
      return parent === -1 ? {} : { focus: parent };
    }
    default: return null;
  }
}
