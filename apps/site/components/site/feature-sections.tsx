import { MessageSquare, Plug } from "lucide-react"
import { GitHubLogo } from "@ton618/ui/icons/logos"

import type { ShotName } from "@/components/site/shots"

export type FeatureSection = {
  id: string
  title: string
  body: string
  shot?: ShotName
  alt?: string
  /** Pair the main shot with the phone screenshot. */
  phone?: boolean
  visual?: "cli" | "connectors" | "browser"
  points: { title: string; body: string }[]
  /** Docs path under DOCS_URL. */
  docs: string
  useCases: string[]
}

/** One entry per section on /features. Ids match FEATURES in lib/site.ts. */
export const FEATURE_SECTIONS: FeatureSection[] = [
  {
    id: "threads",
    title: "Plan first. Steer while it runs.",
    body: "A thread is one agent working on one task. Ask for a plan with /plan and approve it before a file changes. Send a message mid-turn and it steers the running turn instead of stopping it.",
    shot: "plan",
    alt: "A /plan turn: the agent's proposed approach and a plan card with Request changes, View plan and Build",
    points: [
      {
        title: "Plan mode",
        body: "The agent explores read-only, then shows a plan card. Build it, request changes or edit it.",
      },
      {
        title: "Slash commands and skills",
        body: "/plan, /btw for a side question, /compact, /fast, plus every SKILL.md in your repo or home folder.",
      },
      {
        title: "Edit, rewind, resume",
        body: "Rewind to an earlier turn, edit a prompt, and pick up the same session later.",
      },
    ],
    docs: "agent/plan-mode",
    useCases: ["Risky refactors", "Unfamiliar codebases", "Long migrations"],
  },
  {
    id: "subagents",
    title: "See every subagent it spawns.",
    body: "When Claude Code fans out with Task, each subagent shows up as its own card with tokens and duration. Open one in a side panel to read its prompt, model and full run.",
    shot: "subagents",
    alt: "Two completed Explore subagent cards with token counts and durations above the agent's coverage summary",
    points: [
      {
        title: "Cards in the transcript",
        body: "Running, done or failed, with the subagent type and a one-line brief.",
      },
      {
        title: "Side panel",
        body: "The subagent's own transcript, next to the thread that started it.",
      },
      {
        title: "Background tasks",
        body: "Subagents, shells and monitors are listed on the Fleet board and stoppable with ton tasks.",
      },
    ],
    docs: "agent/subagents",
    useCases: ["Codebase research", "Parallel audits"],
  },
  {
    id: "captains",
    title: "A Captain runs the crew.",
    body: "A Captain is a long-lived agent with its own soul, memory and crew rules. Give it a goal and it spawns crew threads on any agent or machine, steers them, keeps one issue per thread, and pings you only when a decision is yours.",
    shot: "captain",
    alt: "A Captain thread reporting release status, with its panel listing the issue that needs you, two in progress and three crew threads",
    points: [
      {
        title: "A home folder",
        body: "SOUL.md, MEMORY.md, CREW.md and NOTES.md, editable in the panel or with ton bot.",
      },
      {
        title: "Needs you, not noise",
        body: "When it's blocked it sets the issue to needs_you and says exactly what it needs.",
      },
      {
        title: "Crew on any machine",
        body: "Crew inherit the Captain's machine, model and project unless you pin them.",
      },
    ],
    docs: "bots",
    useCases: ["Release trains", "Bug bashes", "Multi-repo changes"],
  },
  {
    id: "fleet",
    title: "The whole fleet on one board.",
    body: "Every thread in the workspace, grouped by what it needs: needs you, working, waiting and idle. Captains with their crew, background tasks, machines and cost sit on the same page.",
    shot: "fleet",
    alt: "The Fleet board with state counts, a plan waiting for review, the Release Bot Captain and the thread list with machines and cost",
    points: [
      {
        title: "Needs you first",
        body: "Plans to approve and questions to answer rise to the top.",
      },
      {
        title: "Filters",
        body: "Narrow the list to working, needs you, waiting or idle.",
      },
      {
        title: "From the terminal",
        body: "ton fleet --attention prints the same picture for scripts and agents.",
      },
    ],
    docs: "bots/fleet",
    useCases: ["Morning check-ins", "Running many repos"],
  },
  {
    id: "issues",
    title: "Issues your agents can update.",
    body: "A native tracker built for people and agents together. Issues have codes like TON-12, sub-issues, priorities, labels, due dates, comments and an activity timeline, and link to the threads and PRs doing the work.",
    shot: "captain",
    alt: "A Captain's panel grouping issues into Needs you and In progress, each linked to the crew thread working on it",
    points: [
      {
        title: "Fixed statuses",
        body: "todo, in_progress, in_review, done, cancelled, plus needs_you for escalations.",
      },
      {
        title: "Agents keep them current",
        body: "Crew comment and change status with ton issues as they work.",
      },
      {
        title: "Import from GitHub",
        body: "Pull existing GitHub issues into a project with one command.",
      },
    ],
    docs: "work/issues",
    useCases: ["Sprint planning", "Tracking crew work"],
  },
  {
    id: "pull-requests",
    title: "Review the diff. Ship the stack.",
    body: "Read uncommitted changes file by file next to the conversation that made them. Open a PR from a thread with its issue linked, stack PRs on each other, and rebase the whole chain in one command.",
    shot: "diffDark",
    alt: "The Changes view in dark mode: a file list and the diff of README.md and a Go test",
    points: [
      {
        title: "Changes tab",
        body: "Split or unified diffs, per-file review state, changes made outside the app picked up live.",
      },
      {
        title: "Stacked PRs",
        body: "ton prs create --stack-on links the PR and moves its issue to in_review.",
      },
      {
        title: "One-command restack",
        body: "ton prs restack --push rebases every open PR in the stack, bottom up.",
      },
    ],
    docs: "work/pull-requests",
    useCases: ["Large features in small PRs", "Code review"],
  },
  {
    id: "machines",
    title: "Run it on the right machine.",
    body: "Your laptop, an SSH devbox, a paired workstation or a cloud machine: every thread works the same way on each. Cloud machines sleep when idle, wake on the next message and keep portable checkpoints.",
    shot: "machines",
    alt: "The Machines page: a sleeping Docker cloud machine, SSH devboxes and the local device",
    points: [
      {
        title: "Cloud machines",
        body: "Containers on Docker or Cloudflare, with project setup scripts and prebuilds.",
      },
      {
        title: "SSH devboxes",
        body: "Read from ~/.ssh/config, with a shared ControlMaster and Kerberos/GSSAPI.",
      },
      {
        title: "Your devices",
        body: "Pair any computer with ton618-daemon and an approval code.",
      },
    ],
    docs: "workspace/machines",
    useCases: ["Heavy builds", "Untrusted code", "Always-on agents"],
  },
  {
    id: "browser",
    title: "Agents can use a browser, too.",
    body: "The desktop app embeds Chromium, and any thread can drive it with ton browser, whether the thread runs locally, over SSH or on a cloud machine. Open a page, read the accessibility tree, click, fill, run JS and take screenshots.",
    visual: "browser",
    points: [
      {
        title: "Accessibility snapshots",
        body: "Elements come back with refs, so agents click by ref instead of guessing coordinates.",
      },
      {
        title: "Console and screenshots",
        body: "Read console logs and capture the page to check the work.",
      },
      {
        title: "Tabs you can see",
        body: "The agent's tabs open in your desktop app, so you can watch or take over.",
      },
    ],
    docs: "workspace/browser",
    useCases: ["UI verification", "End-to-end checks", "Screenshots for PRs"],
  },
  {
    id: "models",
    title: "Your agents. Your models.",
    body: "TON 618 drives the real Claude Code, Codex and OpenCode CLIs, so their tools and skills keep working. Models come from the subscriptions on your machine, your own API keys, or a gateway.",
    shot: "models",
    alt: "Models & Connections settings: connected Codex and OpenCode accounts and the gateway relay",
    points: [
      {
        title: "Subscriptions",
        body: "Signed-in Claude Code and Codex plans, with 5h and 7d quota shown in the model picker.",
      },
      {
        title: "Your keys",
        body: "Anthropic, OpenAI, OpenRouter or any OpenAI-compatible endpoint.",
      },
      {
        title: "Routes",
        body: "Model calls from any machine route through the gateway, so keys never leave the control plane.",
      },
    ],
    docs: "get-started/models",
    useCases: ["Mixing providers", "Cost control"],
  },
  {
    id: "connectors",
    title: "Work comes in from GitHub and Lark.",
    body: "Connectors route outside conversations into a Captain's thread and send its replies back. Mention @ton618 on a GitHub issue or PR, or message the bot in Lark, and the Captain picks it up.",
    visual: "connectors",
    points: [
      {
        title: "GitHub",
        body: "@ton618 mentions on issues and PRs, through a GitHub App with webhooks or your gh login.",
      },
      {
        title: "Lark / Feishu",
        body: "DMs, group mentions and thread replies over a persistent long connection.",
      },
      {
        title: "MCP",
        body: "Workspace MCP servers are handed to Claude Code and OpenCode on every turn.",
      },
    ],
    docs: "integrations/github",
    useCases: ["Triage from chat", "Issue bots"],
  },
  {
    id: "cli",
    title: "Everything in the app is in ton.",
    body: "The ton CLI talks to the same API as the UI. Every thread gets its own identity in the environment, so agents can spawn, steer and check on each other, and you can script the rest.",
    visual: "cli",
    points: [
      {
        title: "Built for agents",
        body: "--ai prints plain text, --json prints structured output.",
      },
      {
        title: "The whole surface",
        body: "Threads, Captains, issues, PRs, worktrees, machines, browser, models and billing.",
      },
      {
        title: "Self-describing",
        body: "ton agent-context dumps the whole command tree as JSON.",
      },
    ],
    docs: "cli",
    useCases: ["Automation", "Agent-to-agent coordination"],
  },
  {
    id: "apps",
    title: "On your desktop and your phone.",
    body: "The same app ships as an Electron desktop app for macOS, Linux and Windows, and as a web app served by the server. The layout fits a phone, so you can check the fleet and approve a plan on the go.",
    shot: "thread",
    alt: "A thread transcript in the desktop app with file change cards and the composer",
    phone: true,
    points: [
      {
        title: "Desktop",
        body: "Multi-tab windows, the embedded browser and auto-update.",
      },
      {
        title: "Web",
        body: "Served by the Go server on one port. Open it from any browser.",
      },
      {
        title: "Phone",
        body: "The responsive layout covers threads, the Fleet board and approvals.",
      },
    ],
    docs: "get-started/install",
    useCases: ["Approvals on the go", "Shared team servers"],
  },
]

