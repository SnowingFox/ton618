import type { ShotName } from "@/components/site/shots"

export type FeatureSection = {
  id: string
  title: string
  body: string
  shot?: ShotName
  alt?: string
  /** Shown instead of `shot` in dark mode (same dimensions). */
  darkShot?: ShotName
  /** A phone screenshot shown next to the main one. */
  phone?: ShotName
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
    alt: "A /plan turn: the agent's proposed approach and a plan with Request changes, View plan and Build",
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
    alt: "A Captain (Release Bot) reporting release status, with its panel listing the issue that needs you, the issues in progress, its crew threads and a pull request stack",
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
    alt: "The Fleet board with state counts, the plan, approval and question that need you, the Release Bot Captain and its background tasks",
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
    shot: "issues",
    alt: "The Issues board: issues grouped into Needs you and In progress, with linked pull requests, sub-issue progress and assignees",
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
    shot: "diffLight",
    darkShot: "diffDark",
    alt: "The Changes view reviewing an uncommitted diff of README.md and a Go test on a feature branch",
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
    shot: "browser",
    alt: "The desktop app's built-in browser: a tab the agent opened with ton browser open, next to its thread",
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
    shot: "connectors",
    alt: "Lark / Feishu settings: a connected Feishu bot and a GitHub issue and PR trigger routed to the same bot",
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
    shot: "cli",
    alt: "The ton CLI in a terminal: a bot's crew, a pull request stack and open issues",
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
    alt: "A crew thread: the agent's summary, a file changes card and the composer with the model and worktree branch",
    phone: "phoneThread",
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
