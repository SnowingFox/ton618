import type { NextConfig } from "next"
import { PHASE_DEVELOPMENT_SERVER } from "next/constants"
import { SERVER_FILE_MARK } from "@ton618/core/downloads/server-files"
import { securityHeaders } from "@ton618/ui/lib/security-headers"

/**
 * One domain for the landing pages and the product (ton618.ai-skills.sh):
 *
 *   /, /features            landing pages, app/(landing), server-rendered
 *   /new, /threads/:id, ... the product, app/(app)/[...slug], client-only Ton618WebApp
 *   /api/*, /ws/*, /gateway ton618-server (tunnel ingress in production; rewrites below in dev)
 *   /install.sh, /downloads/*  ton618-server, through pages/api/server-files where TON618_FILES_SERVER_URL is set
 *   /docs, /docs/*          308 to the docs site on its own domain (DOCS_URL)
 *
 * Env:
 *   DOCS_URL           docs origin. Default: http://localhost:5191 in `next dev`,
 *                      https://docs-ton618.ai-skills.sh otherwise.
 *   TON618_SERVER_URL  ton618-server origin to proxy /api, /ws and /gateway to. Default
 *                      http://127.0.0.1:8618 in `next dev`; unset in production, where the
 *                      tunnel routes those paths to the Go server before they reach Next.
 *   TON618_FILES_SERVER_URL  ton618-server origin for /install.sh and /downloads/* (proxy.ts). Read
 *                      when the site starts. Unset: /install.sh is the file in public/.
 */
export const SERVER_PATHS = ["/api", "/ws", "/gateway", "/sandbox-preview"] as const

const trimSlash = (url: string) => url.trim().replace(/\/+$/, "")

export default function config(phase: string): NextConfig {
  const dev = phase === PHASE_DEVELOPMENT_SERVER
  const docsUrl = trimSlash(
    process.env.DOCS_URL ||
      (dev ? "http://localhost:5191" : "https://docs-ton618.ai-skills.sh")
  )
  const serverUrl = trimSlash(
    process.env.TON618_SERVER_URL || (dev ? "http://127.0.0.1:8618" : "")
  )

  return {
    // The brand marks, starfield, and the whole app (core + views) come from the workspace
    // packages as TypeScript source.
    transpilePackages: ["@ton618/ui", "@ton618/core", "@ton618/views"],
    // The dev badge sits bottom-left, on top of the app's account menu.
    devIndicators: false,
    // Inlined for client and server code (lib/site.ts reads it).
    env: { DOCS_URL: docsUrl },
    // No `x-powered-by: Next.js` (review INF-12).
    poweredByHeader: false,
    experimental: {
      // Long-running API calls (uploads, turn starts) through the dev proxy.
      proxyTimeout: 10 * 60 * 1000,
    },
    // Browser caching (TON-93). Next already serves the content-hashed /_next/static/* (JS, CSS,
    // fonts) as "public, max-age=31536000, immutable"; this rule must leave /_next/ alone, since
    // a headers() entry would replace that. Every other response here keeps its URL across
    // deploys (the landing pages, the app shell, /icon.svg), so browsers revalidate it against
    // Next's ETag instead of trusting Next's default "s-maxage=31536000". That default let
    // Cloudflare keep a year-old document at the edge (e.g. /favicon.svg); no-cache keeps the
    // edge out of it. /api, /ws and /gateway set their own headers in ton618-server.
    //
    // Security headers (review INF-5, packages/ui/lib/security-headers.mjs) go on every response
    // Next serves, /_next/ included: they don't touch caching. /api, /ws and /gateway get the
    // same set from ton618-server (they never reach Next in production).
    async headers() {
      return [
        {
          source: "/((?!_next/|api/|ws/|gateway/|sandbox-preview/).*)",
          headers: [{ key: "Cache-Control", value: "no-cache" }],
        },
        {
          source: "/((?!sandbox-preview(?:/|$)).*)",
          headers: securityHeaders({ dev }),
        },
      ]
    },
    async redirects() {
      return [
        { source: "/docs", destination: `${docsUrl}/docs`, permanent: true },
        {
          source: "/docs/:path*",
          destination: `${docsUrl}/docs/:path*`,
          permanent: true,
        },
      ]
    },
    async rewrites() {
      // Before the files in public/, where another install.sh lies. Built into every site, and only
      // for requests that proxy.ts marked: it knows the setting of the running site (TON-515).
      const serverFiles = ["/install.sh", "/downloads", "/downloads/:path*"].map((source) => ({
        source,
        has: [{ type: "header" as const, key: SERVER_FILE_MARK }],
        destination: "/api/server-files",
      }))
      if (!serverUrl) return { beforeFiles: serverFiles }
      return {
        // beforeFiles: these must win over the app's catch-all route and the landing page.
        beforeFiles: [
          ...SERVER_PATHS.flatMap((p) => [
            { source: p, destination: `${serverUrl}${p}` },
            { source: `${p}/:path*`, destination: `${serverUrl}${p}/:path*` },
          ]),
          // Local-mode login link printed by ton618-server (`/?ls=<secret>`): the server sets
          // the ton618_ls cookie on this origin and redirects back to /.
          {
            source: "/",
            has: [{ type: "query", key: "ls" }],
            destination: `${serverUrl}/`,
          },
          ...serverFiles, // last: the /api rule above would take their destination
        ],
      }
    },
  }
}