const CLI_LINES = [
  { cmd: "ton fleet --attention", note: "what needs a human right now" },
  {
    cmd: 'ton threads create --crew --harness codex --title "Fix flaky tests"',
    note: "spawn crew",
  },
  { cmd: 'ton threads steer abe88bb5 "Skip the UI tests"', note: "steer mid-turn" },
  { cmd: "ton issues update TON-12 --status needs_you", note: "escalate" },
  { cmd: "ton prs create --stack-on 42 --issue TON-12", note: "stacked PR" },
  { cmd: "ton prs restack --push", note: "rebase the stack" },
  { cmd: "ton machines create --name sandbox --size small", note: "cloud machine" },
  { cmd: "ton browser open http://localhost:5178", note: "drive the browser" },
] as const

export function CliVisual() {
  return (
    <div
      className="overflow-hidden rounded-2xl border border-border-2 bg-[oklch(0.16_0.002_270)] text-[oklch(0.92_0.002_270)]"
      style={{ boxShadow: "var(--shot-shadow)" }}
    >
      <div className="flex items-center gap-2 border-b border-white/10 px-4 py-3">
        <span className="flex gap-1.5" aria-hidden>
          <span className="size-2.5 rounded-full bg-white/15" />
          <span className="size-2.5 rounded-full bg-white/15" />
          <span className="size-2.5 rounded-full bg-white/15" />
        </span>
        <span className="ml-2 font-mono text-[12px] text-white/45">
          ~/repo · zsh
        </span>
      </div>
      <pre className="overflow-x-auto p-5 font-mono text-[12.5px] leading-[2] sm:p-6 sm:text-[13px]">
        {CLI_LINES.map((l) => (
          <div key={l.cmd} className="flex gap-6 whitespace-pre">
            <span>
              <span className="text-white/35">$ </span>
              {l.cmd}
            </span>
            <span className="hidden text-white/35 xl:inline"># {l.note}</span>
          </div>
        ))}
        <div className="mt-2 text-white/35">
          $ <span className="terminal-caret inline-block h-[1.1em] w-[0.55em] translate-y-[0.2em] bg-white/70" />
        </div>
      </pre>
    </div>
  )
}

