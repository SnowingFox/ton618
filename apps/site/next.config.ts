import type { NextConfig } from "next"

const nextConfig: NextConfig = {
  // Brand marks, the dot-grid loader and the quota meter come straight from
  // the workspace UI package as TypeScript source.
  transpilePackages: ["@ton618/ui"],
}

export default nextConfig
