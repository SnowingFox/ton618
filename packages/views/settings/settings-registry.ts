export type SettingsGroupId =
  | "personal"
  | "harnesses"
  | "machines"
  | "system";

export interface SettingsPageEntry {
  slug: string;
  path: string;
  group: SettingsGroupId;
  groupLabel: string;
  title: string;
  description: string;
  rows: readonly {
    title: string;
    keywords: readonly string[];
  }[];
}

export const SETTINGS_GROUPS: readonly {
  id: SettingsGroupId;
  label: string;
}[] = [
  { id: "personal", label: "Personal" },
  { id: "harnesses", label: "Harnesses & Models" },
  { id: "machines", label: "Devices" },
  { id: "system", label: "System" },
];

export const SETTINGS_PAGES: readonly SettingsPageEntry[] = [
  {
    slug: "general",
    path: "/settings/general",
    group: "personal",
    groupLabel: "Personal",
    title: "General",
    description: "Composer defaults, workspace preferences, and behavior.",
    rows: [
      { title: "Default harness", keywords: ["claude", "codex", "opencode", "agent"] },
      { title: "Default reasoning effort", keywords: ["effort", "thinking", "high", "max"] },
      { title: "Send message with Enter", keywords: ["enter", "submit", "composer", "keyboard"] },
      { title: "Model picker grouping", keywords: ["route", "provider", "list", "group"] },
      { title: "Welcome suggestions", keywords: ["pills", "home", "onboarding"] },
    ],
  },
  {
    slug: "account",
    path: "/settings/account",
    group: "personal",
    groupLabel: "Personal",
    title: "Account",
    description: "Where you're signed in: browsers, the desktop app and the CLI.",
    rows: [
      { title: "Sessions", keywords: ["sessions", "sign out", "log out", "logout", "devices", "browser", "desktop", "cli", "signed in", "everywhere", "revoke", "security"] },
    ],
  },
  {
    slug: "workspace",
    path: "/settings/workspace",
    group: "personal",
    groupLabel: "Personal",
    title: "Workspace & Members",
    description: "Workspace name, personal vs team privacy defaults, members, invite links and email invitations.",
    rows: [
      { title: "Workspace profile", keywords: ["workspace", "team", "personal", "privacy", "private", "visibility"] },
      { title: "Members & roles", keywords: ["members", "owner", "admin", "member", "team", "permissions"] },
      { title: "Invite link", keywords: ["invite", "link", "share", "join", "teammate", "revoke"] },
      { title: "Invitations", keywords: ["invite", "email", "join", "teammate"] },
    ],
  },
  {
    slug: "integrations",
    path: "/settings/integrations",
    group: "personal",
    groupLabel: "Personal",
    title: "Integrations",
    description: "Connected accounts and workspaces: GitHub and Lark / Feishu.",
    rows: [
      { title: "GitHub", keywords: ["github", "repos", "repositories", "install", "app", "account", "pull request", "connect", "oauth"] },
      { title: "GitLab & Self-Hosted Git", keywords: ["gitlab", "self-hosted", "git host", "merge request", "mr", "pat", "personal access token", "oauth"] },
      { title: "Lark / Feishu", keywords: ["lark", "feishu", "飞书", "chat", "bot", "qr", "scan", "create bot", "app id", "app secret", "access", "long connection", "connectors"] },
      { title: "GitHub issue & PR triggers", keywords: ["issues", "pull request", "pr", "comments", "trigger", "@ton618", "connector"] },
    ],
  },
  {
    slug: "appearance",
    path: "/settings/appearance",
    group: "personal",
    groupLabel: "Personal",
    title: "Appearance",
    description: "Light/dark mode, code typography, diff colors, and textures.",
    rows: [
      { title: "Theme mode", keywords: ["light", "dark", "system", "night"] },
      { title: "Code font size", keywords: ["mono", "font", "size", "terminal", "px"] },
      { title: "Diff layout", keywords: ["unified", "split", "side by side"] },
      { title: "Diff palette", keywords: ["red", "green", "blue", "orange", "colorblind"] },
      { title: "Background effect", keywords: ["grain", "texture", "noise", "none"] },
    ],
  },
  {
    slug: "shortcuts",
    path: "/settings/shortcuts",
    group: "personal",
    groupLabel: "Personal",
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
    groupLabel: "Harnesses & Models",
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
    groupLabel: "Harnesses & Models",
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
    groupLabel: "Harnesses & Models",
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
    groupLabel: "Devices",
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
    groupLabel: "Devices",
    title: "Git & Worktrees",
    description: "Diff rendering and branch isolation defaults.",
    rows: [
      { title: "Diff view mode", keywords: ["unified", "split", "patch"] },
      { title: "Diff color palette", keywords: ["red-green", "blue-orange"] },
      { title: "Worktree isolation", keywords: ["branch", "worktree", "git"] },
    ],
  },
  {
    slug: "api-keys",
    path: "/settings/api-keys",
    group: "system",
    groupLabel: "System",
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
    group: "system",
    groupLabel: "System",
    title: "Usage & Quotas",
    description: "What's left this period, spend and tokens, per-turn usage, budget and live subscription limits.",
    rows: [
      { title: "What's left", keywords: ["credits", "remaining", "machine minutes", "runs out", "reset", "period", "billing"] },
      { title: "Spend and tokens", keywords: ["billed", "est. api value", "own keys", "subscription", "models", "members", "private work", "chart"] },
      { title: "Usage overview", keywords: ["tokens", "usd", "cost", "spend", "turns", "sessions", "cache"] },
      { title: "Cloud", keywords: ["cloud", "sandbox", "compute", "hours", "minutes"] },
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
    group: "system",
    groupLabel: "System",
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
    groupLabel: "System",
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
    groupLabel: "System",
    title: "Updates",
    description: "Version info, automatic update checks, downloads, and release notes.",
    rows: [
      { title: "Current version", keywords: ["version", "release", "changelog"] },
      { title: "Automatic updates", keywords: ["auto", "background", "download", "updates"] },
      { title: "Check for updates", keywords: ["check", "update", "install", "restart", "upgrade"] },
    ],
  },
];
