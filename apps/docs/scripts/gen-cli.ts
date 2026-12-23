// Generates the CLI reference (content/docs/cli/*.mdx) from the `ton` command
// schema. The schema comes from `ton agent-context`, run from the CLI source in
// apps/cli, so the reference always matches the registered commands, flags,
// subcommands, examples and notes. Bot-specific env vars are stripped so the
// output carries no per-bot `setup` line.
//
//   bun run gen:cli            # regenerate
//   bun run gen:cli --check    # exit 1 if the committed pages are stale
import { spawnSync } from "node:child_process"
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { join, resolve } from "node:path"

type Flag = { flag: string; names: string[]; takesValue: boolean; description: string }
type Sub = { command: string; name: string; usage: string; description: string }
type Example = { command: string; description: string }
type Command = {
  command: string
  aliases: string[]
  description: string
  usage: string
  flags: Flag[]
  subcommands: Sub[]
  examples: Example[]
  notes: string[]
}
type Schema = {
  version: string
  usage: string
  globalFlags: Flag[]
  commandCount: number
  commands: Command[]
}

type Group = {
  slug: string
  title: string
  description: string
  commands: string[]
  /** Optional MDX shown under the title, before the generated reference. */
  intro?: string
  /** Docs page that explains the feature behind these commands. */
  guide?: { href: string; label: string }
}