export function ConnectorsVisual() {
  return (
    <div className="grid gap-4 md:grid-cols-[1fr_auto_1fr] md:items-center">
      <div className="flex flex-col gap-3">
        <ConnectorCard
          icon={<GitHubLogo size={18} />}
          source="GitHub · issue #212"
          text="@ton618 can you reproduce this on main and open a fix?"
        />
        <ConnectorCard
          icon={<MessageSquare aria-hidden className="size-[18px]" />}
          source="Lark · #release"
          text="@Release Captain what's left before v1.6?"
        />
        <ConnectorCard
          icon={<Plug aria-hidden className="size-[18px]" />}
          source="MCP · workspace"
          text="linear, sentry, postgres: passed to every turn"
          muted
        />
      </div>
      <div aria-hidden className="hidden h-px w-16 bg-border-2 md:block" />
      <div className="rounded-2xl border border-border-2 bg-card p-5" style={{ boxShadow: "var(--shot-shadow)" }}>
        <p className="font-mono text-[11.5px] tracking-[0.08em] text-faint uppercase">
          Release Captain
        </p>
        <p className="mt-3 text-[14.5px] leading-[1.6]">
          Reproduced on main. I opened TON-31 and started a crew thread on the
          cloud machine; I&apos;ll reply on the issue with the PR.
        </p>
        <p className="mt-4 font-mono text-[12px] text-muted-foreground">
          → ton connectors reply · GitHub, Lark
        </p>
      </div>
    </div>
  )
}

