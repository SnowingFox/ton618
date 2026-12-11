/**
 * Parser and hierarchical tree builder for Markdown ```files / ```tree blocks.
 * Supports JSON specs (`{ title?, root?, items }` or bare array) as well as plain
 * text path lists, trailing-slash folders, descriptions (`path — desc`), and ASCII
 * directory trees (`├── `, `└── `, `│   `).
 */

export interface FileListItem {
  path: string
  kind: "file" | "dir"
  description?: string
  status?: string
  lines?: string
}

export interface FileListSpec {
  title?: string
  root?: string
  items: FileListItem[]
}

export interface FileTreeNode {
  name: string
  path: string
  kind: "file" | "dir"
  depth: number
  description?: string
  status?: string
  lines?: string
  children: FileTreeNode[]
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function nonEmptyString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

function normalizePath(rawPath: string): { path: string; hadTrailingSlash: boolean } | null {
  let cleaned = rawPath.trim().replace(/^`|`$/g, "").trim()
  if (!cleaned) return null
  if (/^[a-z][a-z\d+.-]*:\/\//i.test(cleaned)) return null
  cleaned = cleaned.replace(/\\/g, "/").replace(/\/{2,}/g, "/")

  if (cleaned === "." || cleaned === "./") {
    return { path: ".", hadTrailingSlash: true }
  }

  const hadTrailingSlash = cleaned.length > 1 && cleaned.endsWith("/")
  if (hadTrailingSlash) {
    cleaned = cleaned.replace(/\/+$/, "")
  }
  if (cleaned.startsWith("./")) {
    cleaned = cleaned.slice(2)
  }
  if (!cleaned) return null
  return { path: cleaned, hadTrailingSlash }
}

function normalizeKind(rawKind: unknown, hadTrailingSlash: boolean): "file" | "dir" {
  if (typeof rawKind === "string") {
    const k = rawKind.trim().toLowerCase()
    if (k === "dir" || k === "directory" || k === "folder") return "dir"
    if (k === "file") return "file"
  }
  return hadTrailingSlash ? "dir" : "file"
}

function parseJsonItem(raw: unknown): FileListItem | null {
  if (typeof raw === "string") {
    const norm = normalizePath(raw)
    if (!norm || norm.path === ".") return null
    return {
      path: norm.path,
      kind: norm.hadTrailingSlash ? "dir" : "file",
    }
  }
  if (!isPlainObject(raw)) return null
  const rawPath = nonEmptyString(raw.path)
  if (!rawPath) return null
  const norm = normalizePath(rawPath)
  if (!norm || norm.path === ".") return null

  const item: FileListItem = {
    path: norm.path,
    kind: normalizeKind(raw.kind, norm.hadTrailingSlash),
  }
  const description = nonEmptyString(raw.description)
  const status = nonEmptyString(raw.status)
  const lines = nonEmptyString(raw.lines)
  if (description !== undefined) item.description = description
  if (status !== undefined) item.status = status
  if (lines !== undefined) item.lines = lines
  return item
}

function parseJsonFileList(trimmed: string): FileListSpec | null {
  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return null
  }

  if (Array.isArray(parsed)) {
    const items = parsed.map(parseJsonItem).filter((i): i is FileListItem => i !== null)
    return items.length > 0 ? { items: dedupeItems(items) } : null
  }

  if (isPlainObject(parsed) && Array.isArray(parsed.items)) {
    const items = parsed.items.map(parseJsonItem).filter((i): i is FileListItem => i !== null)
    if (items.length === 0) return null
    const spec: FileListSpec = { items: dedupeItems(items) }
    const title = nonEmptyString(parsed.title)
    const root = nonEmptyString(parsed.root)
    if (title !== undefined) spec.title = title
    if (root !== undefined) spec.root = root.replace(/\/+$/, "") || root
    return spec
  }

  return null
}

function splitPathAndDescription(body: string): {
  rawPath: string
  description?: string
  status?: string
} {
  let text = body.trim()
  let status: string | undefined

  // Optional status tag prefix like `[M] src/a.ts` or `[added] src/a.ts`.
  const statusMatch = /^\[([A-Za-z?+-]{1,12})\]\s+(.+)$/.exec(text)
  if (statusMatch) {
    status = statusMatch[1]
    text = statusMatch[2]!.trim()
  }

  // Handle backtick-wrapped path: `` `path/to/file.ts` — description ``
  const backtickMatch = /^`([^`]+)`(?:\s*(?:—|–|-|#|\/\/|:)\s*(.+)|\s+(.+))?$/.exec(text)
  if (backtickMatch) {
    const desc = (backtickMatch[2] ?? backtickMatch[3])?.trim()
    return {
      rawPath: backtickMatch[1]!.trim(),
      description: desc || undefined,
      status,
    }
  }

  // Split on em-dash / en-dash / spaced hyphen / inline comment / tab.
  const sepMatch = /^(.+?)(?:\s+(?:—|–|-|#|\/\/)\s+|\t+)(.+)$/.exec(text)
  if (sepMatch) {
    return {
      rawPath: sepMatch[1]!.trim(),
      description: sepMatch[2]!.trim() || undefined,
      status,
    }
  }

  return { rawPath: text, status }
}

const ASCII_CONNECTOR_RE = /^((?:[│|]\s*| {2,4}|\t)*)([├└|+\\][─-]{1,3}\s+)(.*)$/

function countGutterDepth(gutter: string): number {
  if (!gutter) return 0
  const segments = gutter.match(/(?:[│|]\s{1,3}| {2,4}|\t)/g)
  return segments ? segments.length : 0
}

function parsePlainTextFileList(raw: string): FileListSpec | null {
  const lines = raw.split(/\r?\n/)
  const items: FileListItem[] = []
  let rootLabel: string | undefined

  // Stack of active ancestor directories for ASCII tree or indented plain lists.
  const dirStack: Array<{ level: number; path: string }> = []

  for (const rawLine of lines) {
    if (!rawLine.trim()) continue
    // Skip standalone comment lines.
    if (/^\s*(?:#\s|\/\/\s)/.test(rawLine)) continue

    let level = 0
    let body = rawLine

    const treeMatch = ASCII_CONNECTOR_RE.exec(rawLine)
    if (treeMatch) {
      level = countGutterDepth(treeMatch[1] ?? "") + 1
      body = treeMatch[3] ?? ""
    } else {
      const indentMatch = /^(\s*)(.*)$/.exec(rawLine)
      const leadingWs = indentMatch?.[1] ?? ""
      body = indentMatch?.[2] ?? rawLine
      // Strip optional markdown bullet prefix (`- `, `* `).
      body = body.replace(/^[-*]\s+/, "")
      const spaces = leadingWs.replace(/\t/g, "  ").length
      level = spaces > 0 ? Math.max(1, Math.floor(spaces / 2)) : 0
    }

    const { rawPath, description, status } = splitPathAndDescription(body)
    const norm = normalizePath(rawPath)
    if (!norm) continue

    // Pop stack entries at or deeper than this line's level.
    while (dirStack.length > 0 && dirStack[dirStack.length - 1]!.level >= level) {
      dirStack.pop()
    }

    // Root placeholder line like `.` or `./`
    if (norm.path === "." && level === 0) {
      rootLabel = "."
      dirStack.push({ level: 0, path: "" })
      continue
    }

    const parent = dirStack.length > 0 ? dirStack[dirStack.length - 1]!.path : ""
    const isAbsolute = norm.path.startsWith("/") || norm.path.startsWith("~/")
    const fullPath =
      parent && !isAbsolute && !norm.path.startsWith(`${parent}/`)
        ? `${parent}/${norm.path}`
        : norm.path

    const kind: "file" | "dir" = norm.hadTrailingSlash ? "dir" : "file"

    if (kind === "dir") {
      dirStack.push({ level, path: fullPath })
    }

    const item: FileListItem = { path: fullPath, kind }
    if (description !== undefined) item.description = description
    if (status !== undefined) item.status = status
    items.push(item)
  }

  if (items.length === 0) return null
  const spec: FileListSpec = { items: dedupeItems(items) }
  if (rootLabel !== undefined) spec.root = rootLabel
  return spec
}

function dedupeItems(items: FileListItem[]): FileListItem[] {
  const byPath = new Map<string, FileListItem>()
  for (const item of items) {
    const existing = byPath.get(item.path)
    if (!existing) {
      byPath.set(item.path, { ...item })
    } else {
      if (item.kind === "dir") existing.kind = "dir"
      if (item.description && !existing.description) existing.description = item.description
      if (item.status && !existing.status) existing.status = item.status
      if (item.lines && !existing.lines) existing.lines = item.lines
    }
  }
  return Array.from(byPath.values())
}

/**
 * Parse a ```files or ```tree fence into a normalized `FileListSpec`.
 * Accepts JSON (`{ title?, root?, items }` or `FileListItem[]`) or plain text / ASCII trees.
 */
export function parseFileList(raw: string): FileListSpec | null {
  const trimmed = raw.trim()
  if (!trimmed) return null

  if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
    const jsonSpec = parseJsonFileList(trimmed)
    if (jsonSpec) return jsonSpec
  }

  return parsePlainTextFileList(raw)
}

interface MutableTreeNode {
  name: string
  path: string
  kind: "file" | "dir"
  description?: string
  status?: string
  lines?: string
  children: MutableTreeNode[]
  childMap: Map<string, MutableTreeNode>
}

function finalizeTree(nodes: MutableTreeNode[], depth: number): FileTreeNode[] {
  // Stable ordering: directories before files while preserving user/insertion order within each group.
  const dirs = nodes.filter((n) => n.kind === "dir")
  const files = nodes.filter((n) => n.kind === "file")
  return [...dirs, ...files].map((node) => {
    const out: FileTreeNode = {
      name: node.name,
      path: node.path,
      kind: node.kind,
      depth,
      children: finalizeTree(node.children, depth + 1),
    }
    if (node.description !== undefined) out.description = node.description
    if (node.status !== undefined) out.status = node.status
    if (node.lines !== undefined) out.lines = node.lines
    return out
  })
}

/**
 * Build a hierarchical folder/file tree from a flat list of `FileListItem` entries.
 */
export function buildFileTree(items: readonly FileListItem[]): FileTreeNode[] {
  const roots: MutableTreeNode[] = []
  const rootMap = new Map<string, MutableTreeNode>()

  for (const item of items) {
    const isAbsolute = item.path.startsWith("/")
    const isHome = item.path.startsWith("~/")
    const stripped = isAbsolute
      ? item.path.slice(1)
      : isHome
        ? item.path.slice(2)
        : item.path
    const parts = stripped.split("/").filter(Boolean)
    if (parts.length === 0) continue

    let currentList = roots
    let currentMap = rootMap
    let runningPath = isAbsolute ? "" : isHome ? "~" : ""

    for (let i = 0; i < parts.length; i++) {
      const part = parts[i]!
      const isLast = i === parts.length - 1
      const segName = i === 0 && isAbsolute ? `/${part}` : i === 0 && isHome ? `~/${part}` : part
      runningPath =
        i === 0 && isAbsolute
          ? `/${part}`
          : runningPath
            ? `${runningPath}/${part}`
            : part

      const key = `${segName}\u0000${isLast ? item.kind : "dir"}`
      // Merge with an existing directory node of the same name if present.
      const existingDir = currentMap.get(`${segName}\u0000dir`)
      let node = existingDir ?? currentMap.get(key)

      if (!node) {
        node = {
          name: segName,
          path: runningPath,
          kind: isLast ? item.kind : "dir",
          children: [],
          childMap: new Map(),
        }
        currentMap.set(`${segName}\u0000${node.kind}`, node)
        currentList.push(node)
      } else if (!isLast) {
        node.kind = "dir"
      }

      if (isLast) {
        if (item.kind === "dir") node.kind = "dir"
        if (item.description !== undefined) node.description = item.description
        if (item.status !== undefined) node.status = item.status
        if (item.lines !== undefined) node.lines = item.lines
      }

      currentList = node.children
      currentMap = node.childMap
    }
  }

  return finalizeTree(roots, 0)
}
