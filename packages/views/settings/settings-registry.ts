import {
  integrationAt,
  integrationMovedTo,
  integrationNames,
  integrationPath,
  integrationsOf,
  integrationSearchRows,
  type ShownIntegrations,
} from "./integrations/settings-integrations";

export type SettingsScope = "account" | "workspace";

export const SETTINGS_GROUPS = [
  { id: "preferences", label: "Preferences", scope: "account" },
  { id: "system", label: "System", scope: "account" },
  { id: "workspace", label: "Workspace", scope: "workspace" },
  { id: "harnesses", label: "Agents", scope: "workspace" },
  { id: "machines", label: "Development", scope: "workspace" },
  { id: "administration", label: "Administration", scope: "workspace" },
] as const;

export type SettingsGroupId = (typeof SETTINGS_GROUPS)[number]["id"];

interface SettingsRow {
  title: string;
  keywords: readonly string[];
  path?: string;
  /** Only on a site with ads. */
  needsAds?: boolean;
}

export interface SettingsPageEntry {
  slug: string;
  path: string;
  group: SettingsGroupId;
  title: string;
  /** What the search reads of the page. A function where it depends on the integrations that are shown. */
  description: string | ((integrations?: ShownIntegrations) => string);
  rows: readonly SettingsRow[] | ((integrations?: ShownIntegrations) => readonly SettingsRow[]);
}