const GROUPS: Group[] = [
  {
    slug: "threads",
    title: "ton threads",
    description: "Inspect, spawn, message, steer, watch, and unblock session threads.",
    commands: ["threads"],
    guide: { href: "/docs/agent/threads", label: "Threads" },
  },
  {
    slug: "worktree",
    title: "ton worktree",
    description: "Git worktrees and branch moves for threads.",
    commands: ["worktree"],
    guide: { href: "/docs/agent/threads#branches-and-worktrees", label: "Branches and worktrees" },
  },
  {
    slug: "tasks",
    title: "ton tasks",
    description: "Background subagent and shell tasks across the fleet.",
    commands: ["tasks"],
    guide: { href: "/docs/agent/background-tasks", label: "Background tasks" },
  },
  {
    slug: "fleet",
    title: "ton fleet & status",
    description: "Live fleet status, workspace health, connected nodes, and server jobs.",
    commands: ["fleet", "status", "health", "nodes", "jobs"],
    guide: { href: "/docs/agent/fleet", label: "Fleet" },
  },
  {
    slug: "bots",
    title: "ton bots",
    description: "Bots, their home files (SOUL, MEMORY, CREW, NOTES), and their crew.",
    commands: ["bots", "bot"],
    guide: { href: "/docs/agent/bots", label: "Bots" },
  },
  {
    slug: "drive",
    title: "ton drive",
    description: "Captain Drive: shared, versioned artifacts (images, reports) that survive cloud sandbox reclaim.",
    commands: ["drive"],
  },
  {
    slug: "memory",
    title: "ton memory",
    description: "Per-captain and per-workstream Memory: durable decisions, conventions, preferences, learnings, and facts.",
    commands: ["memory"],
  },
  {
    slug: "issues",
    title: "ton issues",
    description: "The native ton618 issue tracker.",
    commands: ["issues"],
    guide: { href: "/docs/agent/issues", label: "Issues" },
  },
  {
    slug: "flows",
    title: "ton flows",
    description: "Flows: the plan graph per request on the captain Overview.",
    commands: ["flows"],
  },
  {
    slug: "automations",
    title: "ton automations & ton wake",
    description: "Scheduled automations and wake-ups you set for yourself.",
    commands: ["automations", "wake"],
    guide: { href: "/docs/agent/automations", label: "Automations & wake-ups" },
  },
  {
    slug: "outcomes",
    title: "ton outcomes",
    description: "Outcomes: a captain's measurable goal with readings, budget and a task plan.",
    commands: ["outcomes"],
  },
  {
    slug: "workstreams",
    title: "ton workstreams",
    description: "Workstreams: team captains several people chat with, on Cloud machines or a selected device.",
    commands: ["workstreams"],
  },
  {
    slug: "prs",
    title: "ton prs",
    description: "Pull requests, stacked diffs, restacking, and the git credential helper agent pushes use.",
    commands: ["prs", "git-credential"],
    guide: { href: "/docs/agent/pull-requests", label: "Pull requests & stacked diffs" },
  },
  {
    slug: "machines",
    title: "ton machines",
    description: "Operators and admins: alias of ton devices for legacy cloud machines.",
    commands: ["machines"],
    guide: { href: "/docs/workspace/machines", label: "Machines" },
    intro: "`ton machines` is an alias of [`ton devices`](/docs/cli/devices); prefer `ton devices`. Its `list` and `show` cover cloud machines only.",
  },
  {
    slug: "env",
    title: "ton env",
    description: "A project's machine environment (.ton618/setup.json) and prebuilds.",
    commands: ["env"],
    guide: { href: "/docs/workspace/environments", label: "Environments" },
  },
  {
    slug: "targets",
    title: "ton targets",
    description: "Execution targets: local, SSH devbox, Docker.",
    commands: ["targets"],
    guide: { href: "/docs/workspace/machines", label: "Machines" },
  },
  {
    slug: "devices",
    title: "ton devices",
    description: "Devices: paired computers and SSH hosts (pairing, keys); legacy cloud machines for operators.",
    commands: ["devices"],
    guide: { href: "/docs/workspace/devices", label: "Devices & pairing" },
  },
  {
    slug: "cloud",
    title: "ton cloud",
    description: "Cloud sandboxes: availability, history with request ids, end, extend, logs, project snapshots.",
    commands: ["cloud"],
    intro:
      "A thread that runs in the cloud gets its own sandbox: created on its first cloud turn, paused when idle, woken by the next message and deleted some days after its last use. Every sandbox has a request id (`req_…`) sent with each call to its service; quote it when something goes wrong. `ton sandbox` is an alias.",
  },
  {
    slug: "preview",
    title: "ton preview",
    description: "Expose static HTML snapshots or live Cloud sandbox HTTP services at /sandbox-preview/<id>.",
    commands: ["preview"],
  },
  {
    slug: "projects",
    title: "ton projects",
    description: "Registered projects and their defaults.",
    commands: ["projects"],
    guide: { href: "/docs/workspace/projects", label: "Projects" },
  },
  {
    slug: "models",
    title: "ton models",
    description: "Models, providers, quotas, usage analytics, MCP servers, and the gateway.",
    commands: ["models", "providers", "quotas", "usage", "mcp", "gateway"],
    guide: { href: "/docs/get-started/models", label: "Models & routes" },
  },
  {
    slug: "browser",
    title: "ton browser",
    description: "Drive the browser built into the desktop app.",
    commands: ["browser"],
    guide: { href: "/docs/workspace/browser", label: "Embedded browser" },
  },
  {
    slug: "connectors",
    title: "ton connectors",
    description: "Lark and GitHub connectors and their conversations.",
    commands: ["connectors"],
    guide: { href: "/docs/integrations/lark", label: "Lark" },
  },
  {
    slug: "github",
    title: "ton github & auth",
    description: "The ton618 GitHub App, its installations, and signing in with GitHub.",
    commands: ["github-app", "github", "auth"],
    guide: { href: "/docs/integrations/github", label: "GitHub" },
  },
  {
    slug: "grants",
    title: "ton grants",
    description: "Permission grants for connector accounts.",
    commands: ["grants"],
    guide: { href: "/docs/account/security#credential-broker-and-grants", label: "Security" },
  },
  {
    slug: "api-keys",
    title: "ton api-keys",
    description: "Workspace API keys and the current principal.",
    commands: ["api-keys", "whoami"],
    guide: { href: "/docs/account/api-keys", label: "API keys & tokens" },
  },
  {
    slug: "billing",
    title: "ton billing",
    description: "Plans, included minutes and credits, usage, ledger, top-ups.",
    commands: ["billing"],
    guide: { href: "/docs/account/billing", label: "Billing" },
  },
  {
    slug: "admin",
    title: "ton admin",
    description: "Workspace observability: runs, traces, events, stability, gateway, audit.",
    commands: ["admin"],
  },
  {
    slug: "session",
    title: "Session & utilities",
    description: "login, logout, update, help, and agent-context.",
    commands: ["login", "logout", "update", "help", "agent-context"],
  },
]

/**
 * Some commands are registered together and share one description in the schema
 * (`ton models|providers|quotas|usage|mcp`, `ton bot|bots`). These give each its own line.
 */
