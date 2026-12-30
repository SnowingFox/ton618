import type { BillingMode } from "@ton618/core";
import {
  integrationAt,
  integrationMovedTo,
  integrationPath,
  integrationsOf,
  integrationSearchRows,
  type ShownIntegrations,
} from "./integrations/settings-integrations";

/** Whose settings a page has: the person's own in every organization, or those of the organization that is open. */
export type SettingsScope = "account" | "workspace";

/** The one list of Settings. The first group has no label. */
export const SETTINGS_GROUPS = [
  { id: "own", label: "" },
  { id: "organization", label: "Organization" },
  { id: "system", label: "System" },
] as const;

export type SettingsGroupId = (typeof SETTINGS_GROUPS)[number]["id"];

interface SettingsRow {
  title: string;
  keywords: readonly string[];
  path?: string;
  /** Only on a site with ads. */
  needsAds?: boolean;
  /** Only on a server where plans and limits hold. */
  needsLimits?: boolean;
  /** Only for the owners and admins of the organization. */
  adminOnly?: boolean;
}

export interface SettingsPageEntry {
  slug: string;
  path: string;
  group: SettingsGroupId;
  /** Pages of the organization start again when another one is opened. */
  scope: SettingsScope;
  /** One word, no "&". */
  title: string;
  /** The title on the page and on a desktop tab, where "General" alone would not say enough. */
  heading?: string;
  /** What the search finds on the page. A function where it depends on the integrations that are shown. */
  rows: readonly SettingsRow[] | ((integrations?: ShownIntegrations) => readonly SettingsRow[]);
}

