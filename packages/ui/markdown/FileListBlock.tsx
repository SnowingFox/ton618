"use client"

import * as React from "react"
import {
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  FileText,
  Folder,
  FolderOpen,
} from "lucide-react"

import { copyText } from "../lib/clipboard"
import { cn } from "../lib/utils"
import { CodeBlock } from "./CodeBlock"
import { buildFileTree, parseFileList, type FileTreeNode } from "./file-list-parser"

export interface FileListBlockProps {
  /** Raw JSON or plain-text / ASCII tree specification. */
  code: string
  /** `false` while the fence is still streaming. */
  complete?: boolean
  /** Invoked ONLY on explicit user click of Open / Browse — never auto-opened. */
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void
  className?: string
}

type FileListView = "list" | "code"

const segmentedButtonClass =
  "inline-flex h-5 cursor-pointer items-center justify-center rounded-[5px] px-1.5 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40"

const iconButtonClass =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"

function collectDefaultExpanded(nodes: readonly FileTreeNode[], out: Set<string>): void {
  for (const node of nodes) {
    if (node.kind === "dir" && node.children.length > 0) {
      // Default expanded up to depth 2 (depths 0, 1, 2 open; deeper folders start collapsed).
      if (node.depth <= 2) {
        out.add(node.path)
      }
      collectDefaultExpanded(node.children, out)
    }
  }
}

function resolveWithRoot(path: string, root?: string): string {
  if (!root || root === "." || root === "./") return path
  if (path.startsWith("/") || path.startsWith("~/")) return path
  const cleanRoot = root.replace(/\/+$/, "")
  if (path === cleanRoot || path.startsWith(`${cleanRoot}/`)) return path
  return `${cleanRoot}/${path}`
}

function statusBadgeClass(status: string): string {
  const s = status.trim().toLowerCase()
  if (s === "a" || s === "add" || s === "added" || s === "new") {
    return "bg-diff-add-wash text-diff-add border-diff-add/30"
  }
  if (s === "d" || s === "del" || s === "deleted" || s === "removed") {
    return "bg-diff-del-wash text-diff-del border-diff-del/30"
  }
  return "bg-secondary text-muted-foreground-1 border-border-1"
}

function FileTreeRows({
  nodes,
  root,
  expanded,
  onToggle,
  onOpenFile,
}: {
  nodes: readonly FileTreeNode[]
  root?: string
  expanded: ReadonlySet<string>
  onToggle: (path: string) => void
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void
}): React.JSX.Element {
  return (
    <>
      {nodes.map((node) => {
        const isDir = node.kind === "dir"
        const hasChildren = isDir && node.children.length > 0
        const isExpanded = hasChildren && expanded.has(node.path)
        const targetPath = resolveWithRoot(node.path, root)

        return (
          <React.Fragment key={`${node.kind}:${node.path}`}>
            <div
              role="treeitem"
              aria-expanded={hasChildren ? isExpanded : undefined}
              className="group/row flex min-h-8 items-center gap-1.5 border-b-[0.5px] border-border-1/70 pr-2.5 text-caption transition-colors last:border-b-0 hover:bg-row-hover"
              style={{ paddingLeft: `${node.depth * 16 + 10}px` }}
            >
              {hasChildren ? (
                <button
                  type="button"
                  onClick={() => onToggle(node.path)}
                  aria-label={isExpanded ? `Collapse ${node.name}` : `Expand ${node.name}`}
                  className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  {isExpanded ? (
                    <ChevronDown className="size-3.5" />
                  ) : (
                    <ChevronRight className="size-3.5" />
                  )}
                </button>
              ) : (
                <span className="inline-block size-5 shrink-0" aria-hidden="true" />
              )}

              {isDir ? (
                isExpanded ? (
                  <FolderOpen className="size-3.5 shrink-0 text-muted-foreground-2" />
                ) : (
                  <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                )
              ) : (
                <FileText className="size-3.5 shrink-0 text-muted-foreground-2" />
              )}

              <div
                onClick={hasChildren ? () => onToggle(node.path) : undefined}
                className={cn(
                  "flex min-w-0 flex-1 items-baseline gap-2 py-1",
                  hasChildren && "cursor-pointer"
                )}
              >
                <span
                  className={cn(
                    "shrink-0 font-mono text-[12.5px] text-foreground",
                    isDir && "font-medium"
                  )}
                  title={targetPath}
                >
                  {node.name}
                  {isDir ? "/" : ""}
                </span>

                {node.status && (
                  <span
                    className={cn(
                      "inline-flex shrink-0 items-center rounded border-[0.5px] px-1 py-px font-mono text-[10px] leading-tight font-medium",
                      statusBadgeClass(node.status)
                    )}
                  >
                    {node.status}
                  </span>
                )}

                {node.lines && (
                  <span className="shrink-0 font-mono text-micro text-muted-foreground-3 tabular-nums">
                    {node.lines}
                  </span>
                )}

                {node.description && (
                  <span
                    className="min-w-0 truncate text-micro text-muted-foreground-2"
                    title={node.description}
                  >
                    {node.description}
                  </span>
                )}
              </div>

              <button
                type="button"
                disabled={!onOpenFile}
                onClick={(event) => {
                  event.stopPropagation()
                  onOpenFile?.(targetPath, { isDir })
                }}
                aria-label={`${isDir ? "Browse" : "Open"} ${targetPath}`}
                className="ml-2 inline-flex h-5 shrink-0 cursor-pointer items-center rounded-[5px] border-[0.5px] border-border-1 bg-card px-2 text-micro font-medium text-muted-foreground-1 outline-none transition-[background-color,color,border-color] hover:border-border-2 hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-40 disabled:hover:bg-card disabled:hover:text-muted-foreground-1"
              >
                {isDir ? "Browse" : "Open"}
              </button>
            </div>

            {isExpanded && (
              <FileTreeRows
                nodes={node.children}
                root={root}
                expanded={expanded}
                onToggle={onToggle}
                onOpenFile={onOpenFile}
              />
            )}
          </React.Fragment>
        )
      })}
    </>
  )
}

