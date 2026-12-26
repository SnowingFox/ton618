import { readFileSync } from "node:fs"
import { homedir } from "node:os"
import path from "node:path"
import { NextResponse, type NextRequest } from "next/server"
import { isServerFile, SERVER_FILE_MARK, serverFileError, serverFilePath } from "@ton618/core/downloads/server-files"
import { badPathResponse, isDecodablePath } from "@ton618/ui/lib/bad-path"

/**
 * Three jobs:
 *
 * 1. Every environment, every path: a path with a malformed percent-escape answers 400 (review
 *    INF-7). Next's router would otherwise throw on it and answer 500 (Cloudflare shows 520).
 *
 * 2. Where TON618_FILES_SERVER_URL names the ton618-server: /install.sh and /downloads/* come from
 *    it (TON-515). This marks the request, because only here the setting of the running site counts;
 *    a rule in next.config.ts is fixed at build time. The rule there sends marked requests to
 *    pages/api/server-files. A rewrite from here would not do: with `--hostname 127.0.0.1` Next takes its
 *    own address for a foreign one and asks itself.
 *
 * 3. `next dev` only, /api and /ws: the bridge to a local ton618-server below.
 *
 * Dev-only bridge to a local ton618-server, mirroring the Vite proxy in apps/web/vite.config.ts.
 *
 * A local-mode server trusts the browser only with the local owner secret (the ton618_ls
 * cookie, or `Authorization: Bearer ton_ls_…`). The Vite dev proxy adds that header to /api
 * and /ws so `make dev-web` works without the login link; this does the same for `next dev`,
 * so the site, the app and the CLI share one local session. It also rewrites a same-host
 * Origin to the server's origin, which the server's WebSocket/CSRF origin check accepts.
 *
 * The bridge never runs in production: there the tunnel routes /api, /ws and /gateway straight to the
 * Go server, and the browser authenticates with its own session cookie.
 */
const DEV = process.env.NODE_ENV === "development"
const DEV_MOCK = /^(1|true|yes)$/i.test(process.env.TON618_DEV_MOCK?.trim() ?? "")
const SERVER_URL = (process.env.TON618_SERVER_URL || "http://127.0.0.1:8618").replace(/\/+$/, "")

function isLocalTarget(target: string): boolean {
  try {
    const host = new URL(target).hostname.replace(/^\[|\]$/g, "").toLowerCase()
    return host === "localhost" || host === "::1" || /^127\.\d+\.\d+\.\d+$/.test(host)
  } catch {
    return false
  }
}

/** Read per request: the server creates the file on first boot, possibly after Next started. */
function localSecret(): string | undefined {
  const configured = process.env.TON618_LOCAL_SECRET_FILE?.trim()
  const file = configured
    ? configured.replace(/^~(?=$|\/)/, homedir())
    : path.join(homedir(), ".ton618", "local-secret")
  try {
    const secret = readFileSync(file, "utf8").trim()
    return secret.startsWith("ton_ls_") ? secret : undefined
  } catch {
    return undefined
  }
}

/** The paths the dev bridge rewrites (the old matcher: /api/:path*, /ws/:path*). */
function isServerPath(pathname: string): boolean {
  return /^\/(api|ws)(\/|$)/.test(pathname)
}

/** The answer for a path of job 2, undefined for every other path. Only this function sets the mark. */
function serverFile(request: NextRequest): Response | undefined {
  const { pathname } = request.nextUrl
  const wanted = Boolean(process.env.TON618_FILES_SERVER_URL?.trim()) && isServerFile(pathname)
  if (!wanted && !request.headers.has(SERVER_FILE_MARK)) return undefined
  const headers = new Headers(request.headers)
  headers.delete(SERVER_FILE_MARK)
  if (wanted) {
    const file = serverFilePath(pathname)
    if (!file) return serverFileError(404, "no such file")
    headers.set(SERVER_FILE_MARK, file)
  }
  return NextResponse.next({ request: { headers } })
}

export function proxy(request: NextRequest) {
  if (!isDecodablePath(request.nextUrl.pathname)) return badPathResponse()
  const file = serverFile(request)
  if (file) return file
  if (!DEV || !isServerPath(request.nextUrl.pathname)) return NextResponse.next()

  const headers = new Headers(request.headers)
  let changed = false

  const origin = headers.get("origin")
  const host = headers.get("host")
  if (origin && host) {
    try {
      if (new URL(origin).host.toLowerCase() === host.toLowerCase()) {
        headers.set("origin", new URL(SERVER_URL).origin)
        changed = true
      }
    } catch {
      // Malformed Origin: leave it for the server to reject.
    }
  }

  if (!DEV_MOCK && isLocalTarget(SERVER_URL) && !headers.get("authorization")) {
    const secret = localSecret()
    if (secret) {
      headers.set("authorization", `Bearer ${secret}`)
      changed = true
    }
  }

  return changed ? NextResponse.next({ request: { headers } }) : NextResponse.next()
}
