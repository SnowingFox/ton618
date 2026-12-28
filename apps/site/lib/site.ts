/** The repository. Every link on the site uses this address. */
export const REPO_URL = "https://github.com/universeio/ton618"
/**
 * The repository's earlier address, which GitHub redirects. Only lib/download-url.ts uses it: the server's
 * release links (DefaultDesktopReleaseRepo) still carry it, and other addresses are refused there.
 */
export const GITHUB_URL = "https://github.com/SnowingFox/ton618"
export const RELEASES_URL = `${REPO_URL}/releases`
export const LATEST_RELEASE_URL = `${REPO_URL}/releases/latest`

/**
 * The download buttons ask the server on this same origin (GET /api/desktop/download, TON-190)
 * which build to offer; there is no version here. Until it answers (and if it can't), they link
 * the latest release page, which always lists every package.
 */
export const DESKTOP_DOWNLOAD_API = "/api/desktop/download"

export type MacArch = "arm64" | "x64"
export const LICENSE_URL = `${REPO_URL}/blob/main/LICENSE`
export const ISSUES_URL = `${REPO_URL}/issues`
/** Placeholder until the site has its own changelog page. */
export const CHANGELOG_URL = `${REPO_URL}/blob/main/CHANGELOG.md`

/**
 * The docs site lives on its own domain (apps/docs, Fumadocs, served under /docs there).
 * next.config.ts resolves DOCS_URL (env, default https://docs-ton618.ai-skills.sh, or the local
 * docs app at http://localhost:5191 in `next dev`) and inlines it; /docs on this domain 308s
 * there too.
 */
export const DOCS_ORIGIN = (process.env.DOCS_URL || "https://docs-ton618.ai-skills.sh").replace(
  /\/+$/,
  ""
)
/** `NEXT_PUBLIC_DOCS_URL` (a full docs URL, e.g. http://localhost:5191/docs) still overrides it. */
export const DOCS_URL = (process.env.NEXT_PUBLIC_DOCS_URL || `${DOCS_ORIGIN}/docs`).replace(
  /\/+$/,
  ""
)

export function docs(path = ""): string {
  return path ? `${DOCS_URL}/${path.replace(/^\//, "")}` : DOCS_URL
}

/** The product's start page, on this same domain. */
export const APP_URL = "/new"
/** The app's own sign-in page (same origin, same session cookie). */
export const SIGNIN_URL = "/signin?return=%2Fnew"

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
  { id: "machines", label: "Devices & Cloud", blurb: "Your computers, SSH, sandboxes" },
  { id: "browser", label: "Embedded browser", blurb: "Agents click through your app" },
  { id: "models", label: "Models & routes", blurb: "Subscriptions, keys, Official" },
  { id: "connectors", label: "Connectors", blurb: "Lark, GitHub and MCP" },
  { id: "cli", label: "ton CLI", blurb: "For scripts and for agents" },
  { id: "apps", label: "Desktop & phone", blurb: "Desktop, web and phone" },
] as const

/** Features with a page of their own under /features/<slug>. */
export const FEATURE_PAGES = [
  { slug: "threads", label: "Threads", blurb: "Plan, steer and review one agent's work" },
  { slug: "captains", label: "Captains & crew", blurb: "A lead agent runs the crew for you" },
  { slug: "machines", label: "Devices & Cloud", blurb: "Your computers, SSH hosts and sandboxes" },
] as const

export type FeaturePageSlug = (typeof FEATURE_PAGES)[number]["slug"]

export const NAV_LINKS = [
  { href: "/features", label: "Features" },
  { href: "/#how-it-works", label: "How it works" },
  { href: "/#open-source", label: "Self-host" },
] as const
