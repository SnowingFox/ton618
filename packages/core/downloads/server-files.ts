/**
 * /install.sh and /downloads/* of ton618-server, served by the site (TON-515). In production the
 * tunnel sends these paths to the site, so the site fetches the files and streams them on.
 *
 * Not a Next rewrite: that one is fixed at build time, passes every header on, and turns
 * /downloads/%2e%2e/api/... into /api/... on the server.
 */

/** Names as releases use them. No escapes, and no name starts with a dot, so no path leaves /downloads. */
const DOWNLOAD = /^\/downloads(?:\/[A-Za-z0-9][A-Za-z0-9._+~-]*)+$/

/** The one page among the files. The server wants its slash, and Next takes it away. */
const DESKTOP_PAGE = "/downloads/desktop/"

const PASSED_ON = ["range", "if-range", "if-none-match", "if-modified-since"]
const PASSED_BACK = [
  "content-type", "content-length", "content-range", "accept-ranges", "content-disposition", "etag", "last-modified",
]

/**
 * no-store: a daemon keeps its name across releases, so a kept copy would not fit the new checksums.
 * no-transform: neither Next nor Cloudflare compresses, so length and ranges stay right.
 */
const CACHE = "no-store, no-transform"

/** How long the server may take to begin its answer. The file itself may take as long as it needs. */
const ANSWER_MS = 15_000

/** The site's proxy.ts puts the checked path into this header; a rule in next.config.ts then leads to pages/api/server-files. */
export const SERVER_FILE_MARK = "x-ton618-server-file"

/** Whether the server owns this path. */
export function isServerFile(pathname: string): boolean {
  return pathname === "/install.sh" || pathname === "/downloads" || pathname.startsWith("/downloads/")
}

/** The path to ask the server for, or undefined when it can't be a file of the server. */
export function serverFilePath(pathname: string): string | undefined {
  const path = pathname.replace(/\/$/, "")
  if (path === "/install.sh") return path
  if (path === "/downloads" || `${path}/` === DESKTOP_PAGE) return DESKTOP_PAGE
  return DOWNLOAD.test(path) ? path : undefined
}

/** Always text and always an error status: install.sh would save anything else as the program. */
export function serverFileError(status: number, message: string): Response {
  return new Response(`ton618: ${message}\n`, {
    status,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": CACHE },
  })
}

function originOf(server: string): string | undefined {
  try {
    const url = new URL(server.trim())
    return url.protocol === "http:" || url.protocol === "https:" ? url.origin : undefined
  } catch {
    return undefined
  }
}

// 503 and not 502: Cloudflare replaces a 502 with an HTML page of its own.
const away = () => serverFileError(503, "the download server can't be reached, try again in a minute")

/** Answers GET and HEAD for `pathname` with the file of the ton618-server at `server`. */
export async function serveServerFile(request: Request, pathname: string, server: string | undefined): Promise<Response> {
  const path = serverFilePath(pathname)
  if (!path || !server?.trim()) return serverFileError(404, "no such file")
  const origin = originOf(server)
  if (!origin) {
    console.error("downloads: TON618_FILES_SERVER_URL is not an http(s) address")
    return away()
  }

  // The server writes the script for each request: it has no HEAD, no parts and no length of its own.
  const script = path === "/install.sh"
  const head = request.method === "HEAD"
  const headers = new Headers({ "accept-encoding": "identity" })
  for (const name of script ? [] : PASSED_ON) {
    const value = request.headers.get(name)
    if (value) headers.set(name, value)
  }
  const slow = new AbortController()
  const timer = setTimeout(() => slow.abort(), ANSWER_MS)
  let answer: Response
  let whole: ArrayBuffer | undefined
  try {
    answer = await fetch(`${origin}${path}`, {
      method: head && !script ? "HEAD" : "GET",
      headers,
      redirect: "manual",
      cache: "no-store",
      signal: AbortSignal.any([request.signal, slow.signal]),
    })
    // Read to its end first: `curl | sh` would run the first half of a script that is cut off.
    if (script && answer.status === 200) whole = await answer.arrayBuffer()
  } catch (error) {
    if (!request.signal.aborted) console.error("downloads: the server did not answer:", error instanceof Error ? error.name : "unknown")
    return away()
  } finally {
    clearTimeout(timer)
  }

  const refuse = (response: Response) => {
    if (!whole) void answer.body?.cancel().catch(() => undefined)
    return response
  }
  if (answer.status === 404) return refuse(serverFileError(404, "no such file"))
  if (path === DESKTOP_PAGE && answer.status === 302) {
    // This server has no desktop builds: its page is the one on GitHub.
    const to = answer.headers.get("location") ?? ""
    if (!to.startsWith("https://github.com/")) return refuse(away())
    return refuse(new Response(null, { status: 302, headers: { Location: to, "Cache-Control": CACHE } }))
  }
  const isPage = /^text\/html\b/i.test(answer.headers.get("content-type") ?? "")
  if (![200, 206, 304, 416].includes(answer.status) || (isPage && path !== DESKTOP_PAGE)) {
    console.error(`downloads: the server answered ${answer.status}${isPage ? " with a page" : ""}`)
    return refuse(away())
  }

  const out = new Headers({ "Cache-Control": CACHE })
  for (const name of PASSED_BACK) {
    const value = answer.headers.get(name)
    if (value) out.set(name, value)
  }
  if (whole) out.set("Content-Length", String(whole.byteLength))
  return new Response(head || answer.status === 304 ? null : (whole ?? answer.body), { status: answer.status, headers: out })
}
