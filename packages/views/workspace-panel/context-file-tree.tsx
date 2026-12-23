import * as React from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import type { TargetFileEntry } from "@ton618/core";
import { FileTypeIcon, FolderTypeIcon, Pressable, Skeleton, cn } from "@ton618/ui";
import { buildFileTree, flattenVisibleTree, pickInitialExpandedDirs } from "../thread/file-tree-model";
import { gitStatusMeta } from "../thread/workspace-files-availability";
import { FileName } from "../common/file-name";

export function ContextFileTree({
  title,
  icon,
  entries,
  loading,
  notice,
  onOpen,
  git,
  query,
  actions,
  capped,
}: {
  title: string;
  icon: React.ReactNode;
  entries: readonly TargetFileEntry[];
  loading: boolean;
  notice?: React.ReactNode;
  onOpen: (path: string) => void;
  git?: ReadonlyMap<string, string>;
  query: string;
  actions?: React.ReactNode;
  capped?: boolean;
}) {
  const [collapsed, setCollapsed] = React.useState(false);
  const [expanded, setExpanded] = React.useState<Set<string> | null>(null);
  const [foldedMatches, setFoldedMatches] = React.useState(new Set<string>());
  const [focused, setFocused] = React.useState<string>();
  const rowsRef = React.useRef<HTMLDivElement>(null);
  const tree = React.useMemo(() => buildFileTree(entries, git, { compactSingleDirs: false }), [entries, git]);
  const active = React.useMemo(() => {
    if (!query) return expanded ?? pickInitialExpandedDirs(tree);
    const matches = new Set<string>();
    for (const { path } of entries) {
      for (let i = path.indexOf("/"); i >= 0; i = path.indexOf("/", i + 1)) {
        const parent = path.slice(0, i);
        if (!foldedMatches.has(parent)) matches.add(parent);
      }
    }
    return matches;
  }, [tree, expanded, query, entries, foldedMatches]);
  const rows = React.useMemo(() => flattenVisibleTree(tree, active), [tree, active]);
  React.useEffect(() => {
    setFoldedMatches(new Set());
    if (query) setCollapsed(false);
  }, [query]);
  const toggle = (path: string) => {
    const next = new Set(query ? foldedMatches : active);
    if (next.has(path)) next.delete(path);
    else next.add(path);
    if (query) setFoldedMatches(next);
    else setExpanded(next);
  };
  const focus = (idx: number) => (rowsRef.current?.children.item(idx) as HTMLElement | null)?.focus();
  const tabbable = rows.some((row) => row.node.path === focused) ? focused : rows[0]?.node.path;
  const count = entries.filter((e) => !e.isDir).length;
  return (
    <section className="min-w-0" data-slot="file-root">
      <div className="flex h-7 items-center gap-1 max-sm:h-9">
        <Pressable
          aria-expanded={!collapsed}
          onClick={() => setCollapsed(!collapsed)}
          className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md px-1.5 text-left text-[13px] hover:bg-row-hover focus-visible:ring-1 focus-visible:ring-ring"
        >
          {collapsed ? (
            <ChevronRight className="size-3 shrink-0 text-muted-foreground-2" />
          ) : (
            <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
          )}
          {icon}
          <span className="min-w-0 flex-1 truncate">{title}</span>
          {loading ? (
            <Skeleton className="h-3 w-5" />
          ) : (
            !notice && (
              <span className="min-w-6 text-right text-micro text-muted-foreground-2 tabular-nums">
                {count}
                {capped && "+"}
              </span>
            )
          )}
        </Pressable>
        {actions}
      </div>
      {!collapsed &&
        (notice ||
          (loading ? (
            <div className="ml-10 flex flex-col gap-3 py-1.5">
              <Skeleton className="h-3 w-2/3" />
              <Skeleton className="h-3 w-1/2" />
            </div>
          ) : !rows.length ? (
            <p className="py-1 pl-10 text-caption text-muted-foreground-2">
              {query ? "No matches" : "No files yet"}
            </p>
          ) : (
            <div ref={rowsRef} role="tree" aria-label={title}>
              {rows.map(({ node, depth, isExpanded, parentPath }, index) => {
                const status = gitStatusMeta(node.gitStatus);
                const indent = Math.min(depth + 1, 8) * 14;
                return (
                  <Pressable
                    key={node.path}
                    role="treeitem"
                    aria-level={depth + 1}
                    aria-label={node.name}
                    tabIndex={node.path === tabbable ? 0 : -1}
                    onFocus={() => setFocused(node.path)}
                    aria-expanded={node.isDir ? isExpanded : undefined}
                    title={node.path}
                    onClick={() => (node.isDir ? toggle(node.path) : onOpen(node.path))}
                    onKeyDown={(e) => {
                      switch (e.key) {
                        case "ArrowDown":
                          focus(index + 1);
                          break;
                        case "ArrowUp":
                          focus(index - 1);
                          break;
                        case "Home":
                          focus(0);
                          break;
                        case "End":
                          focus(rows.length - 1);
                          break;
                        case "ArrowRight":
                          if (node.isDir && !isExpanded) toggle(node.path);
                          else if (isExpanded && rows[index + 1]?.parentPath === node.path) focus(index + 1);
                          break;
                        case "ArrowLeft":
                          if (isExpanded) toggle(node.path);
                          else if (parentPath) focus(rows.findIndex((r) => r.node.path === parentPath));
                          break;
                        default:
                          return;
                      }
                      e.preventDefault();
                    }}
                    className={cn(
                      "flex h-6 w-full min-w-0 items-center gap-1.5 rounded-md pr-2 pl-3 text-left text-[12.5px] hover:bg-row-hover focus-visible:bg-row-active focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring max-sm:h-8",
                      node.isDir && "text-muted-foreground-1",
                    )}
                  >
                    <span
                      aria-hidden="true"
                      className="h-full shrink-0"
                      style={{
                        width: indent,
                        background:
                          "repeating-linear-gradient(to right, var(--border-1) 0 1px, transparent 1px 14px)",
                      }}
                    />
                    {node.isDir ? (
                      <FolderTypeIcon open={isExpanded} className="size-3.5 shrink-0" />
                    ) : (
                      <FileTypeIcon name={node.name} className="size-3.5 shrink-0" />
                    )}
                    <FileName name={node.name} />
                    {status && (
                      <span title={status.label} className={cn("ml-auto text-micro", status.textClass)}>
                        {status.letter}
                      </span>
                    )}
                  </Pressable>
                );
              })}
            </div>
          )))}
    </section>
  );
}
