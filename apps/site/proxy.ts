import { readFileSync } from "node:fs"
import { homedir } from "node:os"
import path from "node:path"
import { NextResponse, type NextRequest } from "next/server"
import { badPathResponse, isDecodablePath } from "@galaxia/ui/lib/bad-path"

/**
 * Two jobs:
 *
 * 1. Every environment, every path: a path with a malformed percent-escape answers 400 (review
 *    INF-7). Next's router would otherwise throw on it and answer 500 (Cloudflare shows 520).
 *
 * 2. `next dev` only, /api and /ws: the bridge to a local galaxia-server below.
 *
 * Dev-only bridge to a local galaxia-server, mirroring the Vite proxy in apps/web/vite.config.ts.
 *
 * A local-mode server trusts the browser only with the local owner secret (the galaxia_ls
 * cookie, or `Authorization: Bearer galaxia_ls_…`). The Vite dev proxy adds that header to /api
 * and /ws so `make dev-web` works without the login link; this does the same for `next dev`,
 * so the site, the app and the CLI share one local session. It also rewrites a same-host
 * Origin to the server's origin, which the server's WebSocket/CSRF origin check accepts.
 *
 * Never runs in production: there the tunnel routes /api, /ws and /gateway straight to the
 * Go server, and the browser authenticates with its own session cookie.
 */
const DEV = process.env.NODE_ENV === "development"
// TON-187: the TON618_* names are still read as a fallback (GALAXIA_* wins when both are set).
const DEV_MOCK = /^(1|true|yes)$/i.test((process.env.GALAXIA_DEV_MOCK ?? process.env.TON618_DEV_MOCK)?.trim() ?? "")
const SERVER_URL = (process.env.GALAXIA_SERVER_URL || process.env.TON618_SERVER_URL || "http://127.0.0.1:8618").replace(/\/+$/, "")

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
  const configured =
    process.env.GALAXIA_LOCAL_SECRET_FILE?.trim() || process.env.TON618_LOCAL_SECRET_FILE?.trim()
  const files = configured
    ? [configured.replace(/^~(?=$|\/)/, homedir())]
    : [path.join(homedir(), ".galaxia", "local-secret"), path.join(homedir(), ".ton618", "local-secret")]
  for (const file of files) {
    try {
      const secret = readFileSync(file, "utf8").trim()
      // Secrets minted before TON-187 start with ton_ls_: still accepted.
      if (secret.startsWith("galaxia_ls_") || secret.startsWith("ton_ls_")) return secret
    } catch {
      // try the next location
    }
  }
  return undefined
}

/** The paths the dev bridge rewrites (the old matcher: /api/:path*, /ws/:path*). */
function isServerPath(pathname: string): boolean {
  return /^\/(api|ws)(\/|$)/.test(pathname)
}

export function proxy(request: NextRequest) {
  if (!isDecodablePath(request.nextUrl.pathname)) return badPathResponse()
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
