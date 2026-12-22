"use client"

import * as React from "react"
import ReactMarkdown, { type Components } from "react-markdown"
import remarkBreaks from "remark-breaks"
import remarkGfm from "remark-gfm"

import { cn } from "../lib/utils"
import { ChartBlock } from "./ChartBlock"
import { CodeBlock, InlineCode } from "./CodeBlock"
import { DiagramBlock } from "./DiagramBlock"
import { isFenceClosed, isMermaidLanguage } from "./diagram-utils"
import {
  ENTITY_FROM_CODE_ATTR,
  parseEntityHref,
  parseGitHubPrUrl,
  remarkInlineEntities,
} from "./entity-utils"
import { FileListBlock } from "./FileListBlock"
import { isServerAssetSrc, markdownUrlTransform, parseDriveFileHref } from "./image-utils"
import { useMarkdownEntityResolver, type MarkdownEntityResolver } from "./MarkdownEntityResolver"
import { markdownTableComponents } from "./MarkdownTable"
import { MarkdownImage } from "./MarkdownImage"
import { remarkOpenEnd, remarkPlacedBreaks } from "./remark-open-end"
import { rehypeStreamFade, streamPieceComponents } from "./stream-fade"
import type { StreamPiece } from "./stream-plan"
import { SvgBlock } from "./SvgBlock"

export type RenderMode = "terminal" | "minimal" | "full"

export type MarkdownFileClickHandler = (path: string, opts?: { isDir?: boolean }) => void

export interface MarkdownProps {
  children: string
  mode?: RenderMode
  className?: string
  id?: string
  onUrlClick?: (url: string) => void
  onFileClick?: MarkdownFileClickHandler
}

/**
 * The markdown source being rendered, so a fenced block can tell whether its
 * closing fence has arrived yet (it has not while a message is streaming).
 */
const MarkdownSourceContext = React.createContext<string | null>(null)

interface MarkdownHandlersContextValue {
  onUrlClick?: (url: string) => void
  onFileClick?: MarkdownFileClickHandler
  resolveEntity?: MarkdownEntityResolver | null
}

/**
 * Callbacks & entity resolver passed via context so `COMPONENTS_BY_MODE` stays
 * referentially static across renders. Recreating the `components` object on
 * every `resolveEntity` update (e.g. fleet polling) would change every tag's
 * component identity and force React to unmount/remount `<MarkdownImage>`,
 * `<DiagramBlock>`, and `<CodeBlock>`, making images flash blank and reload.
 */
const MarkdownHandlersContext = React.createContext<MarkdownHandlersContextValue>({})

interface SourcePosition {
  start: { offset?: number | undefined }
  end: { offset?: number | undefined }
}

/**
 * Fenced code block router: routes specialized visual languages (`mermaid`/`mmd`,
 * `svg`, `chart`/`viz`, `files`/`tree`) to interactive cards once the closing
 * fence has arrived, and falls back to `CodeBlock` for everything else.
 */
function FencedCode({
  code,
  language,
  position,
  className,
  onFileClick,
}: {
  code: string
  language: string | undefined
  position: SourcePosition | undefined
  className: string
  onFileClick?: MarkdownFileClickHandler
}): React.JSX.Element {
  const source = React.useContext(MarkdownSourceContext)
  const lang = (language ?? "").trim().toLowerCase()
  const isSpecial =
    isMermaidLanguage(lang) ||
    lang === "svg" ||
    lang === "chart" ||
    lang === "viz" ||
    lang === "files" ||
    lang === "tree"

  if (isSpecial) {
    const start = position?.start.offset
    const end = position?.end.offset
    const complete =
      source === null || start === undefined || end === undefined
        ? true
        : isFenceClosed(source.slice(start, end))

    if (isMermaidLanguage(lang)) {
      return (
        <DiagramBlock code={code} language={language} complete={complete} className={className} />
      )
    }
    if (lang === "svg") {
      return <SvgBlock code={code} complete={complete} className={className} />
    }
    if (lang === "chart" || lang === "viz") {
      return <ChartBlock code={code} language={lang} complete={complete} className={className} />
    }
    if (lang === "files" || lang === "tree") {
      return (
        <FileListBlock
          code={code}
          complete={complete}
          onOpenFile={onFileClick}
          className={className}
        />
      )
    }
  }

  return <CodeBlock code={code} language={language} mode="full" className={className} />
}

