"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import { tokenizeCodeLines, type HighlightedToken } from "../../markdown/CodeBlock"

export interface StyledDiffSegment {
  text: string
  lightColor?: string
  darkColor?: string
  fontStyle?: number
  emphasized?: boolean
}

/** Infer Shiki language identifier from a file path or basename. */
export function detectLanguageFromPath(filePath: string | undefined): string | undefined {
  if (!filePath) return undefined
  const lower = filePath.trim().toLowerCase()
  const base = lower.split("/").pop() ?? lower
  if (base === "dockerfile" || base.startsWith("dockerfile.")) return "dockerfile"
  if (base === "makefile" || base === "gnumakefile") return "bash"
  const ext = base.includes(".") ? base.split(".").pop() ?? "" : ""
  switch (ext) {
    case "ts":
    case "mts":
    case "cts":
      return "typescript"
    case "tsx":
      return "tsx"
    case "js":
    case "mjs":
    case "cjs":
      return "javascript"
    case "jsx":
      return "jsx"
    case "go":
      return "go"
    case "py":
      return "python"
    case "rs":
      return "rust"
    case "json":
      return "json"
    case "jsonc":
      return "jsonc"
    case "yml":
    case "yaml":
      return "yaml"
    case "toml":
      return "toml"
    case "sql":
      return "sql"
    case "sh":
    case "bash":
    case "zsh":
      return "bash"
    case "md":
    case "mdx":
    case "markdown":
      return "markdown"
    case "html":
    case "htm":
    case "svg":
    case "xml":
      return "html"
    case "css":
    case "scss":
      return "css"
    case "c":
    case "h":
      return "c"
    case "cc":
    case "cpp":
    case "cxx":
    case "hpp":
      return "cpp"
    case "java":
      return "java"
    case "rb":
      return "ruby"
    case "kt":
    case "kts":
      return "kotlin"
    case "gql":
    case "graphql":
      return "graphql"
    case "diff":
    case "patch":
      return "diff"
    default:
      return undefined
  }
}

/** Subtle semantic color class for a file icon / dot based on language extension. */
export function fileAccentClass(filePath: string | undefined): string {
  if (!filePath) return "text-muted-foreground-2"
  const lower = filePath.trim().toLowerCase()
  const base = lower.split("/").pop() ?? lower
  const ext = base.includes(".") ? base.split(".").pop() ?? "" : ""
  if (["ts", "tsx", "mts", "cts"].includes(ext)) {
    return "text-sky-600/85 dark:text-sky-400/85"
  }
  if (["js", "jsx", "mjs", "cjs"].includes(ext)) {
    return "text-amber-600/85 dark:text-amber-400/85"
  }
  if (ext === "go") {
    return "text-cyan-600/85 dark:text-cyan-400/85"
  }
  if (["rs", "c", "cpp", "cc", "h", "hpp"].includes(ext)) {
    return "text-orange-600/85 dark:text-orange-400/85"
  }
  if (ext === "py") {
    return "text-emerald-600/85 dark:text-emerald-400/85"
  }
  if (["css", "scss", "html", "svg"].includes(ext)) {
    return "text-violet-600/85 dark:text-violet-400/85"
  }
  if (["sh", "bash", "zsh"].includes(ext) || base === "makefile" || base.startsWith("dockerfile")) {
    return "text-teal-600/85 dark:text-teal-400/85"
  }
  if (["json", "jsonc", "yaml", "yml", "toml"].includes(ext)) {
    return "text-amber-700/75 dark:text-amber-300/75"
  }
  if (["sql", "graphql", "gql"].includes(ext)) {
    return "text-pink-600/80 dark:text-pink-400/80"
  }
  return "text-muted-foreground-2"
}

/**
 * Compute character-level inline change range between an old line and a new line
 * by finding their longest common prefix and suffix.
 */
export function computeInlineChangeRange(
  oldText: string,
  newText: string
): { oldRange: [number, number] | null; newRange: [number, number] | null } {
  if (oldText === newText) return { oldRange: null, newRange: null }
  const oldLen = oldText.length
  const newLen = newText.length
  const minLen = Math.min(oldLen, newLen)

  let prefix = 0
  while (prefix < minLen && oldText.charCodeAt(prefix) === newText.charCodeAt(prefix)) {
    prefix += 1
  }
  let suffix = 0
  while (
    suffix < minLen - prefix &&
    oldText.charCodeAt(oldLen - 1 - suffix) === newText.charCodeAt(newLen - 1 - suffix)
  ) {
    suffix += 1
  }

  // Skip emphasis when almost the whole line changed (too noisy on rewritten blocks).
  const shared = prefix + suffix
  const maxLen = Math.max(oldLen, newLen)
  if (maxLen > 0 && shared / maxLen < 0.2) {
    return { oldRange: null, newRange: null }
  }

  const oldEnd = oldLen - suffix
  const newEnd = newLen - suffix
  return {
    oldRange: oldEnd > prefix ? [prefix, oldEnd] : null,
    newRange: newEnd > prefix ? [prefix, newEnd] : null,
  }
}

/**
 * Pair consecutive `del` and `add` runs and return a map from line index
 * to `[start, end)` emphasized character range.
 */
