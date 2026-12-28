import * as React from "react";
import { ChevronDown, ChevronRight, File, FileCode2, FileImage, FileText, Folder, FolderOpen } from "lucide-react";
import type { TargetFileEntry } from "@ton618/core";
import { Pressable, Skeleton, cn, fileTypeForName } from "@ton618/ui";
import { buildFileTree, flattenVisibleTree, pickInitialExpandedDirs } from "../thread/file-tree-model";
import { gitStatusMeta } from "../thread/workspace-files-availability";
import { FileName } from "../common/file-name";

const IMAGE_FILE_TYPES = new Set(["image", "svg"]);
const TEXT_FILE_TYPES = new Set(["markdown", "readme", "text", "pdf", "license", "log", "table"]);
const CODE_FILE_TYPES = new Set([
  "typescript", "tsx", "javascript", "jsx", "json", "go", "python", "rust", "css", "sass",
  "html", "yaml", "toml", "shell", "docker", "makefile", "database", "config", "c", "cpp",
  "header", "java", "kotlin", "ruby", "swift", "php", "vue", "svelte", "graphql", "xml",
  "diff", "git", "env",
]);

function TreeFileIcon({ name }: { name: string }) {
  const type = fileTypeForName(name);
  const cls = "size-3.5 shrink-0 text-muted-foreground-2";
  if (IMAGE_FILE_TYPES.has(type)) return <FileImage strokeWidth={1.75} className={cls} aria-hidden="true" />;
  if (TEXT_FILE_TYPES.has(type)) return <FileText strokeWidth={1.75} className={cls} aria-hidden="true" />;
  if (CODE_FILE_TYPES.has(type)) return <FileCode2 strokeWidth={1.75} className={cls} aria-hidden="true" />;
  return <File strokeWidth={1.75} className={cls} aria-hidden="true" />;
}

const TREE_SKELETON_ROWS = [
  { indent: 0, width: "38%" },
  { indent: 14, width: "54%" },
  { indent: 28, width: "32%" },
  { indent: 28, width: "46%" },
  { indent: 14, width: "28%" },
  { indent: 0, width: "44%" },
] as const;

export function ContextFileTree({
  title,
  icon,
  trailing,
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
  trailing?: React.ReactNode;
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
      <div className="flex h-[34px] items-center gap-1 max-sm:h-9">
        <Pressable
          aria-expanded={!collapsed}
          onClick={() => setCollapsed(!collapsed)}
          className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[13px] font-normal text-foreground transition-colors duration-100 hover:bg-row-hover focus-visible:ring-1 focus-visible:ring-ring"
        >
          {collapsed ? (
            <ChevronRight strokeWidth={1.75} className="size-3 shrink-0 text-muted-foreground-3" />
          ) : (
            <ChevronDown strokeWidth={1.75} className="size-3 shrink-0 text-muted-foreground-3" />
          )}
          {icon}
          <span className="min-w-0 flex-1 truncate">{title}</span>
          {trailing}
          {!trailing &&
            (loading ? (
              <Skeleton className="h-3 w-5 rounded-full" />
            ) : (
              !notice && count > 0 && (
                <span className="min-w-5 text-right text-[11.5px] font-normal text-muted-foreground-3 tabular-nums">
                  {count}
                  {capped && "+"}
                </span>
              )
            ))}
        </Pressable>
        {actions}
      </div>
      {!collapsed &&
        (notice ||
          (loading ? (
            <div data-slot="file-tree-skeleton" aria-hidden="true" className="ml-[25px] flex flex-col gap-1.5 border-l border-border-1 py-1.5 pl-3">
              {TREE_SKELETON_ROWS.map((row, i) => (
                <div key={i} className="flex h-6 items-center gap-2" style={{ paddingLeft: row.indent }}>
                  <Skeleton className="size-3.5 shrink-0 rounded-full" />
                  <Skeleton className="h-3 rounded-full" style={{ width: row.width }} />
                </div>
              ))}
            </div>
          ) : !rows.length ? (
            <div className="ml-[25px] border-l border-border-1 py-1 pl-3 text-[12.5px] text-muted-foreground-3">
              {query ? "No matches" : "No files yet"}
            </div>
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
                      "flex h-7 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md pr-2 pl-3 text-left text-[12.5px] font-normal transition-colors hover:bg-row-hover focus-visible:bg-row-active focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring max-sm:h-8",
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
                      isExpanded ? (
                        <FolderOpen strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                      ) : (
                        <Folder strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                      )
                    ) : (
                      <TreeFileIcon name={node.name} />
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