const URL_SCHEME_RE = /^[a-z][a-z\d+.-]*:/i

export const FILE_PATH_REGEX =
  /^(?:(?:\/|~\/|\.\.?\/)?(?:[\w@.-]+\/)*[\w@.-]+\.(?:ts|tsx|js|jsx|mjs|cjs|mts|cts|md|mdx|json|jsonc|yaml|yml|py|go|rs|css|scss|less|html|htm|txt|log|sh|bash|zsh|swift|kt|java|c|cpp|cc|h|hpp|rb|php|xml|svg|toml|ini|cfg|conf|env|sql|graphql|gql|vue|svelte|astro|prisma|proto|tf|hcl|lock|csv)|(?:\/|~\/|\.\.?\/)?[\w@.-]+(?:\/[\w@.-]+)*\/)$/i

export function matchFileLink(href: string): { isDir: boolean } | null {
  const trimmed = href.trim()
  if (!trimmed || trimmed.startsWith("//") || trimmed.startsWith("#")) return null
  if (URL_SCHEME_RE.test(trimmed)) return null
  // Captain Drive and server asset links (`/api/drive/...`, `/api/attachments/...`) are API URLs,
  // never local workspace filesystem paths.
  if (isServerAssetSrc(trimmed) || parseDriveFileHref(trimmed) !== null) return null
  if (!FILE_PATH_REGEX.test(trimmed)) return null
  return { isDir: trimmed.endsWith("/") }
}

const MarkdownImg: NonNullable<Components["img"]> = ({ src, alt, title }) => (
  <MarkdownImage
    src={typeof src === "string" ? src : undefined}
    alt={alt}
    title={title}
  />
)

const MarkdownAnchor: NonNullable<Components["a"]> = ({ href, children, ...rest }) => {
  const { onUrlClick, onFileClick, resolveEntity } = React.useContext(MarkdownHandlersContext)

  if (href) {
    const entityRef = parseEntityHref(href)
    if (entityRef) {
      const resolved = resolveEntity?.(entityRef)
      if (resolved !== null && resolved !== undefined) {
        return <>{resolved}</>
      }
      // Unresolved entity tokens render verbatim (zero broken links): as inline code when
      // the agent wrote them in backticks, otherwise as plain text.
      if ((rest as Record<string, unknown>)[ENTITY_FROM_CODE_ATTR] !== undefined) {
        return <InlineCode>{children}</InlineCode>
      }
      return <>{children}</>
    }

    // Also allow resolving bare GFM-autolinked GitHub PR URLs.
    if (resolveEntity && typeof children === "string" && children === href) {
      const prUrlRef = parseGitHubPrUrl(href)
      if (prUrlRef) {
        const resolved = resolveEntity(prUrlRef)
        if (resolved !== null && resolved !== undefined) {
          return <>{resolved}</>
        }
      }
    }
  }

  const handleClick = (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (!href) return
    if (parseDriveFileHref(href) !== null || isServerAssetSrc(href)) {
      if (onUrlClick) {
        e.preventDefault()
        onUrlClick(href)
      }
      return
    }
    const fileMatch = matchFileLink(href)
    if (fileMatch && onFileClick) {
      e.preventDefault()
      onFileClick(href, { isDir: fileMatch.isDir })
    } else if (onUrlClick) {
      e.preventDefault()
      onUrlClick(href)
    }
  }

  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      onClick={handleClick}
      className="cursor-pointer text-[var(--text-link)] underline-offset-3 hover:underline"
    >
      {children}
    </a>
  )
}