export const SETTINGS_PAGES: readonly SettingsPageEntry[] = [
  {
    slug: "general",
    path: "/settings/general",
    group: "own",
    scope: "account",
    title: "General",
    rows: [
      { title: "Harness", keywords: ["claude", "codex", "opencode", "agent", "default"] },
      { title: "Reasoning", keywords: ["effort", "thinking", "high", "max"] },
      { title: "Send with Enter", keywords: ["enter", "submit", "composer", "keyboard"] },
      { title: "Model list", keywords: ["route", "provider", "group", "model picker"] },
      { title: "Welcome suggestions", keywords: ["pills", "home", "onboarding"] },
      { title: "Ads above the message box", keywords: ["ads", "advertising", "sponsored", "sample ad", "composer"], needsAds: true },
    ],
  },
  {
    slug: "appearance",
    path: "/settings/appearance",
    group: "own",
    scope: "account",
    title: "Appearance",
    rows: [
      { title: "Theme", keywords: ["light", "dark", "system", "night", "mode"] },
      { title: "Code size", keywords: ["mono", "font", "size", "terminal", "px"] },
      { title: "Diff layout", keywords: ["unified", "split", "side by side", "patch", "diff view"] },
      { title: "Diff colors", keywords: ["red", "green", "blue", "orange", "colorblind", "palette"] },
      { title: "Background", keywords: ["grain", "texture", "noise", "none", "effect"] },
    ],
  },
  {
    slug: "profile",
    path: "/settings/profile",
    group: "own",
    scope: "account",
    title: "Profile",
    rows: [
      { title: "Picture", keywords: ["avatar", "photo", "image", "account"] },
      { title: "Name", keywords: ["account name", "display name", "account"] },
      { title: "Email", keywords: ["email address", "account"] },
      { title: "Sign-in", keywords: ["github", "google", "sso", "connected", "method", "login"] },
      { title: "Password", keywords: ["change password", "security"] },
      { title: "Sessions", keywords: ["sign out", "log out", "logout", "devices", "browser", "desktop", "cli", "signed in", "everywhere", "revoke", "security"] },
    ],
  },
  {
    slug: "shortcuts",
    path: "/settings/shortcuts",
    group: "own",
    scope: "account",
    title: "Shortcuts",
    rows: [
      { title: "Command palette", keywords: ["cmd+k", "search", "quick"] },
      { title: "New thread", keywords: ["cmd+n", "create"] },
      { title: "Toggle sidebar", keywords: ["cmd+b", "panel"] },
      { title: "Open settings", keywords: ["cmd+,", "preferences"] },
    ],
  },
  {
    slug: "models",
    path: "/settings/models",
    group: "own",
    scope: "workspace",
    title: "Models",
    rows: [
      { title: "Connections", keywords: ["claude", "codex", "openrouter", "anthropic", "openai", "byok", "api key", "endpoint", "check", "probe", "5h", "7d", "quota"] },
      { title: "Gateway", keywords: ["relay", "daemon", "ton618-daemon", "magpie", "127.0.0.1", "3425", "proxy"] },
      { title: "Models", keywords: ["catalog", "provider", "filter", "search", "harness", "compatibility"] },
    ],
  },
  {
    slug: "harnesses",
    path: "/settings/harnesses",
    group: "own",
    scope: "workspace",
    title: "Harnesses",
    rows: [
      { title: "Claude Code", keywords: ["claude", "binary", "version", "anthropic", "install", "cli"] },
      { title: "Codex", keywords: ["codex", "binary", "version", "openai", "install", "cli"] },
      { title: "OpenCode", keywords: ["opencode", "binary", "version", "install", "cli"] },
      { title: "Install", keywords: ["npm", "setup", "missing", "progress"] },
    ],
  },
  {
    slug: "instructions",
    path: "/settings/instructions",
    group: "own",
    scope: "workspace",
    title: "Instructions",
    rows: [
      { title: "Skills", keywords: ["skill.md", "import", "claude", "codex", "agents", "sync", "cloud", "shared"] },
      { title: "Instruction files", keywords: ["claude.md", "agents.md", "system prompt", "repository"] },
    ],
  },
  {
    slug: "mcp",
    path: "/settings/mcp",
    group: "own",
    scope: "workspace",
    title: "MCP",
    rows: [{ title: "Servers", keywords: ["mcp", "stdio", "http", "sse", "streamable_http", "tools", "import"] }],
  },
  {
    slug: "account-integrations",
    path: "/settings/account/integrations",
    group: "own",
    scope: "account",
    title: "Integrations",
    rows: (integrations) => integrationSearchRows("account", integrations),
  },
  {
    slug: "api",
    path: "/settings/api",
    group: "own",
    scope: "workspace",
    title: "API",
    rows: [
      { title: "Keys", keywords: ["api key", "token", "ton_sk", "secret", "revoke", "scope"] },
      { title: "Models API", keywords: ["gateway", "anthropic", "openai", "base url", "curl", "messages", "official"] },
      { title: "Requests", path: "/settings/api/requests", keywords: ["gateway", "log", "latency", "errors"], adminOnly: true },
    ],
  },
  {
    slug: "devices",
    path: "/settings/devices",
    group: "own",
    scope: "workspace",
    title: "Devices",
    rows: [
      { title: "Default device", keywords: ["local", "ssh", "docker", "devbox", "cloud", "machine", "target"] },
      { title: "Connected devices", keywords: ["daemon", "ton618-daemon", "embedded", "paired", "node"] },
    ],
  },
  {
    slug: "git",
    path: "/settings/git",
    group: "own",
    scope: "workspace",
    title: "Git",
    rows: [{ title: "Worktrees", keywords: ["branch", "worktree", "isolation"] }],
  },
  {
    slug: "organization",
    path: "/settings/organization",
    group: "organization",
    scope: "workspace",
    title: "General",
    heading: "Organization",
    rows: [
      { title: "Logo", keywords: ["image", "picture", "workspace"] },
      { title: "Name", keywords: ["workspace name", "rename", "team", "personal"] },
      { title: "Organization ID", keywords: ["workspace id", "slug", "support"] },
      { title: "Issue prefix", keywords: ["issues", "number", "code"] },
      { title: "New work starts as", keywords: ["threads", "captains", "private", "privacy", "sharing", "visibility", "default"] },
      { title: "Private work", keywords: ["allow private threads", "privacy", "visibility"] },
      { title: "Delete organization", keywords: ["remove workspace", "danger"] },
      { title: "Audit log", path: "/settings/organization/audit", keywords: ["audit", "denied", "security", "log"], adminOnly: true },
    ],
  },
  {
    slug: "members",
    path: "/settings/members",
    group: "organization",
    scope: "workspace",
    title: "Members",
    rows: [
      { title: "Members", keywords: ["owner", "admin", "member", "team", "permissions", "roles"] },
      { title: "Invite link", keywords: ["invite", "link", "share", "join", "teammate", "revoke"] },
      { title: "Invitations", keywords: ["invite", "email", "join", "teammate"] },
    ],
  },
  {
    slug: "integrations",
    path: "/settings/integrations",
    group: "organization",
    scope: "workspace",
    title: "Integrations",
    rows: (integrations) => [
      ...integrationSearchRows("workspace", integrations),
      { title: "Permissions", path: "/settings/integrations/permissions", keywords: ["grants", "connector accounts", "access"], adminOnly: true },
    ],
  },
  {
    slug: "billing",
    path: "/settings/billing",
    group: "organization",
    scope: "workspace",
    title: "Billing",
    rows: [
      { title: "Plan", keywords: ["free", "lite", "pro", "max", "subscription", "upgrade", "machine minutes", "memory"] },
      { title: "Enterprise", keywords: ["contact", "company", "quote"], needsLimits: true },
      { title: "Balance", keywords: ["credits", "topup", "recharge", "stripe", "payment", "add credits"], needsLimits: true },
      { title: "Limits", keywords: ["cap", "limit", "spend", "per person", "members"], needsLimits: true },
      { title: "Ledger", keywords: ["history", "invoices", "transactions"] },
      { title: "Spending", path: "/settings/billing/spending", keywords: ["daily spend", "by model", "by machine", "by thread", "by member"], adminOnly: true },
    ],
  },
  {
    slug: "usage",
    path: "/settings/usage",
    group: "organization",
    scope: "workspace",
    title: "Usage",
    rows: [
      { title: "What's left", keywords: ["credits", "remaining", "runs out", "reset", "period", "billing"], needsLimits: true },
      { title: "Spend and tokens", keywords: ["billed", "est. api value", "own keys", "subscription", "models", "members", "private work", "chart"] },
      { title: "Turns and sessions", keywords: ["tokens", "usd", "cost", "spend", "cache", "overview"] },
      { title: "Sandboxes", path: "/settings/usage#sandboxes", keywords: ["cloud", "sandbox", "cloud time", "machine minutes", "memory", "running", "paused", "history", "default size", "compute", "hours", "minutes"] },
      { title: "Date range", keywords: ["24h", "7d", "30d", "90d", "all", "custom", "from", "to"] },
      { title: "Daily activity", keywords: ["heatmap", "intensity", "daily", "chart"] },
      { title: "Per-turn usage", keywords: ["turn", "table", "thread", "model", "duration"] },
      { title: "Monthly budget", keywords: ["budget", "limit", "spent", "month"] },
      { title: "Subscription limits", keywords: ["5h", "7d", "rate limit", "reset", "balance", "quota"] },
      { title: "People", path: "/settings/usage/people", keywords: ["per person", "members", "who", "active", "team"], adminOnly: true },
    ],
  },
  {
    slug: "diagnostics",
    path: "/settings/diagnostics",
    group: "system",
    scope: "account",
    title: "Diagnostics",
    rows: [
      { title: "Server", keywords: ["api", "status", "version", "backend", "health"] },
      { title: "Live updates", keywords: ["ws", "websocket", "realtime", "events", "stream"] },
      { title: "Storage", keywords: ["object storage", "blob", "r2", "s3", "cloudflare", "aws", "local", "attachments", "drive"] },
      { title: "Local daemon", keywords: ["electron", "desktop", "pid", "restart"] },
      { title: "Executions", path: "/settings/diagnostics/executions", keywords: ["runs", "trace", "turns", "failed", "duration"], adminOnly: true },
      { title: "Stability", path: "/settings/diagnostics/stability", keywords: ["failures", "error codes", "oom", "machine errors"], adminOnly: true },
    ],
  },
  {
    slug: "updates",
    path: "/settings/updates",
    group: "system",
    scope: "account",
    title: "Updates",
    rows: [
      { title: "Version", keywords: ["release", "changelog", "current version"] },
      { title: "Automatic updates", keywords: ["auto", "background", "download", "updates"] },
      { title: "Check for updates", keywords: ["check", "update", "install", "restart", "upgrade"] },
    ],
  },
];

