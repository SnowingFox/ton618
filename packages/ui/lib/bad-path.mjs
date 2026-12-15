// Malformed percent-escapes in the request path (review INF-7): `/features/%E0%A4%A` used to
// throw inside Next's router and answer 500 (Cloudflare 520). The site and docs proxies answer
// 400 instead. Plain ESM so proxy.ts in both apps can share it.

/**
 * Whether a raw URL path (still percent-encoded) decodes cleanly.
 *
 * @param {string} pathname
 * @returns {boolean}
 */
export function isDecodablePath(pathname) {
  try {
    decodeURIComponent(pathname)
    return true
  } catch {
    return false
  }
}

/** The 400 answer for an undecodable path: plain text, never cached. */
export function badPathResponse() {
  return new Response("Bad Request: the URL path has an invalid percent-escape.\n", {
    status: 400,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" },
  })
}