const DESCRIPTION_OVERRIDES: Record<string, string> = {
  models: "List the model catalog: every model from your subscriptions, Magpie gateways and BYOK providers, with compatible harnesses and route kind",
  providers: "List model providers, or run fresh provider discovery on a node (`ton providers discover`)",
  quotas: "Show the remaining 5h / 7d rate-limit windows across providers",
  usage: "Token and cost analytics by harness and model over a time window",
  mcp: "List the MCP servers configured for the harnesses",
  bot: "Read and edit one bot's home files: SOUL.md, MEMORY.md, CREW.md, NOTES.md, and the file list",
}

const docsRoot = resolve(import.meta.dir, "..")
const cliEntry = resolve(docsRoot, "../cli/src/bin.ts")
const outDir = join(docsRoot, "content/docs/cli")
const check = process.argv.includes("--check")

function loadSchema(): Schema {
  const env = { ...process.env }
  for (const key of Object.keys(env)) {
    if (/^TON618_(BOT|CAPTAIN|PROJECT|MACHINE|THREAD|ISSUE)/.test(key)) delete env[key]
  }
  const res = spawnSync("bun", [cliEntry, "agent-context"], { env, encoding: "utf8" })
  if (res.status !== 0) {
    console.error(res.stderr)
    throw new Error("`ton agent-context` failed")
  }
  const schema = JSON.parse(res.stdout) as Schema
  for (const c of schema.commands) {
    const d = DESCRIPTION_OVERRIDES[c.command]
    if (d) c.description = d
  }
  return schema
}

