"use client"

import * as React from "react"
import { createHighlighterCore, type HighlighterCore, type LanguageRegistration } from "shiki/core"
import { createJavaScriptRegexEngine } from "shiki/engine/javascript"
import { Check, Copy, WrapText } from "lucide-react"

import { cn } from "../lib/utils"
import { copyText } from "../lib/clipboard"
import { fitsTextColumns } from "./text-columns"

export interface CodeBlockProps {
  code: string
  language?: string
  className?: string
  mode?: "terminal" | "minimal" | "full"
}

type SupportedLang =
  | "javascript"
  | "jsx"
  | "typescript"
  | "tsx"
  | "python"
  | "go"
  | "rust"
  | "bash"
  | "json"
  | "jsonc"
  | "yaml"
  | "toml"
  | "sql"
  | "dockerfile"
  | "diff"
  | "markdown"
  | "html"
  | "css"
  | "c"
  | "cpp"
  | "java"
  | "ruby"
  | "kotlin"
  | "graphql"

const LANG_LOADERS: Record<SupportedLang, () => Promise<{ default: LanguageRegistration[] }>> = {
  javascript: () => import("shiki/langs/javascript.mjs"),
  jsx: () => import("shiki/langs/jsx.mjs"),
  typescript: () => import("shiki/langs/typescript.mjs"),
  tsx: () => import("shiki/langs/tsx.mjs"),
  python: () => import("shiki/langs/python.mjs"),
  go: () => import("shiki/langs/go.mjs"),
  rust: () => import("shiki/langs/rust.mjs"),
  bash: () => import("shiki/langs/bash.mjs"),
  json: () => import("shiki/langs/json.mjs"),
  jsonc: () => import("shiki/langs/jsonc.mjs"),
  yaml: () => import("shiki/langs/yaml.mjs"),
  toml: () => import("shiki/langs/toml.mjs"),
  sql: () => import("shiki/langs/sql.mjs"),
  dockerfile: () => import("shiki/langs/dockerfile.mjs"),
  diff: () => import("shiki/langs/diff.mjs"),
  markdown: () => import("shiki/langs/markdown.mjs"),
  html: () => import("shiki/langs/html.mjs"),
  css: () => import("shiki/langs/css.mjs"),
  c: () => import("shiki/langs/c.mjs"),
  cpp: () => import("shiki/langs/cpp.mjs"),
  java: () => import("shiki/langs/java.mjs"),
  ruby: () => import("shiki/langs/ruby.mjs"),
  kotlin: () => import("shiki/langs/kotlin.mjs"),
  graphql: () => import("shiki/langs/graphql.mjs"),
}

const LANGUAGE_ALIASES: Record<string, SupportedLang> = {
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  jsx: "jsx",
  ts: "typescript",
  mts: "typescript",
  cts: "typescript",
  tsx: "tsx",
  py: "python",
  golang: "go",
  sh: "bash",
  shell: "bash",
  zsh: "bash",
  yml: "yaml",
  rb: "ruby",
  rs: "rust",
  kt: "kotlin",
  md: "markdown",
  jsonc: "jsonc",
  dockerfile: "dockerfile",
  docker: "dockerfile",
  patch: "diff",
  "c++": "cpp",
}

/**
 * Runs highlight jobs one at a time, each in its own task (TON-147). Opening a long thought
 * mounted dozens of code blocks whose effects each highlighted synchronously in the same task,
 * a 300 ms freeze. Code shows as plain text until its turn, as it already did while the
 * highlighter loaded, so the final look is unchanged.
 */
const highlightQueue: Array<() => void> = []
let highlightQueueRunning = false

function scheduleHighlight(job: () => void): void {
  highlightQueue.push(job)
  if (highlightQueueRunning) return
  highlightQueueRunning = true
  const runNext = () => {
    const next = highlightQueue.shift()
    if (!next) {
      highlightQueueRunning = false
      return
    }
    try {
      next()
    } finally {
      setTimeout(runNext, 0)
    }
  }
  setTimeout(runNext, 0)
}

/** Resolves on a later task once earlier highlight jobs have run. */
function highlightTurn(): Promise<void> {
  return new Promise((resolve) => scheduleHighlight(resolve))
}

const highlightCache = new Map<string, string>()
const CACHE_MAX_SIZE = 200
let highlighterPromise: Promise<HighlighterCore> | null = null
const loadedLangs = new Set<string>()

