import { createMDX } from "fumadocs-mdx/next"

const withMDX = createMDX()

/** @type {import('next').NextConfig} */
const config = {
  reactStrictMode: true,
  // The pixel mark comes straight from the workspace UI package as TypeScript source.
  transpilePackages: ["@ton618/ui"],
  // Browser caching (TON-93): /_next/static/* stays Next's "public, max-age=31536000,
  // immutable" (content-hashed). Pages, llms.txt and the search API keep their URLs across
  // deploys, so browsers revalidate them (ETag) instead of Next's default "s-maxage=31536000",
  // which would let Cloudflare keep a stale page for a year.
  async headers() {
    return [
      {
        source: "/((?!_next/).*)",
        headers: [{ key: "Cache-Control", value: "no-cache" }],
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
