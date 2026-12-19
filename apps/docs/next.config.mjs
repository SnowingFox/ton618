import { createMDX } from "fumadocs-mdx/next"
import { securityHeaders } from "@galaxia/ui/lib/security-headers"

const withMDX = createMDX()

// `next dev` (like fumadocs-mdx itself, which reads the same variable).
const dev = process.env.NODE_ENV === "development"

/** @type {import('next').NextConfig} */
const config = {
  reactStrictMode: true,
  // No `x-powered-by: Next.js` (review INF-12).
  poweredByHeader: false,
  // The pixel mark comes straight from the workspace UI package as TypeScript source.
  transpilePackages: ["@galaxia/ui"],
  // Browser caching (TON-93): /_next/static/* stays Next's "public, max-age=31536000,
  // immutable" (content-hashed). Pages, llms.txt and the search API keep their URLs across
  // deploys, so browsers revalidate them (ETag) instead of Next's default "s-maxage=31536000",
  // which would let Cloudflare keep a stale page for a year.
  // Security headers (review INF-5, packages/ui/lib/security-headers.mjs) on every response.
  async headers() {
    return [
      {
        source: "/((?!_next/).*)",
        headers: [{ key: "Cache-Control", value: "no-cache" }],
      },
      {
        source: "/:path*",
        headers: securityHeaders({ dev }),
      },
    ]
  },
  async rewrites() {
    return [
      { source: "/docs/:path*.md", destination: "/llms.mdx/docs/:path*.md" },
    ]
  },
}

export default withMDX(config)
