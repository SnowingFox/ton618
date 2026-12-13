export const GITHUB_URL = "https://github.com/SnowingFox/ton618"
export const RELEASES_URL = `${GITHUB_URL}/releases`
export const LATEST_RELEASE_URL = `${GITHUB_URL}/releases/latest`

/**
 * The published desktop release the download buttons link to. Bump it only after that release
 * is on GitHub with its assets, or the direct links 404 (artifact names follow
 * apps/desktop/electron-builder.yml: ton618-desktop-<version>-mac-<arch>.dmg).
 */
export const DESKTOP_RELEASE = "0.2.0"

export type MacArch = "arm64" | "x64"

/** Direct link to the macOS dmg for one architecture. */
export function macDownloadUrl(arch: MacArch, version = DESKTOP_RELEASE): string {
  return `${GITHUB_URL}/releases/download/v${version}/ton618-desktop-${version}-mac-${arch}.dmg`
}
export const LICENSE_URL = `${GITHUB_URL}/blob/main/LICENSE`
export const ISSUES_URL = `${GITHUB_URL}/issues`
/** Placeholder until the site has its own changelog page. */
export const CHANGELOG_URL = `${GITHUB_URL}/blob/main/CHANGELOG.md`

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
  { id: "machines", label: "Machines", blurb: "Cloud, SSH and your devices" },
  { id: "browser", label: "Embedded browser", blurb: "Agents click through your app" },
  { id: "models", label: "Models & routes", blurb: "Subscriptions, keys, gateways" },
  { id: "connectors", label: "Connectors", blurb: "GitHub, Lark and MCP" },
  { id: "cli", label: "ton CLI", blurb: "Everything, scriptable" },
  { id: "apps", label: "Desktop & phone", blurb: "Desktop, web and phone" },
] as const

/** Features with a page of their own under /features/<slug>. */
export const FEATURE_PAGES = [
  { slug: "threads", label: "Threads", blurb: "Plan, steer and review one agent's work" },
  { slug: "captains", label: "Captains & crew", blurb: "A lead agent runs the crew for you" },
  { slug: "machines", label: "Machines", blurb: "Laptop, SSH devboxes and cloud" },
] as const

export type FeaturePageSlug = (typeof FEATURE_PAGES)[number]["slug"]

export const NAV_LINKS = [
  { href: "/features", label: "Features" },
  { href: "/#how-it-works", label: "How it works" },
  { href: "/#open-source", label: "Self-host" },
] as const