/** Escape text for MDX prose, leaving `code spans` untouched. */
function text(s: string): string {
  return s
    .split(/(`[^`]*`)/g)
    .map((part, i) =>
      i % 2 === 1 ? part : part.replace(/[<>{}]/g, (c) => `\\${c}`).replace(/\*/g, "\\*"),
    )
    .join("")
}

/** Text inside a GFM table cell: pipes need escaping even inside code spans. */
function cell(s: string): string {
  return text(s).replace(/\|/g, "\\|").replace(/\n/g, " ")
}

function code(s: string): string {
  return `\`${s.replace(/\|/g, "\\|")}\``
}

function flagTable(flags: Flag[]): string {
  const rows = flags.map((f) => `| ${code(f.flag)} | ${cell(f.description)} |`)
  return ["| Flag | Description |", "| --- | --- |", ...rows].join("\n")
}

function commandSection(cmd: Command, seenExamples: Set<string>, level: string): string {
  const out: string[] = []
  out.push(`${level} ton ${cmd.command}`)
  out.push("")
  out.push(text(cmd.description.split("\n")[0]))
  const rest = cmd.description.split("\n").slice(1).join("\n").trim()
  if (rest) out.push("", text(rest))
  out.push("", "```bash", cmd.usage, "```")
  if (cmd.aliases.length) {
    out.push("", `Aliases: ${cmd.aliases.map((a) => code(a)).join(", ")}.`)
  }
  if (cmd.subcommands.length) {
    out.push("", "**Subcommands**", "", "| Usage | Description |", "| --- | --- |")
    for (const s of cmd.subcommands) out.push(`| ${code(s.usage)} | ${cell(s.description)} |`)
  }
  if (cmd.flags.length) {
    out.push("", "**Flags**", "", flagTable(cmd.flags))
  }
  const examples = cmd.examples.filter((e) => !seenExamples.has(e.command))
  for (const e of examples) seenExamples.add(e.command)
  if (examples.length) {
    out.push("", "**Examples**", "", "```bash")
    examples.forEach((e, i) => {
      if (i) out.push("")
      out.push(`# ${e.description}`, e.command)
    })
    out.push("```")
  }
  if (cmd.notes.length) {
    out.push("", "**Notes**", "")
    for (const n of cmd.notes) out.push(`- ${text(n)}`)
  }
  return out.join("\n")
}

function frontmatter(title: string, description: string): string {
  return ["---", `title: ${JSON.stringify(title)}`, `description: ${JSON.stringify(description)}`, "---"].join("\n")
}

const HEADER = "{/* Generated by scripts/gen-cli.ts from `ton agent-context`. Do not edit by hand. */}"

function groupPage(group: Group, schema: Schema): string {
  const byName = new Map(schema.commands.map((c) => [c.command, c]))
  const seen = new Set<string>()
  const parts: string[] = [frontmatter(group.title, group.description), "", HEADER, ""]
  if (group.guide) {
    parts.push(`For concepts and workflows, see [${group.guide.label}](${group.guide.href}).`, "")
  }
  if (group.intro) parts.push(group.intro, "")
  for (const name of group.commands) {
    const cmd = byName.get(name)
    if (!cmd) throw new Error(`group ${group.slug}: unknown command ${name}`)
    parts.push(commandSection(cmd, seen, "##"), "")
  }
  return parts.join("\n").replace(/\n{3,}/g, "\n\n")
}

function indexPage(schema: Schema): string {
  const byName = new Map(schema.commands.map((c) => [c.command, c]))
  const lines: string[] = [
    frontmatter("CLI reference", "Every `ton` command, flag, subcommand and example, generated from the CLI itself."),
    "",
    HEADER,
    "",
    "`ton` talks to the same API as the web and desktop apps. Everything you can do in the UI you can do from a terminal, and every thread ton618 starts has `ton` on its `PATH` with its own context in the environment, so agents use it to coordinate each other.",
    "",
    "```bash",
    schema.usage,
    "```",
    "",
    `This reference covers ton ${schema.version} (${schema.commandCount} commands). It is generated from \`ton agent-context\`, which prints the same data as JSON; agents should prefer that over scraping help text.`,
    "",
    "## Global flags",
    "",
    flagTable(schema.globalFlags),
    "",
    "## Output modes",
    "",
    "- **Default**: human-readable tables and colors, with prompts for destructive actions.",
    "- **`--json`**: the raw API payload, for scripts and `jq`.",
    "- **`--ai`**: strict non-interactive mode for agents. Plain text, no prompts, no spinners. Destructive commands require `--yes`.",
    "",
    "## Environment",
    "",
    "| Variable | Meaning |",
    "| --- | --- |",
    "| `TON618_API_URL` | Server base URL (default `http://127.0.0.1:8618`). |",
    "| `TON618_TOKEN` | Bearer token: an API key (`ton_sk_…`), a CLI session, or the local secret. |",
    "| `TON618_THREAD_ID` | Set inside every agent thread; `me` resolves to it. |",
    "| `TON618_BOT_ID` / `TON618_CAPTAIN_ID` | Set inside bot threads and their crew; the default bot for `ton bots`, `ton issues`, `ton prs`. |",
    "| `TON618_PROJECT_ID` | The thread's project; the default for `--project`. |",
    "| `TON618_ISSUE_CODE` | The issue a crew thread works on; `ton prs create` links to it. |",
    "| `TON618_MACHINE_ID` | Set on cloud machines. |",
    "",
    "On the computer running the server in local mode, `ton` reads `~/.ton618/local-secret` automatically, so no token is needed. After `ton login`, credentials live in `~/.ton618/config.json`.",
    "",
    "## Commands",
    "",
    "| Page | Commands |",
    "| --- | --- |",
  ]
  for (const g of GROUPS) {
    const names = g.commands.map((n) => {
      const c = byName.get(n)
      return c ? code(`ton ${c.command}`) : n
    })
    lines.push(`| [${g.title}](/docs/cli/${g.slug}) | ${names.join(", ")} |`)
  }
  lines.push("")
  return lines.join("\n")
}

function main() {
  const schema = loadSchema()
  const covered = new Set(GROUPS.flatMap((g) => g.commands))
  const missing = schema.commands.map((c) => c.command).filter((c) => !covered.has(c))
  if (missing.length) throw new Error(`commands without a reference page: ${missing.join(", ")}`)

  const files = new Map<string, string>()
  files.set("index.mdx", indexPage(schema))
  for (const g of GROUPS) files.set(`${g.slug}.mdx`, groupPage(g, schema))
  files.set(
    "meta.json",
    `${JSON.stringify({ title: "CLI reference", pages: ["index", ...GROUPS.map((g) => g.slug)] }, null, 2)}\n`,
  )

  if (check) {
    const stale: string[] = []
    for (const [name, body] of files) {
      const p = join(outDir, name)
      if (!existsSync(p) || readFileSync(p, "utf8") !== body) stale.push(name)
    }
    if (existsSync(outDir)) {
      for (const f of readdirSync(outDir)) if (!files.has(f)) stale.push(`${f} (extra)`)
    }
    if (stale.length) {
      console.error(`CLI reference is stale: ${stale.join(", ")}. Run \`bun run gen:cli\`.`)
      process.exit(1)
    }
    console.log("CLI reference is up to date.")
    return
  }

  rmSync(outDir, { recursive: true, force: true })
  mkdirSync(outDir, { recursive: true })
  for (const [name, body] of files) writeFileSync(join(outDir, name), body)
  console.log(`gen-cli: ${files.size} files, ${schema.commandCount} commands -> content/docs/cli`)
}

main()