function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = Promise.all([
      import("shiki/themes/github-light.mjs"),
      import("shiki/themes/github-dark.mjs"),
    ]).then(([light, dark]) =>
      createHighlighterCore({
        themes: [light.default, dark.default],
        langs: [],
        engine: createJavaScriptRegexEngine({ forgiving: true }),
      })
    )
  }
  return highlighterPromise
}

function resolveSupportedLang(lang: string): SupportedLang | null {
  const normalized = LANGUAGE_ALIASES[lang] ?? lang
  return normalized in LANG_LOADERS ? (normalized as SupportedLang) : null
}

export type HighlightedToken = {
  content: string
  lightColor?: string
  darkColor?: string
  fontStyle?: number
}

const tokenLinesCache = new Map<string, HighlightedToken[][]>()
const TOKEN_CACHE_MAX_SIZE = 80

/**
 * Tokenize source code into per-line dual-theme Shiki tokens (`github-light` / `github-dark`).
 * Returns `null` for unsupported languages or errors so callers can fall back cleanly to plaintext.
 */
export async function tokenizeCodeLines(
  code: string,
  language?: string
): Promise<HighlightedToken[][] | null> {
  const langLower = (language || "text").trim().toLowerCase()
  const resolvedLang = LANGUAGE_ALIASES[langLower] ?? langLower
  const supported = resolveSupportedLang(resolvedLang)
  if (!supported) return null

  const cacheKey = `${supported}:${code}`
  const cached = tokenLinesCache.get(cacheKey)
  if (cached) return cached

  try {
    const hl = await getHighlighter()
    if (!loadedLangs.has(supported)) {
      const mod = await LANG_LOADERS[supported]()
      await hl.loadLanguage(...mod.default)
      loadedLangs.add(supported)
    }
    await highlightTurn()
    const again = tokenLinesCache.get(cacheKey)
    if (again) return again
    const rawLines = hl.codeToTokensWithThemes(code, {
      lang: supported,
      themes: {
        light: "github-light",
        dark: "github-dark",
      },
    })
    const mapped: HighlightedToken[][] = rawLines.map((line) =>
      line.map((tok) => ({
        content: tok.content,
        lightColor: tok.variants.light?.color,
        darkColor: tok.variants.dark?.color,
        fontStyle: tok.variants.light?.fontStyle ?? tok.variants.dark?.fontStyle,
      }))
    )
    if (tokenLinesCache.size >= TOKEN_CACHE_MAX_SIZE) {
      const oldest = tokenLinesCache.keys().next().value
      if (oldest !== undefined) tokenLinesCache.delete(oldest)
    }
    tokenLinesCache.set(cacheKey, mapped)
    return mapped
  } catch {
    return null
  }
}

/**
 * Dual-theme Shiki syntax highlighter (`github-light` / `github-dark`) with
 * instant plaintext first paint, lazy per-language loading, LRU caching, and copy button.
 */