/**
 * Renders a ```files or ```tree fence as an interactive hierarchical file/folder card
 * with collapsible folders, descriptions/status badges, `List | Code` toggle, copy paths,
 * and explicit `Open` / `Browse` buttons (never auto-opens).
 */
export function FileListBlock({
  code,
  complete = true,
  onOpenFile,
  className,
}: FileListBlockProps): React.JSX.Element {
  const [view, setView] = React.useState<FileListView>("list")
  const [copied, setCopied] = React.useState(false)

  const spec = React.useMemo(() => {
    if (!complete || !code.trim()) return null
    return parseFileList(code)
  }, [code, complete])

  const tree = React.useMemo(() => {
    if (!spec) return []
    return buildFileTree(spec.items)
  }, [spec])

  const [expanded, setExpanded] = React.useState<Set<string>>(() => {
    const next = new Set<string>()
    collectDefaultExpanded(tree, next)
    return next
  })

  React.useEffect(() => {
    const next = new Set<string>()
    collectDefaultExpanded(tree, next)
    setExpanded(next)
  }, [tree])

  const handleToggle = React.useCallback((path: string) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }, [])

  const handleCopyPaths = React.useCallback(async () => {
    if (!spec) return
    const text = spec.items
      .map((item) => {
        const resolved = resolveWithRoot(item.path, spec.root)
        return item.kind === "dir" ? `${resolved}/` : resolved
      })
      .join("\n")
    if (await copyText(text)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [spec])

  if (!complete || !code.trim() || !spec) {
    return <CodeBlock code={code} language="text" mode="full" className={className} />
  }

  const fileCount = spec.items.filter((i) => i.kind === "file").length
  const dirCount = spec.items.filter((i) => i.kind === "dir").length
  const countLabel =
    fileCount > 0 && dirCount > 0
      ? `${dirCount} ${dirCount === 1 ? "folder" : "folders"}, ${fileCount} ${fileCount === 1 ? "file" : "files"}`
      : fileCount > 0
        ? `${fileCount} ${fileCount === 1 ? "file" : "files"}`
        : `${dirCount} ${dirCount === 1 ? "folder" : "folders"}`

  const headerTitle = spec.title ?? (spec.root && spec.root !== "." ? spec.root : "Files")
  const isJsonSource = code.trimStart().startsWith("{") || code.trimStart().startsWith("[")

  return (
    <div
      data-slot="file-list-block"
      data-view={view}
      className={cn(
        "group relative my-3 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel text-foreground last:mb-0",
        className
      )}
    >
      <div className="flex h-8 items-center justify-between gap-2 border-b-[0.5px] border-border-1 pr-1.5 pl-3">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-mono text-caption text-muted-foreground-1">
            {headerTitle}
          </span>
          <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
            {countLabel}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <div
            role="group"
            aria-label="File list view"
            className="flex items-center rounded-md bg-secondary/70 p-px"
          >
            {(["list", "code"] as const).map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={view === option}
                onClick={() => setView(option)}
                className={cn(
                  segmentedButtonClass,
                  view === option
                    ? "bg-card text-foreground shadow-xs"
                    : "text-muted-foreground-2 hover:text-foreground"
                )}
              >
                {option === "list" ? "List" : "Code"}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={handleCopyPaths}
            aria-label={copied ? "Copied paths" : "Copy paths"}
            title={copied ? "Copied paths" : "Copy paths"}
            className={iconButtonClass}
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
        </div>
      </div>

      {view === "code" ? (
        <div className="overflow-x-auto p-3">
          <CodeBlock
            code={code}
            language={isJsonSource ? "json" : "text"}
            mode="minimal"
            className="text-[13px]"
          />
        </div>
      ) : (
        <div role="tree" aria-label={headerTitle} className="overflow-x-auto py-0.5">
          <FileTreeRows
            nodes={tree}
            root={spec.root}
            expanded={expanded}
            onToggle={handleToggle}
            onOpenFile={onOpenFile}
          />
        </div>
      )}
    </div>
  )
}