export function computeInlineHighlights(
  lines: readonly { type: "add" | "del" | "context" | "hunk"; content: string }[]
): Map<number, [number, number]> {
  const ranges = new Map<number, [number, number]>()
  let i = 0
  while (i < lines.length) {
    if (lines[i]?.type !== "del") {
      i += 1
      continue
    }
    const delStart = i
    while (i < lines.length && lines[i]?.type === "del") i += 1
    const delCount = i - delStart
    const addStart = i
    while (i < lines.length && lines[i]?.type === "add") i += 1
    const addCount = i - addStart
    if (delCount === 0 || addCount === 0) continue

    const pairs = Math.min(delCount, addCount)
    for (let k = 0; k < pairs; k += 1) {
      const delLine = lines[delStart + k]!
      const addLine = lines[addStart + k]!
      const { oldRange, newRange } = computeInlineChangeRange(delLine.content, addLine.content)
      if (oldRange) ranges.set(delStart + k, oldRange)
      if (newRange) ranges.set(addStart + k, newRange)
    }
  }
  return ranges
}

/** Overlay a `[start, end)` inline-emphasis range onto Shiki tokens for one line. */
export function mergeTokensWithEmphasis(
  tokens: readonly HighlightedToken[] | undefined,
  fallbackText: string,
  emphasisRange?: [number, number]
): StyledDiffSegment[] {
  const base: StyledDiffSegment[] = tokens
    ? tokens.map((tok) => ({
        text: tok.content,
        lightColor: tok.lightColor,
        darkColor: tok.darkColor,
        fontStyle: tok.fontStyle,
      }))
    : [{ text: fallbackText }]

  if (!emphasisRange) return base
  const [emStart, emEnd] = emphasisRange
  if (emEnd <= emStart) return base

  const out: StyledDiffSegment[] = []
  let offset = 0
  for (const seg of base) {
    const segStart = offset
    const segEnd = offset + seg.text.length
    offset = segEnd

    if (segEnd <= emStart || segStart >= emEnd) {
      out.push(seg)
      continue
    }

    const cutA = Math.max(segStart, emStart) - segStart
    const cutB = Math.min(segEnd, emEnd) - segStart
    if (cutA > 0) {
      out.push({ ...seg, text: seg.text.slice(0, cutA) })
    }
    if (cutB > cutA) {
      out.push({ ...seg, text: seg.text.slice(cutA, cutB), emphasized: true })
    }
    if (cutB < seg.text.length) {
      out.push({ ...seg, text: seg.text.slice(cutB) })
    }
  }
  return out
}

const MAX_HIGHLIGHT_LINES = 600

/**
 * Lazily syntax-highlight diff lines using Shiki (`github-light` / `github-dark`).
 * Reuses the shared Shiki singleton from `CodeBlock`.
 */
export function useHighlightedDiffLines(
  lines: readonly { type: "add" | "del" | "context" | "hunk"; content: string }[],
  filePath: string | undefined,
  enabled = true
): (HighlightedToken[] | undefined)[] | null {
  const language = React.useMemo(() => detectLanguageFromPath(filePath), [filePath])
  const [tokenMap, setTokenMap] = React.useState<(HighlightedToken[] | undefined)[] | null>(
    null
  )

  const codeSignature = React.useMemo(() => {
    if (!enabled || !language || lines.length === 0 || lines.length > MAX_HIGHLIGHT_LINES) {
      return null
    }
    const codeLines: string[] = []
    const codeLineIndices: number[] = []
    for (let i = 0; i < lines.length; i += 1) {
      const line = lines[i]!
      if (line.type === "hunk") continue
      codeLines.push(line.content)
      codeLineIndices.push(i)
    }
    return {
      code: codeLines.join("\n"),
      indices: codeLineIndices,
      total: lines.length,
    }
  }, [enabled, language, lines])

  React.useEffect(() => {
    if (!codeSignature || !language) {
      setTokenMap(null)
      return
    }
    let cancelled = false
    void tokenizeCodeLines(codeSignature.code, language).then((tokenized) => {
      if (cancelled) return
      if (!tokenized) {
        setTokenMap(null)
        return
      }
      const mapped: (HighlightedToken[] | undefined)[] = new Array(codeSignature.total)
      for (let i = 0; i < codeSignature.indices.length; i += 1) {
        mapped[codeSignature.indices[i]!] = tokenized[i]
      }
      setTokenMap(mapped)
    })
    return () => {
      cancelled = true
    }
  }, [codeSignature, language])

  return tokenMap
}

/** Render a syntax-highlighted diff line with optional inline changed-span emphasis. */
export function DiffCodeLine({
  content,
  tokens,
  emphasisRange,
  emphasisClassName,
  className,
}: {
  content: string
  tokens?: readonly HighlightedToken[]
  emphasisRange?: [number, number]
  emphasisClassName?: string
  className?: string
}): React.JSX.Element {
  const segments = React.useMemo(
    () => mergeTokensWithEmphasis(tokens, content, emphasisRange),
    [tokens, content, emphasisRange]
  )

  return (
    <span className={cn(tokens && "shiki", className)}>
      {segments.map((seg, idx) => {
        const style: React.CSSProperties | undefined =
          seg.lightColor || seg.darkColor || seg.fontStyle
            ? ({
                ...(seg.lightColor ? { "--shiki-light": seg.lightColor } : null),
                ...(seg.darkColor ? { "--shiki-dark": seg.darkColor } : null),
                ...(seg.fontStyle && (seg.fontStyle & 1) ? { fontStyle: "italic" } : null),
                ...(seg.fontStyle && (seg.fontStyle & 2) ? { fontWeight: 600 } : null),
              } as React.CSSProperties)
            : undefined
        return (
          <span
            key={idx}
            style={style}
            className={cn(seg.emphasized && cn("rounded-[2px]", emphasisClassName))}
          >
            {seg.text}
          </span>
        )
      })}
    </span>
  )
}
