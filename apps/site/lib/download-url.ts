import { GITHUB_URL } from "./site"

const PINNED_GITHUB_PREFIX = `${GITHUB_URL.toLowerCase()}/releases/`

function hasPathTraversal(raw: string, pathname: string): boolean {
  const lower = raw.toLowerCase()
  return (
    pathname.includes("..") ||
    lower.includes("..") ||
    lower.includes("%2e") ||
    lower.includes("%2f") ||
    lower.includes("%5c") ||
    raw.includes("\\")
  )
}

/**
 * Pin desktop download URLs returned by GET /api/desktop/download (TON-297):
 * only same-origin `/downloads/...` paths or official SnowingFox/ton618 GitHub release URLs
 * are accepted; poisoned origins, arbitrary GitHub repos, and non-http(s) URLs are rejected.
 */
export function pinSiteDownloadUrl(raw: unknown, pageOrigin: string): string | null {
  if (typeof raw !== "string") return null
  const trimmed = raw.trim()
  if (!trimmed) return null
  let expected: URL
  try {
    expected = new URL(pageOrigin)
  } catch {
    return null
  }
  if (expected.protocol !== "https:" && expected.protocol !== "http:") return null
  let parsed: URL
  try {
    parsed = new URL(trimmed, expected.origin)
  } catch {
    return null
  }
  if (parsed.username || parsed.password) return null
  if (hasPathTraversal(trimmed, parsed.pathname)) return null

  if (
    parsed.origin === expected.origin &&
    parsed.protocol === expected.protocol &&
    parsed.pathname.startsWith("/downloads/")
  ) {
    return parsed.href
  }
  if (
    parsed.origin === "https://github.com" &&
    parsed.port === "" &&
    `${parsed.origin}${parsed.pathname}`.toLowerCase().startsWith(PINNED_GITHUB_PREFIX)
  ) {
    return parsed.href
  }
  return null
}
