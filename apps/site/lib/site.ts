export const GITHUB_URL = "https://github.com/SnowingFox/ton618"
export const RELEASES_URL = `${GITHUB_URL}/releases`
export const LICENSE_URL = `${GITHUB_URL}/blob/main/LICENSE`
export const ISSUES_URL = `${GITHUB_URL}/issues`
/** Placeholder until the site has its own changelog page. */
export const CHANGELOG_URL = `${GITHUB_URL}/commits/main`

/**
 * Where the docs live. The Fumadocs app (apps/docs) has its own domain,
 * docs-ton618.ai-skills.sh, and serves every page under `/docs`; the site links
 * there directly. Set `NEXT_PUBLIC_DOCS_URL` to point at another docs host
 * (for example http://localhost:5191/docs in development).
 */
export const DOCS_URL = (
  process.env.NEXT_PUBLIC_DOCS_URL ?? "https://docs-ton618.ai-skills.sh/docs"
).replace(/\/$/, "")

export function docs(path = ""): string {
  return path ? `${DOCS_URL}/${path.replace(/^\//, "")}` : DOCS_URL
}

export type FeatureLink = {
  id: string
  label: string
  blurb: string
}

/** Every section on /features, in page order. The header dropdown reads this. */
export const FEATURES: readonly FeatureLink[] = [
  { id: "threads", label: "Threads & plan mode", blurb: "Plan first, steer mid-turn" },
  { id: "subagents", label: "Subagents", blurb: "Watch every Task it spawns" },
  { id: "captains", label: "Captains & crew", blurb: "A lead agent runs the crew" },
  { id: "fleet", label: "Fleet", blurb: "Every thread, sorted by state" },
  { id: "issues", label: "Native issues", blurb: "A tracker agents can update" },
  { id: "pull-requests", label: "PRs & stacked diffs", blurb: "Review, open, restack" },
  { id: "machines", label: "Machines", blurb: "Cloud, SSH and your devices" },
  { id: "browser", label: "Embedded browser", blurb: "Agents click through your app" },
  { id: "models", label: "Models & routes", blurb: "Subscriptions, keys, gateways" },
  { id: "connectors", label: "Connectors", blurb: "GitHub, Lark and MCP" },
  { id: "cli", label: "ton CLI", blurb: "Everything, scriptable" },
  { id: "apps", label: "Desktop & phone", blurb: "Desktop, web and phone" },
] as const

export const NAV_LINKS = [
  { href: "/features", label: "Features" },
  { href: "/#how-it-works", label: "How it works" },
  { href: "/#open-source", label: "Self-host" },
] as const