function ConnectorCard({
  icon,
  source,
  text,
  muted = false,
}: {
  icon: React.ReactNode
  source: string
  text: string
  muted?: boolean
}) {
  return (
    <div className="flex gap-3 rounded-2xl border border-border bg-card p-4">
      <span className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-surface">
        {icon}
      </span>
      <span className="min-w-0">
        <span className="block font-mono text-[11.5px] text-faint">{source}</span>
        <span
          className={
            muted
              ? "mt-0.5 block text-[14px] text-muted-foreground"
              : "mt-0.5 block text-[14px]"
          }
        >
          {text}
        </span>
      </span>
    </div>
  )
}

const SNAPSHOT = [
  '- heading "Workspace settings" [level=1]',
  '- textbox "Display name" [ref=e9]',
  '- combobox "Default model" [ref=e11]',
  '- button "Save changes" [ref=e14]',
]

export function BrowserVisual() {
  return (
    <div className="grid gap-4 lg:grid-cols-[1.25fr_1fr]">
      <div
        aria-hidden
        className="overflow-hidden rounded-2xl border border-border-2 bg-card"
        style={{ boxShadow: "var(--shot-shadow)" }}
      >
        <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
          <span className="flex gap-1.5">
            <span className="size-2.5 rounded-full bg-border-2" />
            <span className="size-2.5 rounded-full bg-border-2" />
            <span className="size-2.5 rounded-full bg-border-2" />
          </span>
          <span className="ml-1 rounded-md border border-border bg-surface px-2.5 py-1 text-[12px] text-muted-foreground">
            Settings
          </span>
          <span className="flex-1 truncate rounded-md bg-surface px-3 py-1 font-mono text-[12px] text-muted-foreground">
            localhost:5178/settings
          </span>
        </div>
        <div className="p-6 sm:p-8">
          <p className="text-[18px] font-[500]">Workspace settings</p>
          <div className="mt-6 grid gap-4">
            <label className="grid gap-1.5 text-[13px] text-muted-foreground">
              Display name
              <span className="flex h-9 items-center rounded-lg border-2 border-foreground/70 bg-background px-3 text-[14px] text-foreground">
                Atlas
              </span>
            </label>
            <label className="grid gap-1.5 text-[13px] text-muted-foreground">
              Default model
              <span className="flex h-9 items-center rounded-lg border border-border bg-background px-3 text-[14px] text-foreground">
                Claude Opus 5.5
              </span>
            </label>
          </div>
          <span className="mt-6 inline-flex h-9 items-center rounded-lg bg-foreground px-4 text-[14px] text-background">
            Save changes
          </span>
        </div>
      </div>
      <div className="overflow-hidden rounded-2xl border border-border-2 bg-[oklch(0.16_0.002_270)] font-mono text-[12.5px] leading-[1.9] text-[oklch(0.92_0.002_270)]">
        <div className="border-b border-white/10 px-4 py-2.5 text-[12px] text-white/45">
          crew thread · cloud machine
        </div>
        <pre className="overflow-x-auto p-5">
          <span className="text-white/35">$ </span>ton browser open localhost:5178/settings{"\n"}
          <span className="text-white/35">$ </span>ton browser snapshot{"\n"}
          {SNAPSHOT.map((l) => (
            <span key={l} className="text-white/50">
              {"  "}
              {l}
              {"\n"}
            </span>
          ))}
          <span className="text-white/35">$ </span>ton browser fill e9 &quot;Atlas&quot;{"\n"}
          <span className="text-white/35">$ </span>ton browser click e14{"\n"}
          <span className="text-white/35">$ </span>ton browser screenshot{"\n"}
          <span className="text-white/50">  saved settings.png</span>
        </pre>
      </div>
    </div>
  )
}
