import { defaultUrlTransform, type UrlTransform } from "react-markdown"

/** Maps an image `src` from Markdown to a URL the browser can load, or null to keep it as is. */
export type MarkdownImageResolver = (src: string) => string | null

const REMOTE_SRC_RE = /^(?:https?:|data:|blob:)/i
const DATA_IMAGE_RE = /^data:image\/[\w.+-]+[;,]/i
const ENTITY_HREF_RE = /^ton-entity:\/\/(?:pr|issue|thread|mention)\//i
const DRIVE_SCHEME_RE = /^drive:\/\//i
const SERVER_ASSET_PATH_RE = /^\/api\/(?:drive|attachments)\//

/**
 * True for a root-relative Ton618 server asset URL (`/api/drive/...` or `/api/attachments/...`).
 * These resolve directly against `apiBaseUrl` rather than through `/api/threads/{id}/image`.
 */
export function isServerAssetSrc(src: string | undefined | null): boolean {
  const s = (src ?? "").trim()
  return SERVER_ASSET_PATH_RE.test(s)
}

export interface ParsedDriveFileHref {
  captainId: string
  path: string
  version?: number
  sha?: string
  download?: boolean
}

/**
 * Parse a Captain Drive file link (`/api/drive/<captainId>/files/<path>[?v=N&sha=...&download=1]`),
 * returning the decoded captainId, canonical path, and optional version/digest/download parameters,
 * or null for any other URL.
 */
export function parseDriveFileHref(href: string | undefined | null): ParsedDriveFileHref | null {
  const raw = (href ?? "").trim()
  if (!raw) return null
  let pathname = raw
  let search = ""
  if (/^https?:\/\//i.test(raw)) {
    try {
      const parsed = new URL(raw)
      pathname = parsed.pathname
      search = parsed.search
    } catch {
      return null
    }
  } else {
    const h = pathname.indexOf("#")
    if (h >= 0) pathname = pathname.slice(0, h)
    const q = pathname.indexOf("?")
    if (q >= 0) {
      search = pathname.slice(q)
      pathname = pathname.slice(0, q)
    }
  }
  const m = /^\/api\/drive\/([^/]+)\/files\/(.+)$/.exec(pathname)
  if (!m) return null
  try {
    const captainId = decodeURIComponent(m[1]!)
    const path = m[2]!
      .split("/")
      .filter(Boolean)
      .map((s) => decodeURIComponent(s))
      .join("/")
    if (!captainId || !path) return null
    const out: ParsedDriveFileHref = { captainId, path }
    if (search) {
      const params = new URLSearchParams(search)
      const rawV = params.get("v")?.trim()
      if (rawV && /^\d+$/.test(rawV)) {
        const v = Number.parseInt(rawV, 10)
        if (Number.isSafeInteger(v) && v > 0) {
          out.version = v
        }
      }
      const rawSha = params.get("sha")?.trim()
      if (rawSha) out.sha = rawSha
      const rawDl = params.get("download")?.trim()
      if (rawDl === "1" || rawDl === "true") out.download = true
    }
    return out
  } catch {
    return null
  }
}

/**
 * True for an image `src` that needs resolution by `MarkdownImageResolver`:
 * a local file path, `file://` URL, `drive://` path, or `/api/drive/...` server asset path.
 */
export function isLocalImageSrc(src: string | undefined | null): src is string {
  const s = (src ?? "").trim()
  if (!s || s.startsWith("//") || s.startsWith("#")) return false
  if (REMOTE_SRC_RE.test(s)) return false
  if (/^file:\/\//i.test(s) || DRIVE_SCHEME_RE.test(s)) return true
  // Any other URL scheme (javascript:, mailto:, ...) is not a file path.
  return !/^[a-z][a-z\d+.-]*:/i.test(s)
}

/**
 * The file path for a local image `src`. Markdown percent-encodes spaces and non-ASCII
 * characters in URLs, so this decodes them back and strips any `file://` prefix.
 */
export function localImagePath(src: string): string {
  let p = src.trim().replace(/^file:\/\//i, "")
  try {
    p = decodeURI(p)
  } catch {
    // Not valid percent-encoding; use the raw path.
  }
  return p
}

/**
 * Builds the loadable URL for an image `src` inside a thread transcript:
 *   - `/api/drive/...` or `/api/attachments/...` resolves directly against `apiBaseUrl`;
 *   - `drive://<path>` resolves against `captainId`'s Drive when `captainId` is known;
 *   - local filesystem paths resolve through `/api/threads/{threadId}/image?path=...`.
 */
export function threadImageUrl(
  apiBaseUrl: string,
  threadId: string,
  src: string,
  captainId?: string | null,
): string {
  const base = apiBaseUrl.replace(/\/+$/, "")
  const trimmed = src.trim()
  if (isServerAssetSrc(trimmed)) {
    return `${base}${trimmed}`
  }
  if (DRIVE_SCHEME_RE.test(trimmed) && captainId?.trim()) {
    let rel = trimmed.replace(DRIVE_SCHEME_RE, "").replace(/^\/+/, "")
    try {
      rel = decodeURI(rel)
    } catch {
      // Keep raw relative path
    }
    const segs = rel
      .split("/")
      .filter(Boolean)
      .map((s) => encodeURIComponent(s))
      .join("/")
    return `${base}/api/drive/${encodeURIComponent(captainId.trim())}/files/${segs}`
  }
  const params = new URLSearchParams({ path: localImagePath(trimmed) })
  return `${base}/api/threads/${encodeURIComponent(threadId)}/image?${params.toString()}`
}

/**
 * react-markdown's default transform drops custom schemes. Keep `file:`, `drive:`, and
 * `data:image/*` for image sources only (an `<img>` cannot run script), allow
 * internal `ton-entity://` links for `<a href>`, and use the default for the rest.
 */
export const markdownUrlTransform: UrlTransform = (url, key, node) => {
  if (key === "src" && node.tagName === "img") {
    const s = url.trim()
    if (/^file:\/\//i.test(s) || DRIVE_SCHEME_RE.test(s) || DATA_IMAGE_RE.test(s)) return s
  }
  if (key === "href" && node.tagName === "a") {
    const s = url.trim()
    if (ENTITY_HREF_RE.test(s)) return s
  }
  return defaultUrlTransform(url)
}