export const SETTINGS_PAGES: readonly SettingsPageEntry[] = [
  {
    slug: "account",
    path: "/settings/account",
    group: "preferences",
    title: "Account",
    description: "Your profile, password and sessions in browsers, the desktop app and the CLI.",
    rows: [
      { title: "Account profile", keywords: ["email address", "account name"] },
      { title: "Password", keywords: ["change password", "security"] },
      { title: "Sessions", keywords: ["sessions", "sign out", "log out", "logout", "devices", "browser", "desktop", "cli", "signed in", "everywhere", "revoke", "security"] },
    ],
  },
  {
    slug: "account-integrations",
    path: "/settings/account/integrations",
    group: "preferences",
    title: "Integrations",
    description: (integrations) =>
      `Your own ${integrationNames("account", integrations)} accounts. Agents working for you clone, push and open pull requests with them.`,
    rows: (integrations) => integrationSearchRows("account", integrations),
  },
  {
    slug: "general",
    path: "/settings/general",
    group: "preferences",
    title: "General",
    description: "Composer defaults, keyboard behavior, and welcome suggestions.",
    rows: [
      { title: "Default harness", keywords: ["claude", "codex", "opencode", "agent"] },
      { title: "Default reasoning effort", keywords: ["effort", "thinking", "high", "max"] },
      { title: "Send message with Enter", keywords: ["enter", "submit", "composer", "keyboard"] },
      { title: "Model picker grouping", keywords: ["route", "provider", "list", "group"] },
      { title: "Welcome suggestions", keywords: ["pills", "home", "onboarding"] },
      { title: "Ads above the message box", keywords: ["ads", "advertising", "sponsored", "sample ad", "composer"], needsAds: true },
    ],
  },
  {
    slug: "workspace",
    path: "/settings/workspace",
    group: "workspace",
    title: "Workspace & Members",
    description: "Workspace name, thread privacy defaults, members, invite links and email invitations.",
    rows: [
      { title: "Workspace profile", keywords: ["workspace name", "rename", "slug", "team", "personal"] },
      { title: "Default thread visibility", keywords: ["threads", "private", "privacy", "sharing"] },
      { title: "Allow private threads", keywords: ["privacy", "visibility"] },
      { title: "Members & roles", keywords: ["members", "owner", "admin", "member", "team", "permissions"] },
      { title: "Invite link", keywords: ["invite", "link", "share", "join", "teammate", "revoke"] },
      { title: "Invitations", keywords: ["invite", "email", "join", "teammate"] },
    ],
  },
  {
    slug: "integrations",
    path: "/settings/integrations",
    group: "workspace",
    title: "Integrations",
    description: (integrations) => `${integrationNames("workspace", integrations)}, shared by the workspace.`,
    rows: (integrations) => integrationSearchRows("workspace", integrations),
  },
  {
    slug: "appearance",
    path: "/settings/appearance",
    group: "preferences",
    title: "Appearance",
    description: "Light/dark mode, code typography, diff colors, and textures.",
    rows: [
      { title: "Theme mode", keywords: ["light", "dark", "system", "night"] },
      { title: "Code font size", keywords: ["mono", "font", "size", "terminal", "px"] },
      { title: "Diff layout", keywords: ["unified", "split", "side by side", "patch", "diff view"] },
      { title: "Diff palette", keywords: ["red", "green", "blue", "orange", "colorblind"] },
      { title: "Background effect", keywords: ["grain", "texture", "noise", "none"] },
    ],
  },
  {
    slug: "shortcuts",
    path: "/settings/shortcuts",
    group: "preferences",
    title: "Shortcuts",
    description: "Keyboard shortcuts for navigation, threads, and the composer.",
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
    group: "harnesses",
    title: "Models & Connections",
    description: "Provider connections, local relay status, and available models.",
    rows: [
      { title: "Your connections", keywords: ["connections", "claude", "codex", "openrouter", "anthropic", "openai", "byok", "api key", "endpoint", "check", "probe", "5h", "7d", "quota"] },
      { title: "Gateway relay", keywords: ["gateway", "relay", "daemon", "ton618-daemon", "magpie", "127.0.0.1", "3425", "proxy"] },
      { title: "Models", keywords: ["models", "catalog", "provider", "filter", "search", "harness", "compatibility"] },
    ],
  },
  {
    slug: "harnesses",
    path: "/settings/harnesses",
    group: "harnesses",
    title: "Harnesses",
    description: "Install state of Claude Code, Codex and OpenCode on every devbox.",
    rows: [
      { title: "Claude Code CLI", keywords: ["claude", "binary", "version", "anthropic", "install"] },
      { title: "Codex CLI", keywords: ["codex", "binary", "version", "openai", "install"] },
      { title: "OpenCode CLI", keywords: ["opencode", "binary", "version", "install"] },
      { title: "Install now", keywords: ["install", "npm", "setup", "missing", "progress"] },
    ],
  },
  {
    slug: "mcp",
    path: "/settings/mcp",
    group: "harnesses",
    title: "Instructions & MCP",
    description: "Shared Skills, local CLI import (Claude Code, Codex, ~/.agents), and MCP servers.",
    rows: [
      { title: "Shared skills & import", keywords: ["skills", "skill.md", "import", "claude", "codex", "agents", "sync", "cloud"] },
      { title: "MCP servers", keywords: ["stdio", "http", "sse", "streamable_http", "tools", "import"] },
      { title: "Workspace instructions", keywords: ["claude.md", "agents.md", "system prompt"] },
    ],
  },
  {
    slug: "machines",
    path: "/settings/machines",
    group: "machines",
    title: "Devices",
    description: "Default place to run, connected devices, Cloud.",
    rows: [
      { title: "Default execution target", keywords: ["local", "ssh", "docker", "devbox", "cloud", "machine"] },
      { title: "Connected nodes", keywords: ["daemon", "ton618-daemon", "embedded", "paired", "device"] },
    ],
  },
  {
    slug: "git",
    path: "/settings/git",
    group: "machines",
    title: "Git & Worktrees",
    description: "Worktree isolation and a link to diff display preferences.",
    rows: [
      { title: "Worktree isolation", keywords: ["branch", "worktree", "git"] },
    ],
  },
  {
    slug: "api-keys",
    path: "/settings/api-keys",
    group: "administration",
    title: "API keys",
    description: "Keys for the Ton618 API and the official model gateway.",
    rows: [
      { title: "Your API keys", keywords: ["api key", "token", "ton_sk", "secret", "revoke", "scope"] },
      { title: "Official API", keywords: ["gateway", "anthropic", "openai", "base url", "curl", "messages"] },
    ],
  },
  {
    slug: "usage",
    path: "/settings/usage",
    group: "administration",
    title: "Usage & Quotas",
    description: "What's left this period, spend and tokens, per-turn usage, budget and live subscription limits.",
    rows: [
      { title: "What's left", keywords: ["credits", "remaining", "runs out", "reset", "period", "billing"] },
      { title: "Spend and tokens", keywords: ["billed", "est. api value", "own keys", "subscription", "models", "members", "private work", "chart"] },
      { title: "Usage overview", keywords: ["tokens", "usd", "cost", "spend", "turns", "sessions", "cache"] },
      { title: "Sandboxes", path: "/settings/usage#sandboxes", keywords: ["cloud", "sandbox", "cloud time", "machine minutes", "memory", "running", "paused", "history", "default size", "compute", "hours", "minutes"] },
      { title: "Date range", keywords: ["24h", "7d", "30d", "90d", "all", "custom", "from", "to"] },
      { title: "Daily activity", keywords: ["heatmap", "intensity", "daily", "chart"] },
      { title: "Per-turn usage", keywords: ["turn", "table", "thread", "model", "duration"] },
      { title: "Monthly budget", keywords: ["budget", "limit", "spent", "month"] },
      { title: "Subscription limits", keywords: ["5h", "7d", "rate limit", "reset", "balance", "quota"] },
    ],
  },
  {
    slug: "billing",
    path: "/settings/billing",
    group: "administration",
    title: "Billing",
    description: "Plans, machine minutes, and ledger.",
    rows: [
      { title: "Plan & allowances", keywords: ["plan", "free", "lite", "pro", "max", "subscription", "upgrade"] },
      { title: "Credits & top-up", keywords: ["credits", "balance", "topup", "recharge", "stripe", "payment"] },
      { title: "Out-of-credits policy", keywords: ["policy", "fallback", "overdraft", "block"] },
      { title: "Billing ledger", keywords: ["ledger", "invoices", "history", "transactions"] },
    ],
  },
  {
    slug: "diagnostics",
    path: "/settings/diagnostics",
    group: "system",
    title: "Diagnostics",
    description: "Server health, WebSocket status, and runtime environment.",
    rows: [
      { title: "Server health", keywords: ["api", "status", "version", "backend"] },
      { title: "WebSocket stream", keywords: ["ws", "realtime", "events"] },
      { title: "Object storage", keywords: ["storage", "blob", "r2", "s3", "cloudflare", "aws", "local", "attachments", "drive"] },
      { title: "Local daemon bridge", keywords: ["electron", "desktop", "pid", "restart"] },
    ],
  },
  {
    slug: "updates",
    path: "/settings/updates",
    group: "system",
    title: "Updates",
    description: "Version info, automatic update checks, downloads, and release notes.",
    rows: [
      { title: "Current version", keywords: ["version", "release", "changelog"] },
      { title: "Automatic updates", keywords: ["auto", "background", "download", "updates"] },
      { title: "Check for updates", keywords: ["check", "update", "install", "restart", "upgrade"] },
    ],
  },
];