function createFencedCodeRenderer(blockClassName: string): NonNullable<Components["code"]> {
  return function MarkdownCode({ className, children, node }) {
    const { onFileClick } = React.useContext(MarkdownHandlersContext)
    const match = /language-([\w-]+)/.exec(className || "")
    const isBlock =
      Boolean(match) ||
      (node?.position !== undefined &&
        node.position.start.line !== node.position.end.line)

    if (isBlock) {
      const code = String(children ?? "").replace(/\n$/, "")
      return (
        <FencedCode
          code={code}
          language={match?.[1]}
          position={node?.position}
          className={blockClassName}
          onFileClick={onFileClick}
        />
      )
    }

    return <InlineCode>{children}</InlineCode>
  }
}

const BASE_COMPONENTS: Partial<Components> = {
  img: MarkdownImg,
  a: MarkdownAnchor,
}

const COMPONENTS_BY_MODE: Record<RenderMode, Partial<Components>> = {
  terminal: {
    ...BASE_COMPONENTS,
    code: ({ children }) => <code className="font-mono">{children}</code>,
    pre: ({ children }) => (
      <pre className="my-1.5 font-mono whitespace-pre-wrap">{children}</pre>
    ),
    p: ({ children }) => <p className="my-1">{children}</p>,
    ul: ({ children }) => <ul className="my-1 list-inside list-disc">{children}</ul>,
    ol: ({ children }) => <ol className="my-1 list-inside list-decimal">{children}</ol>,
    li: ({ children }) => <li className="my-0.5">{children}</li>,
  },
  minimal: {
    ...BASE_COMPONENTS,
    code: createFencedCodeRenderer("my-2"),
    pre: ({ children }) => <>{children}</>,
    p: ({ children }) => <p className="my-2 leading-relaxed first:mt-0 last:mb-0">{children}</p>,
    ul: ({ children }) => (
      <ul className="my-2 list-disc space-y-1 ps-5 pe-1 marker:text-muted-foreground-2 first:mt-0 last:mb-0">
        {children}
      </ul>
    ),
    ol: ({ children }) => (
      <ol className="my-2 list-decimal space-y-1 pl-5 first:mt-0 last:mb-0">{children}</ol>
    ),
    li: ({ children }) => <li className="leading-relaxed">{children}</li>,
    ...markdownTableComponents,
    h1: ({ children }) => <h1 className="mt-4 mb-2 font-sans text-title-sm font-semibold first:mt-0">{children}</h1>,
    h2: ({ children }) => <h2 className="mt-4 mb-2 font-sans text-body font-semibold first:mt-0">{children}</h2>,
    h3: ({ children }) => <h3 className="mt-3 mb-1.5 font-sans text-label font-semibold first:mt-0">{children}</h3>,
    blockquote: ({ children }) => (
      <blockquote className="my-2 border-l-2 border-border-3 pl-3 text-muted-foreground-1 italic">
        {children}
      </blockquote>
    ),
    hr: () => <hr className="my-3 border-0 border-t-[0.5px] border-border-1" />,
    strong: ({ children }) => <strong className="font-semibold text-foreground">{children}</strong>,
    em: ({ children }) => <em className="italic">{children}</em>,
    del: ({ children }) => <del className="text-muted-foreground-2 line-through">{children}</del>,
  },
  full: {
    ...BASE_COMPONENTS,
    code: createFencedCodeRenderer("my-3"),
    pre: ({ children }) => <>{children}</>,
    p: ({ children }) => (
      <p className="my-2.5 leading-[1.68] first:mt-0 last:mb-0">{children}</p>
    ),
    ul: ({ children }) => (
      <ul className="my-2.5 list-disc space-y-1.5 ps-5 pe-1 marker:text-muted-foreground-3 [&_ul]:my-1 [&_ul]:list-[circle] [&_ul_ul]:list-[square] first:mt-0 last:mb-0">
        {children}
      </ul>
    ),
    ol: ({ children }) => (
      <ol className="my-2.5 list-decimal space-y-1.5 pl-5 marker:text-muted-foreground-2 [&_ol]:my-1 first:mt-0 last:mb-0">
        {children}
      </ol>
    ),
    li: ({ children }) => <li className="leading-[1.65] pl-0.5">{children}</li>,
    ...markdownTableComponents,
    h1: ({ children }) => (
      <h1 className="mt-5 mb-2.5 font-sans text-[18px] leading-[1.35] font-semibold tracking-[-0.015em] text-foreground first:mt-0">
        {children}
      </h1>
    ),
    h2: ({ children }) => (
      <h2 className="mt-4.5 mb-2 font-sans text-[15.5px] leading-[1.4] font-semibold tracking-[-0.01em] text-foreground first:mt-0">
        {children}
      </h2>
    ),
    h3: ({ children }) => (
      <h3 className="mt-3.5 mb-1.5 font-sans text-[14px] leading-[1.45] font-semibold tracking-[-0.005em] text-foreground first:mt-0">
        {children}
      </h3>
    ),
    h4: ({ children }) => (
      <h4 className="mt-3 mb-1 font-sans text-[13px] leading-[1.45] font-semibold text-foreground first:mt-0">
        {children}
      </h4>
    ),
    blockquote: ({ children }) => (
      <blockquote className="my-3 border-l-2 border-border-2 pl-3.5 text-muted-foreground-1">
        {children}
      </blockquote>
    ),
    input: ({ type, checked }) => {
      if (type === "checkbox") {
        return (
          <input
            type="checkbox"
            checked={checked}
            readOnly
            className="mr-2 rounded-[2px] border-border-3 align-middle accent-primary"
          />
        )
      }
      return <input type={type} />
    },
    hr: () => <hr className="my-4 border-0 border-t-[0.5px] border-border-1" />,
    strong: ({ children }) => <strong className="font-semibold text-foreground">{children}</strong>,
    em: ({ children }) => <em className="italic">{children}</em>,
    del: ({ children }) => <del className="text-muted-foreground-2 line-through">{children}</del>,
  },
}

