export const appName = "Galaxia"
export const docsRoute = "/docs"

export const gitConfig = {
  user: "SnowingFox",
  repo: "galaxia",
  branch: "main",
}

/** Where "Open galaxia" points: the hosted app (docs live on their own domain, docs-ton618.ai-skills.sh). */
export const APP_URL = "https://ton618.ai-skills.sh/new"

export const GITHUB_URL = `https://github.com/${gitConfig.user}/${gitConfig.repo}`

/** Path of a docs page's MDX source inside the monorepo, for "Edit on GitHub". */
export function sourcePath(pagePath: string): string {
  return `apps/docs/content/docs/${pagePath}`
}