const MOVED: Readonly<Record<string, string>> = {
  "/settings/account": "/settings/profile",
  "/settings/workspace": "/settings/organization",
  "/settings/machines": "/settings/devices",
  "/settings/devboxes": "/settings/devices",
  "/settings/api-keys": "/settings/api",
  "/settings/account/integrations/gitlab": "/settings/account/integrations",
  "/settings/integrations/git-hosts": "/settings/account/integrations",
};

/** Where an older address leads now. `path` is in small letters, without a slash at the end. */
function movedTo(path: string, integrations?: ShownIntegrations): string | undefined {
  return integrationAt(path, integrations) ? integrationMovedTo(path, integrations) : MOVED[path];
}

/** Rewrite only the pathname. Keep raw encoding, repeated parameters and anchors intact. */
export function legacySettingsRedirect(
  { pathname, search, hash }: Pick<URL, "pathname" | "search" | "hash">,
  integrations?: ShownIntegrations,
) {
  const target = movedTo(pathname.replace(/\/+$/, "").toLowerCase(), integrations);
  return target ? { pathname: target, search, hash } : undefined;
}

/** Nested integration pages and legacy URLs highlight their parent. */
export function activeSettingsPage(pathname: string, integrations?: ShownIntegrations): SettingsPageEntry | undefined {
  const path = pathname.replace(/\/+$/, "").toLowerCase();
  // The callback must execute in place, even though it highlights Integrations.
  const integration = integrationAt(path, integrations);
  const target =
    path === "/settings/github-app/callback"
      ? "/settings/account/integrations/github"
      : integration
        ? integrationPath(integration)
        : movedTo(path, integrations) ?? path;
  // The longest match wins: /settings/account/integrations is a page of its own.
  return SETTINGS_PAGES.filter((page) => target === page.path || target.startsWith(`${page.path}/`))
    .sort((a, b) => b.path.length - a.path.length)[0];
}