type RemarkPluginsList = NonNullable<React.ComponentProps<typeof ReactMarkdown>["remarkPlugins"]>

const TERMINAL_REMARK_PLUGINS: RemarkPluginsList = [
  remarkBreaks,
  [remarkGfm, { singleTilde: false }],
]

const RICH_REMARK_PLUGINS: RemarkPluginsList = [
  remarkBreaks,
  [remarkGfm, { singleTilde: false }],
  remarkInlineEntities,
]

/**
 * Parsed documents by mode and text, so a thread opened again (or a turn scrolled back into
 * the virtualized list) reuses its parse instead of running remark over it again. Elements
 * are immutable and safe to render in several places; components inside still mount.
 */
const PARSE_CACHE_MAX_ENTRIES = 300
/** Total source characters the cache holds (its trees grow with the text). */
const PARSE_CACHE_MAX_CHARS = 2_000_000
const parseCache = new Map<string, { element: React.ReactElement; chars: number }>()
let parseCacheChars = 0
let markdownParseCount = 0

/** Number of Markdown documents parsed so far (tests assert re-renders don't re-parse). */
export function getMarkdownParseCount(): number {
  return markdownParseCount
}

interface StreamEnd {
  pieces: readonly StreamPiece[]
  offset: number
  open: boolean
  label: boolean
}

/** A part that is still changing or fading in: never cached. */
function parsedStreamingMarkdown(text: string, mode: RenderMode, { pieces, offset, open, label }: StreamEnd): React.ReactElement {
  markdownParseCount += 1
  const plugins = mode === "terminal" ? TERMINAL_REMARK_PLUGINS : RICH_REMARK_PLUGINS
  const draw = (open: boolean) => ReactMarkdown({
    remarkPlugins: [...(open ? [[remarkOpenEnd, { label }] as const] : []), remarkPlacedBreaks, ...plugins] as RemarkPluginsList,
    rehypePlugins: [[rehypeStreamFade, { pieces, offset }]],
    components: { ...COMPONENTS_BY_MODE[mode], ...streamPieceComponents(pieces) },
    urlTransform: markdownUrlTransform,
    children: text,
  })
  if (!open) return draw(false)
  try {
    return draw(true)
  } catch (error) {
    // It only makes open marks look closed: without it the marks show, and the chat stays.
    console.error("Could not complete the end of a streaming message", error)
    return draw(false)
  }
}