const MOVED: Readonly<Record<string, string>> = {
  "/settings/devboxes": "/settings/machines",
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
  // The longest match wins: /settings/account/integrations is its own page, not part of Account.
  return SETTINGS_PAGES.filter((page) => target === page.path || target.startsWith(`${page.path}/`))
    .sort((a, b) => b.path.length - a.path.length)[0];
}

export function settingsScope(pathname: string, indexScope?: string | null, integrations?: ShownIntegrations): SettingsScope {
  if (/^\/settings\/?$/i.test(pathname) && indexScope === "workspace") return "workspace";
  const page = activeSettingsPage(pathname, integrations);
  return SETTINGS_GROUPS.find((group) => group.id === page?.group)?.scope ?? "account";
}

export function settingsIndex(scope: SettingsScope): string {
  return scope === "workspace" ? "/settings?scope=workspace" : "/settings";
}

/** With a query, group results by destination scope instead of filtering the current sidebar. */
export function settingsNavigation(scope: SettingsScope, search: string, hasAds = false, integrations?: ShownIntegrations) {
  const query = search.trim().toLowerCase();
  const groups: { label: string; pages: SettingsPageEntry[] }[] = [];
  const rows: { page: SettingsPageEntry; title: string; path: string; scope: SettingsScope }[] = [];
  const matches = (value: string) => value.toLowerCase().includes(query);
  for (const group of SETTINGS_GROUPS) {
    if (!query && group.scope !== scope) continue;
    const pages = SETTINGS_PAGES.filter((page) => {
      if (page.group !== group.id) return false;
      if (page.slug === "account-integrations" && integrationsOf("account", integrations).length === 0) return false; // a server without a code provider
      if (!query) return true;
      const pageRows = typeof page.rows === "function" ? page.rows(integrations) : page.rows;
      const description = typeof page.description === "function" ? page.description(integrations) : page.description;
      const hits = pageRows.filter((row) => (hasAds || !row.needsAds) && (matches(row.title) || row.keywords.some(matches)));
      for (const row of hits) {
        rows.push({ page, title: row.title, path: row.path ?? page.path, scope: group.scope });
      }
      return hits.length > 0 || [page.title, description, group.label].some(matches);
    });
    if (!pages.length) continue;
    const label = query ? (group.scope === "account" ? "Account" : "Workspace") : group.label;
    const section = groups.find((g) => g.label === label);
    if (section) section.pages.push(...pages);
    else groups.push({ label, pages });
  }
  // Enter prefers a matching page title over incidental keywords on another page.
  const direct = query && groups.flatMap((group) => group.pages)
    .find((page) => page.title.toLowerCase().startsWith(query));
  const destination = direct ? direct.path : rows[0]?.path ?? groups[0]?.pages[0]?.path;
  return { groups, rows: rows.slice(0, 8), destination };
}