export function settingsScope(pathname: string, integrations?: ShownIntegrations): SettingsScope {
  return activeSettingsPage(pathname, integrations)?.scope ?? "account";
}

/** The name of a page on the page itself and on a desktop tab. */
export function settingsHeading(page: Pick<SettingsPageEntry, "title" | "heading">): string {
  return page.heading ?? page.title;
}

/** The name of the page at an address, also an old one, for a desktop tab. */
export function settingsPageName(pathname: string): string | undefined {
  const page = activeSettingsPage(pathname);
  return page && settingsHeading(page);
}

export interface SettingsHit {
  page: SettingsPageEntry;
  title: string;
  path: string;
}

/** The list, and with a search the pages and single settings that match it. */
export function settingsNavigation(
  search: string,
  { ads = false, admin = false, billing, integrations }: { ads?: boolean; admin?: boolean; billing?: BillingMode; integrations?: ShownIntegrations } = {},
) {
  const query = search.trim().toLowerCase();
  const rows: SettingsHit[] = [];
  const matches = (value: string) => value.toLowerCase().includes(query);
  const groups = SETTINGS_GROUPS.map((group) => ({
    ...group,
    pages: SETTINGS_PAGES.filter((page) => {
      if (page.group !== group.id) return false;
      if (page.slug === "account-integrations" && integrationsOf("account", integrations).length === 0) return false; // a server without a code provider
      if (!query) return true;
      const pageRows = typeof page.rows === "function" ? page.rows(integrations) : page.rows;
      const limits = billing === undefined || billing === "limits";
      const hits = pageRows.filter((row) => (ads || !row.needsAds) && (limits || !row.needsLimits) && (admin || !row.adminOnly) && (matches(row.title) || row.keywords.some(matches)));
      for (const row of hits) rows.push({ page, title: row.title, path: row.path ?? page.path });
      return hits.length > 0 || matches(page.title) || matches(settingsHeading(page)) || (group.label !== "" && matches(group.label));
    }),
  })).filter((group) => group.pages.length > 0);
  // Enter prefers a matching page title over incidental keywords on another page.
  const direct = query && groups.flatMap((group) => group.pages)
    .find((page) => settingsHeading(page).toLowerCase().startsWith(query) || page.title.toLowerCase().startsWith(query));
  const destination = direct ? direct.path : rows[0]?.path ?? groups[0]?.pages[0]?.path;
  return { groups, rows: rows.slice(0, 8), destination };
}
