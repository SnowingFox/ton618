import { defaultUrlTransform, type UrlTransform } from "react-markdown"

/** Maps an image `src` from Markdown to a URL the browser can load, or null to keep it as is. */
export type MarkdownImageResolver = (src: string) => string | null

const REMOTE_SRC_RE = /^(?:https?:|data:|blob:)/i
const DATA_IMAGE_RE = /^data:image\/[\w.+-]+[;,]/i
const ENTITY_HREF_RE = /^galaxia-entity:\/\/(?:pr|issue|thread)\//i

/**
 * True for an image `src` that names a file on the agent's machine: an absolute path,
 * `~/` path, `file://` URL, or a path relative to the thread's working directory.
 */
export function isLocalImageSrc(src: string | undefined | null): src is string {
  const s = (src ?? "").trim()
  if (!s || s.startsWith("//") || s.startsWith("#")) return false
  if (REMOTE_SRC_RE.test(s)) return false
  if (/^file:\/\//i.test(s)) return true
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

/** Builds the URL of the thread image endpoint that serves a local image file. */
export function threadImageUrl(apiBaseUrl: string, threadId: string, src: string): string {
  const base = apiBaseUrl.replace(/\/+$/, "")
  const params = new URLSearchParams({ path: localImagePath(src) })
  return `${base}/api/threads/${encodeURIComponent(threadId)}/image?${params.toString()}`
}

/**
 * react-markdown's default transform drops custom schemes. Keep `file:` and
 * `data:image/*` for image sources only (an `<img>` cannot run script), allow
 * internal `galaxia-entity://` links for `<a href>`, and use the default for the rest.
 */
export const markdownUrlTransform: UrlTransform = (url, key, node) => {
  if (key === "src" && node.tagName === "img") {
    const s = url.trim()
    if (/^file:\/\//i.test(s) || DATA_IMAGE_RE.test(s)) return s
  }
  if (key === "href" && node.tagName === "a") {
    const s = url.trim()
    if (ENTITY_HREF_RE.test(s)) return s
  }
  return defaultUrlTransform(url)
}