function parsedMarkdown(text: string, mode: RenderMode): React.ReactElement {
  const key = `${mode}\u0000${text}`
  const hit = parseCache.get(key)
  if (hit) {
    // Refresh recency (Map keeps insertion order)
    parseCache.delete(key)
    parseCache.set(key, hit)
    return hit.element
  }
  markdownParseCount += 1
  const element = ReactMarkdown({
    remarkPlugins: mode === "terminal" ? TERMINAL_REMARK_PLUGINS : RICH_REMARK_PLUGINS,
    components: COMPONENTS_BY_MODE[mode],
    urlTransform: markdownUrlTransform,
    children: text,
  })
  if (text.length <= PARSE_CACHE_MAX_CHARS / 4) {
    parseCache.set(key, { element, chars: text.length })
    parseCacheChars += text.length
    while (
      parseCache.size > PARSE_CACHE_MAX_ENTRIES ||
      parseCacheChars > PARSE_CACHE_MAX_CHARS
    ) {
      const oldest = parseCache.keys().next().value
      if (oldest === undefined) break
      parseCacheChars -= parseCache.get(oldest)?.chars ?? 0
      parseCache.delete(oldest)
    }
  }
  return element
}

const NO_PIECES: readonly StreamPiece[] = []

/**
 * One parsed text without a box of its own. Several in one `MarkdownFrame` look like one document.
 * `pieces` (streaming only) are the parts of the whole text still fading in; `offset` is where this
 * text starts in it.
 */
export function MarkdownPart({
  text,
  mode,
  pieces = NO_PIECES,
  offset = 0,
  open = false,
  label = false,
}: {
  text: string
  mode: RenderMode
  pieces?: readonly StreamPiece[]
  offset?: number
  /** More text is coming behind this. */
  open?: boolean
  /** It ends with a link's label. */
  label?: boolean
}): React.JSX.Element {
  // Parse only when the text or mode changes (TON-147). ReactMarkdown parses the whole
  // document on every render, and a Markdown re-renders whenever its parent or the entity
  // resolver context changes, which during a stream was every delta. The same element
  // makes React skip it; links and code blocks read the handlers context themselves.
  const tree = React.useMemo(
    () => (open || pieces.length > 0 ? parsedStreamingMarkdown(text, mode, { pieces, offset, open, label }) : parsedMarkdown(text, mode)),
    [text, mode, pieces, offset, open, label]
  )
  return <MarkdownSourceContext.Provider value={text}>{tree}</MarkdownSourceContext.Provider>
}

/** The box, type size and link handlers every rendered message shares. */
export function MarkdownFrame({
  mode = "minimal",
  className,
  onUrlClick,
  onFileClick,
  frameRef,
  children,
}: Omit<MarkdownProps, "children" | "id"> & {
  frameRef?: React.Ref<HTMLDivElement>
  children: React.ReactNode
}): React.JSX.Element {
  const resolveEntity = useMarkdownEntityResolver()
  const handlers = React.useMemo<MarkdownHandlersContextValue>(
    () => ({ onUrlClick, onFileClick, resolveEntity }),
    [onUrlClick, onFileClick, resolveEntity]
  )
  return (
    <div
      ref={frameRef}
      className={cn(
        "markdown-content break-words",
        mode === "full" ? "text-[14px] leading-[1.68]" : "text-[13.5px] leading-relaxed",
        className
      )}
    >
      <MarkdownHandlersContext.Provider value={handlers}>{children}</MarkdownHandlersContext.Provider>
    </div>
  )
}

export function Markdown({ children, mode = "minimal", ...frame }: MarkdownProps): React.JSX.Element {
  return (
    <MarkdownFrame mode={mode} {...frame}>
      <MarkdownPart text={children} mode={mode} />
    </MarkdownFrame>
  )
}

// Callbacks are compared too (TON-45): a re-render no longer re-parses, so a changed
// onUrlClick / onFileClick (e.g. once the thread's cwd loads) can reach the links cheaply.
export const MemoizedMarkdown = React.memo(Markdown)
MemoizedMarkdown.displayName = "MemoizedMarkdown"
