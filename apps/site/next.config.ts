import type { NextConfig } from "next"

// When the docs app runs as its own deployment, set DOCS_ORIGIN (for example
// https://docs.example.com or http://localhost:5191) and the marketing site
// proxies /docs to it, so `/docs` links work from one domain.
const docsOrigin = process.env.DOCS_ORIGIN?.replace(/\/$/, "")

const nextConfig: NextConfig = {
  // Brand marks, the starfield and the dither come straight from the
  // workspace UI package as TypeScript source.
  transpilePackages: ["@ton618/ui"],
  async rewrites() {
    if (!docsOrigin) return []
    return [
      { source: "/docs", destination: `${docsOrigin}/docs` },
      { source: "/docs/:path*", destination: `${docsOrigin}/docs/:path*` },
    ]
  },
}

export default nextConfig
