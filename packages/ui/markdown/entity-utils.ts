/**
 * Inline entity tokenizer, URL encoding/decoding, and zero-dependency remark plugin
 * for PRs, issues, and threads inside Markdown text.
 */

/** `mention`: `@captain:name`, `@thread:TH-7`, `@issue:ENG-4`, `@person:ada` as a message holds them (TON-186). */
export type EntityTokenKind = "pr" | "issue" | "thread" | "mention"

export interface ParsedEntityRef {
  kind: EntityTokenKind
  /** Exact matched raw text as it appeared in Markdown. */
  raw: string
  /** Canonical identifier (`#123`, `repo#123`, `owner/repo#123`, `ENG-42`, `TH-7`, or thread id). */
  id: string
  owner?: string
  repo?: string
  number?: number
  url?: string
  prefix?: string
}

export type EntityTokenSegment =
  | { type: "text"; value: string }
  | { type: "entity"; ref: ParsedEntityRef }

export const ENTITY_SCHEME_PREFIX = "ton-entity://"

const EXCLUDED_ISSUE_PREFIXES = new Set([
  "TH",
  "UTF",
  "HTTP",
  "ISO",
  "SHA",
  "AES",
  "RFC",
  "CSS",
  "HTML",
  "JSON",
  "SQL",
  "API",
  "URL",
  "CPU",
  "GPU",
  "RAM",
  "DOM",
  "SVG",
  "PNG",
  "JPG",
  "PDF",
  "CLI",
  "SSH",
  "TLS",
  "SSL",
  "DNS",
  "TCP",
  "UDP",
  "JWT",
  "OIDC",
  "CORS",
  "CSRF",
  "XSS",
  "EOF",
  "TTY",
  "PID",
  "UID",
  "GID",
  "AMD",
  "ARM",
  "X86",
  "EC2",
  "S3",
  "GCP",
  "AWS",
  "IAM",
  "K8S",
  "V1",
  "V2",
])

const GITHUB_PR_URL_RE =
  /^https?:\/\/github\.com\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)\/pull\/(\d+)$/

const ENTITY_SCAN_RE = new RegExp(
  [
    // 1: Any http(s) URL (matched whole so non-PR URLs are skipped safely)
    `(https?:\\/\\/[^\\s<>"')]+)`,
    // 2: thread:<id>
    `(thread:([A-Za-z0-9_-]+(?:[.-][A-Za-z0-9_-]+)*))`,
    // 3: owner/repo#123
    `(([A-Za-z0-9][A-Za-z0-9_.-]*)\\/([A-Za-z0-9][A-Za-z0-9_.-]*)#(\\d+))`,
    // 4: repo#123
    `(([A-Za-z][A-Za-z0-9_.-]*)#(\\d+))`,
    // 5: #123
    `(#(\\d+))`,
    // 6: TH-123
    `(TH-(\\d+))`,
    // 7: ISSUE-123
    `(([A-Z][A-Z0-9]{1,7})-(\\d+))`,
    // 8: @captain:name (a typed mention)
    `(@(?:captain|thread|issue|person):[^\\s@,;()\\[\\]{}<>"'\`。，！？；：、…（）【】「」『』《》“”]+)`,
  ].join("|"),
  "g"
)

