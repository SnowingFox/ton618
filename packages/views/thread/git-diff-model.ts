import type {
  DiffFileSummary,
  GitFileChange,
  GitFileStatus,
} from "@ton618/core";
import type { DiffLine } from "@ton618/ui";
import { countPairedModifiedLines } from "./thread-metrics";

export type ChangeScope = "all" | "unstaged" | "staged";

export interface SplitRow {
  left?: DiffLine;
  leftIndex?: number;
  right?: DiffLine;
  rightIndex?: number;
  hunk?: string;
}

export interface ReviewFileItem {
  path: string;
  oldPath?: string;
  status: GitFileStatus | string;
  staged: boolean;
  additions: number;
  deletions: number;
  modified: number;
  patch: string;
}

export function fileStatusBadge(status: GitFileStatus | string): {
  letter: string;
  label: string;
  className: string;
} {
  switch (status) {
    case "added":
      return {
        letter: "A",
        label: "Added",
        className: "border-diff-add/25 bg-diff-add-wash text-diff-add",
      };
    case "deleted":
      return {
        letter: "D",
        label: "Deleted",
        className: "border-diff-del/25 bg-diff-del-wash text-diff-del",
      };
    case "renamed":
      return {
        letter: "R",
        label: "Renamed",
        className: "border-primary/25 bg-primary-soft text-primary-ink",
      };
    case "untracked":
      return {
        letter: "?",
        label: "Untracked",
        className: "border-border-2 bg-secondary text-muted-foreground-1",
      };
    case "conflicted":
      return {
        letter: "!",
        label: "Conflicted",
        className: "border-destructive/30 bg-destructive-soft text-destructive",
      };
    case "modified":
    default:
      return {
        letter: "M",
        label: "Modified",
        className: "border-warning-fg/25 bg-warning-subtle text-warning-fg",
      };
  }
}

export function splitFilePath(fullPath: string): { dir: string; name: string } {
  // A new folder is listed as "dev/": that is its name.
  const idx = fullPath.lastIndexOf("/", fullPath.length - 2);
  if (idx === -1) return { dir: "", name: fullPath };
  return { dir: fullPath.slice(0, idx + 1), name: fullPath.slice(idx + 1) };
}

export function toSplitRows(lines: readonly DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const cur = lines[i];
    if (!cur) break;
    if (cur.type === "hunk") {
      rows.push({ hunk: cur.content });
      i += 1;
      continue;
    }
    if (cur.type === "context") {
      rows.push({ left: cur, leftIndex: i, right: cur, rightIndex: i });
      i += 1;
      continue;
    }
    const dels: { line: DiffLine; index: number }[] = [];
    const adds: { line: DiffLine; index: number }[] = [];
    while (i < lines.length && lines[i]?.type === "del") {
      dels.push({ line: lines[i]!, index: i });
      i += 1;
    }
    while (i < lines.length && lines[i]?.type === "add") {
      adds.push({ line: lines[i]!, index: i });
      i += 1;
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let j = 0; j < maxLen; j++) {
      rows.push({
        left: dels[j]?.line,
        leftIndex: dels[j]?.index,
        right: adds[j]?.line,
        rightIndex: adds[j]?.index,
      });
    }
  }
  return rows;
}

export function buildReviewFiles(
  files: readonly GitFileChange[],
  diffs: readonly DiffFileSummary[],
): ReviewFileItem[] {
  const diffByPath = new Map(diffs.map((d) => [d.path, d]));
  const seen = new Set<string>();
  const out: ReviewFileItem[] = [];

  for (const file of files) {
    seen.add(file.path);
    const diff = diffByPath.get(file.path);
    const patch = diff?.patch ?? "";
    out.push({
      path: file.path,
      oldPath: file.oldPath ?? diff?.oldPath,
      status: file.status,
      staged: Boolean(file.staged),
      additions: diff?.additions ?? file.additions ?? 0,
      deletions: diff?.deletions ?? file.deletions ?? 0,
      modified: countPairedModifiedLines(patch),
      patch,
    });
  }

  for (const diff of diffs) {
    if (seen.has(diff.path)) continue;
    out.push({
      path: diff.path,
      oldPath: diff.oldPath,
      status: diff.status,
      staged: false,
      additions: diff.additions ?? 0,
      deletions: diff.deletions ?? 0,
      modified: countPairedModifiedLines(diff.patch),
      patch: diff.patch ?? "",
    });
  }

  return out;
}