export function CodeBlock({
  code,
  language = "text",
  className,
  mode = "full",
}: CodeBlockProps): React.JSX.Element {
  const langLower = (language || "text").trim().toLowerCase()
  const resolvedLang: string = LANGUAGE_ALIASES[langLower] ?? langLower
  const cacheKey = `${resolvedLang}:${code}`

  const [highlighted, setHighlighted] = React.useState<string | null>(
    () => highlightCache.get(cacheKey) ?? null
  )
  const [copied, setCopied] = React.useState(false)
  const [wrapped, setWrapped] = React.useState(false)

  React.useEffect(() => {
    if (mode === "terminal") return
    let cancelled = false

    const cached = highlightCache.get(cacheKey)
    if (cached) {
      setHighlighted(cached)
      return
    }

    async function highlight() {
      try {
        const supported = resolveSupportedLang(resolvedLang)
        if (!supported) {
          if (!cancelled) setHighlighted(null)
          return
        }
        const hl = await getHighlighter()
        if (!loadedLangs.has(supported)) {
          const mod = await LANG_LOADERS[supported]()
          await hl.loadLanguage(...mod.default)
          loadedLangs.add(supported)
        }
        await highlightTurn()
        if (cancelled) return
        const done = highlightCache.get(cacheKey)
        if (done) {
          setHighlighted(done)
          return
        }
        const html = hl.codeToHtml(code, {
          lang: supported,
          themes: {
            light: "github-light",
            dark: "github-dark",
          },
          defaultColor: false,
        })

        if (highlightCache.size >= CACHE_MAX_SIZE) {
          const oldest = highlightCache.keys().next().value
          if (oldest !== undefined) highlightCache.delete(oldest)
        }
        highlightCache.set(cacheKey, html)

        if (!cancelled) {
          setHighlighted(html)
        }
      } catch {
        if (!cancelled) {
          setHighlighted(null)
        }
      }
    }

    void highlight()
    return () => {
      cancelled = true
    }
  }, [cacheKey, code, mode, resolvedLang])

  const handleCopy = React.useCallback(async () => {
    if (await copyText(code)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [code])

  if (mode === "terminal") {
    return (
      <pre
        className={cn(
          "font-mono text-caption leading-relaxed whitespace-pre-wrap text-foreground",
          className
        )}
      >
        <code className="font-mono">{code}</code>
      </pre>
    )
  }

  if (mode === "minimal") {
    if (!highlighted) {
      return (
        <pre
          className={cn(
            "font-mono text-caption leading-relaxed whitespace-pre-wrap text-foreground",
            className
          )}
        >
          <code className="font-mono">{code}</code>
        </pre>
      )
    }

    return (
      <div
        className={cn(
          "font-mono text-caption leading-relaxed [&_code]:!bg-transparent [&_code]:font-mono [&_pre]:!m-0 [&_pre]:!bg-transparent [&_pre]:!p-0 [&_pre]:font-mono [&_pre]:whitespace-pre-wrap",
          className
        )}
        dangerouslySetInnerHTML={{ __html: highlighted }}
      />
    )
  }

  return (
    <div
      data-slot="code-block"
      className={cn(
        "group relative my-3 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel text-foreground last:mb-0",
        className
      )}
    >
      <div className="flex h-8 items-center justify-between border-b-[0.5px] border-border-1 pr-1.5 pl-3">
        <span className="font-mono text-caption text-muted-foreground-2">
          {resolvedLang !== "text" ? resolvedLang : "plain text"}
        </span>
        <div
          className={cn(
            "flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100",
            (wrapped || copied) && "opacity-100"
          )}
        >
          <button
            type="button"
            onClick={() => setWrapped((v) => !v)}
            aria-label={wrapped ? "Disable line wrapping" : "Wrap lines"}
            aria-pressed={wrapped}
            title={wrapped ? "Disable line wrapping" : "Wrap lines"}
            className={cn(
              "inline-flex size-6 cursor-pointer items-center justify-center rounded-md outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40",
              wrapped
                ? "bg-secondary text-foreground"
                : "text-muted-foreground-2"
            )}
          >
            <WrapText className="size-3.5" />
          </button>
          <button
            type="button"
            onClick={handleCopy}
            aria-label={copied ? "Copied" : "Copy code"}
            title={copied ? "Copied" : "Copy code"}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {copied ? (
              <Check className="size-3.5 text-success" />
            ) : (
              <Copy className="size-3.5" />
            )}
          </button>
        </div>
      </div>

      <div className={cn("px-3 py-2.5", wrapped ? "overflow-x-hidden" : "overflow-x-auto")}>
        {!highlighted ? (
          <pre
            className={cn(
              "font-mono text-[13px] leading-[1.55] text-foreground",
              wrapped ? "break-words whitespace-pre-wrap" : "whitespace-pre"
            )}
          >
            <code className="font-mono">{code}</code>
          </pre>
        ) : (
          <div
            className={cn(
              "font-mono text-[13px] leading-[1.55] [&_code]:!bg-transparent [&_code]:font-mono [&_pre]:!m-0 [&_pre]:!bg-transparent [&_pre]:!p-0 [&_pre]:font-mono",
              wrapped && "[&_code]:break-words [&_pre]:whitespace-pre-wrap"
            )}
            dangerouslySetInnerHTML={{ __html: highlighted }}
          />
        )}
      </div>
    </div>
  )
}

/** Short inline code (ids, flags, codes like `SKI-5`) never breaks mid-token, e.g. after a hyphen. */
const INLINE_CODE_NOWRAP_MAX = 24

function inlineCodeText(children: React.ReactNode): string | null {
  if (typeof children === "string") return children
  if (Array.isArray(children) && children.every((c) => typeof c === "string")) {
    return children.join("")
  }
  return null
}

export function InlineCode({
  children,
  className,
}: {
  children: React.ReactNode
  className?: string
}): React.JSX.Element {
  const text = inlineCodeText(children)
  const nowrap = text !== null && fitsTextColumns(text, INLINE_CODE_NOWRAP_MAX)
  return (
    <code
      className={cn(
        "rounded-[4px] bg-secondary/80 px-1.5 py-[1px] font-mono text-[length:max(11px,0.87em)] text-foreground in-data-[slot=conversation-column]:px-1",
        nowrap && "whitespace-nowrap",
        className
      )}
    >
      {children}
    </code>
  )
}