const PR_LEFT_BOUNDARY_RE = /^[\s([{"':;,]$/
const WORD_OR_DASH_RE = /^[A-Za-z0-9_-]$/
const WORD_RE = /^[A-Za-z0-9_]$/
const TRAILING_URL_PUNCT_RE = /[.,;:!?]+$/

/** Parse a bare GitHub pull request URL into a `ParsedEntityRef`, or `null`. */
export function parseGitHubPrUrl(url: string): ParsedEntityRef | null {
  const trimmed = url.trim()
  const m = GITHUB_PR_URL_RE.exec(trimmed)
  if (!m) return null
  const owner = m[1]!
  const repo = m[2]!
  const num = Number(m[3]!)
  if (!Number.isSafeInteger(num)) return null
  return {
    kind: "pr",
    raw: trimmed,
    id: `${owner}/${repo}#${num}`,
    owner,
    repo,
    number: num,
    url: trimmed,
  }
}

/** Parse a single exact entity token string into a `ParsedEntityRef`, or `null`. */
export function parseEntityToken(raw: string): ParsedEntityRef | null {
  const trimmed = raw.trim()
  if (!trimmed) return null

  const prUrl = parseGitHubPrUrl(trimmed)
  if (prUrl) return prUrl

  const ownerRepo = /^([A-Za-z0-9][A-Za-z0-9_.-]*)\/([A-Za-z0-9][A-Za-z0-9_.-]*)#(\d+)$/.exec(
    trimmed
  )
  if (ownerRepo) {
    const owner = ownerRepo[1]!
    const repo = ownerRepo[2]!
    const num = Number(ownerRepo[3]!)
    return { kind: "pr", raw: trimmed, id: `${owner}/${repo}#${num}`, owner, repo, number: num }
  }

  const repoPr = /^([A-Za-z][A-Za-z0-9_.-]*)#(\d+)$/.exec(trimmed)
  if (repoPr) {
    const repo = repoPr[1]!
    const num = Number(repoPr[2]!)
    return { kind: "pr", raw: trimmed, id: `${repo}#${num}`, repo, number: num }
  }

  const barePr = /^#(\d+)$/.exec(trimmed)
  if (barePr) {
    const num = Number(barePr[1]!)
    return { kind: "pr", raw: trimmed, id: `#${num}`, number: num }
  }

  if (/^@(captain|thread|issue|person):[^\s@]+$/.test(trimmed)) return { kind: "mention", raw: trimmed, id: trimmed }

  const thKey = /^TH-(\d+)$/.exec(trimmed)
  if (thKey) {
    return { kind: "thread", raw: trimmed, id: trimmed }
  }

  const threadPrefixed = /^thread:([A-Za-z0-9_-]+(?:[.-][A-Za-z0-9_-]+)*)$/.exec(trimmed)
  if (threadPrefixed) {
    return { kind: "thread", raw: trimmed, id: threadPrefixed[1]! }
  }

  const issue = /^([A-Z][A-Z0-9]{1,7})-(\d+)$/.exec(trimmed)
  if (issue) {
    const prefix = issue[1]!
    if (EXCLUDED_ISSUE_PREFIXES.has(prefix)) return null
    return {
      kind: "issue",
      raw: trimmed,
      id: trimmed,
      prefix,
      number: Number(issue[2]!),
    }
  }

  return null
}

/** Build the internal `ton-entity://<kind>/<encoded-raw>` href for a parsed entity. */
export function buildEntityHref(ref: ParsedEntityRef): string {
  return `${ENTITY_SCHEME_PREFIX}${ref.kind}/${encodeURIComponent(ref.raw)}`
}

/** Decode a `ton-entity://<kind>/<encoded-raw>` href back into a `ParsedEntityRef`. */
export function parseEntityHref(href: string): ParsedEntityRef | null {
  const match = /^ton-entity:\/\/(pr|issue|thread|mention)\/(.+)$/i.exec(href.trim())
  if (!match) return null
  const kind = match[1]!.toLowerCase() as EntityTokenKind
  let raw: string
  try {
    raw = decodeURIComponent(match[2]!)
  } catch {
    return null
  }
  const parsed = parseEntityToken(raw)
  if (!parsed || parsed.kind !== kind) return null
  return parsed
}

/**
 * Split a plain text string into plain-text and recognized inline entity segments.
 */
export function tokenizeEntities(text: string): EntityTokenSegment[] {
  if (!text) return []

  const segments: EntityTokenSegment[] = []
  let cursor = 0
  ENTITY_SCAN_RE.lastIndex = 0

  let match: RegExpExecArray | null
  while ((match = ENTITY_SCAN_RE.exec(text)) !== null) {
    const matchStart = match.index
    const fullMatch = match[0]
    const matchEnd = matchStart + fullMatch.length
    const prevChar = matchStart > 0 ? text[matchStart - 1]! : ""
    const nextChar = matchEnd < text.length ? text[matchEnd]! : ""

    let ref: ParsedEntityRef | null = null
    let effectiveEnd = matchEnd

    if (match[1] !== undefined) {
      // Branch 1: http(s) URL
      const strippedUrl = match[1].replace(TRAILING_URL_PUNCT_RE, "")
      const candidate = parseGitHubPrUrl(strippedUrl)
      if (candidate && (!prevChar || !WORD_RE.test(prevChar))) {
        ref = candidate
        effectiveEnd = matchStart + strippedUrl.length
      }
    } else if (match[2] !== undefined) {
      // Branch 2: thread:<id>
      const validLeft = !prevChar || (!WORD_OR_DASH_RE.test(prevChar) && prevChar !== ":")
      const validRight = !nextChar || !WORD_OR_DASH_RE.test(nextChar)
      if (validLeft && validRight) {
        ref = { kind: "thread", raw: match[2], id: match[3]! }
      }
    } else if (match[4] !== undefined) {
      // Branch 3: owner/repo#123
      const validLeft = !prevChar || PR_LEFT_BOUNDARY_RE.test(prevChar)
      const validRight = !nextChar || !WORD_RE.test(nextChar)
      if (validLeft && validRight) {
        const owner = match[5]!
        const repo = match[6]!
        const num = Number(match[7]!)
        ref = {
          kind: "pr",
          raw: match[4],
          id: `${owner}/${repo}#${num}`,
          owner,
          repo,
          number: num,
        }
      }
    } else if (match[8] !== undefined) {
      // Branch 4: repo#123
      const validLeft = !prevChar || PR_LEFT_BOUNDARY_RE.test(prevChar)
      const validRight = !nextChar || !WORD_RE.test(nextChar)
      if (validLeft && validRight) {
        const repo = match[9]!
        const num = Number(match[10]!)
        ref = {
          kind: "pr",
          raw: match[8],
          id: `${repo}#${num}`,
          repo,
          number: num,
        }
      }
    } else if (match[11] !== undefined) {
      // Branch 5: #123
      const validLeft = !prevChar || PR_LEFT_BOUNDARY_RE.test(prevChar)
      const validRight = !nextChar || !WORD_RE.test(nextChar)
      if (validLeft && validRight) {
        const num = Number(match[12]!)
        ref = { kind: "pr", raw: match[11], id: `#${num}`, number: num }
      }
    } else if (match[13] !== undefined) {
      // Branch 6: TH-123
      const validLeft = !prevChar || !WORD_OR_DASH_RE.test(prevChar)
      const validRight = !nextChar || !WORD_OR_DASH_RE.test(nextChar)
      if (validLeft && validRight) {
        ref = { kind: "thread", raw: match[13], id: match[13] }
      }
    } else if (match[15] !== undefined) {
      // Branch 7: [A-Z][A-Z0-9]{1,7}-\d+
      const prefix = match[16]!
      const validLeft = !prevChar || !WORD_OR_DASH_RE.test(prevChar)
      const validRight = !nextChar || !WORD_OR_DASH_RE.test(nextChar)
      if (validLeft && validRight && !EXCLUDED_ISSUE_PREFIXES.has(prefix)) {
        ref = {
          kind: "issue",
          raw: match[15],
          id: match[15],
          prefix,
          number: Number(match[17]!),
        }
      }
    }

    if (match[18] !== undefined && (!prevChar || !/[\w.+-]/.test(prevChar))) {
      const raw = match[18].replace(/[.!?:]+$/, "")
      effectiveEnd = matchStart + raw.length
      ref = { kind: "mention", raw, id: raw }
    }

    if (!ref) continue

    if (matchStart > cursor) {
      segments.push({ type: "text", value: text.slice(cursor, matchStart) })
    }
    segments.push({ type: "entity", ref })
    cursor = effectiveEnd
    ENTITY_SCAN_RE.lastIndex = effectiveEnd
  }

  if (cursor < text.length) {
    segments.push({ type: "text", value: text.slice(cursor) })
  }

  return segments
}

/* ── Zero-dependency remark plugin ──────────────────────────────────────── */

interface MdastNode {
  type: string
  value?: string
  url?: string
  children?: MdastNode[]
  data?: { hProperties?: Record<string, unknown> }
}

/**
 * hast property set on entity links made from inline code, so an entity that does not
 * resolve falls back to inline code (not plain text). Rendered as `data-entity-code`.
 */
export const ENTITY_FROM_CODE_PROPERTY = "dataEntityCode"
export const ENTITY_FROM_CODE_ATTR = "data-entity-code"

const SKIP_MDAST_TYPES = new Set([
  "code",
  "inlineCode",
  "link",
  "linkReference",
  "image",
  "html",
])

/**
 * Inline code whose whole (trimmed) value is exactly one entity token (`SKI-5`, `TH-12`,
 * `repo#42`, a GitHub PR URL) becomes an entity link, since agents often wrap codes in
 * backticks. Anything else in inline code (a partial match, `UTF-8`) stays code.
 */
function inlineCodeEntityLink(node: MdastNode): MdastNode | null {
  if (node.type !== "inlineCode" || typeof node.value !== "string") return null
  const value = node.value.trim()
  if (!value || /\s/.test(value)) return null
  const ref = parseEntityToken(value)
  if (!ref || ref.kind === "mention") return null
  return {
    type: "link",
    url: buildEntityHref(ref),
    children: [{ type: "text", value: ref.raw }],
    data: { hProperties: { [ENTITY_FROM_CODE_PROPERTY]: "true" } },
  }
}

function transformMdastNode(node: MdastNode): void {
  if (!node || typeof node !== "object") return
  if (SKIP_MDAST_TYPES.has(node.type)) return
  if (!Array.isArray(node.children) || node.children.length === 0) return

  let changed = false
  const nextChildren: MdastNode[] = []

  for (const child of node.children) {
    if (child.type === "text" && typeof child.value === "string") {
      const segments = tokenizeEntities(child.value)
      const hasEntity = segments.some((seg) => seg.type === "entity")
      if (!hasEntity) {
        nextChildren.push(child)
      } else {
        changed = true
        for (const seg of segments) {
          if (seg.type === "text") {
            nextChildren.push({ type: "text", value: seg.value })
          } else {
            nextChildren.push({
              type: "link",
              url: buildEntityHref(seg.ref),
              children: [{ type: "text", value: seg.ref.raw }],
            })
          }
        }
      }
    } else if (child.type === "inlineCode") {
      const link = inlineCodeEntityLink(child)
      if (link) {
        changed = true
        nextChildren.push(link)
      } else {
        nextChildren.push(child)
      }
    } else {
      transformMdastNode(child)
      nextChildren.push(child)
    }
  }

  if (changed) {
    node.children = nextChildren
  }
}

/**
 * Remark plugin that rewrites inline PR, issue, and thread references in text
 * nodes into `ton-entity://<kind>/<encoded-raw>` links while skipping code,
 * link, linkReference, image, and html nodes. Inline code is rewritten only when
 * its whole value is a single entity token.
 */
export function remarkInlineEntities(): (tree: MdastNode) => void {
  return (tree: MdastNode) => {
    transformMdastNode(tree)
  }
}
