import { createMDX } from "fumadocs-mdx/next"

const withMDX = createMDX()

/** @type {import('next').NextConfig} */
const config = {
  reactStrictMode: true,
  // The pixel mark comes straight from the workspace UI package as TypeScript source.
  transpilePackages: ["@ton618/ui"],
  async rewrites() {
    return [
      { source: "/docs/:path*.md", destination: "/llms.mdx/docs/:path*.md" },
    ]
  },
}

export default withMDX(config)
