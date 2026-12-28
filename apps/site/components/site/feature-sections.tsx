import type { FeaturePageSlug } from "@/lib/site"

export type FeatureSection = {
  id: string
  title: string
  body: string
  /** The feature's own page under /features/<slug>, when it has one. */
  page?: FeaturePageSlug
  points: { title: string; body: string }[]
  /** Docs path under DOCS_URL. */
  docs: string
  useCases: string[]
}

/** One entry per section on /features. Ids match FEATURES in lib/site.ts. */
export const FEATURE_SECTIONS: FeatureSection[] = [
  {
    id: "threads",
    page: "threads",
    title: "Plan first. Steer while it runs.",
    body: "A thread is one agent working on one task. Ask for a plan with /plan and approve it before a file changes. Send a message mid-turn and it steers the running turn instead of stopping it.",
    points: [
      {
        title: "Plan mode",
        body: "The agent explores read-only, then shows a plan card. Build it, request changes or edit it.",
      },
      {
        title: "Slash commands and skills",
        body: "/plan, /side for a side chat, /compact, /fast, plus every SKILL.md in your repo or home folder.",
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
    page: "captains",
    title: "A captain runs the crew.",
    body: "A captain is a long-lived agent with its own instructions, memory and crew rules. Give it a goal and it starts crew threads, steers them, tracks the work as issues, and asks you when a decision is yours.",
    points: [
      {
        title: "A home folder",
        body: "SOUL.md, MEMORY.md, CREW.md and NOTES.md, editable in the panel or with ton bot.",
      },
      {
        title: "Needs you, not noise",
        body: "When it needs a decision, it asks a question on the issue and sets it to needs_you.",
      },
      {
        title: "Choose where crew run",
        body: "The captain's settings hold the place, the agent and the model for new crew.",
      },
    ],
    docs: "agent/bots",
    useCases: ["Release trains", "Bug bashes", "Multi-repo changes"],
  },
  {
    id: "fleet",
    title: "The whole fleet on one board.",
    body: "Every thread in the workspace, grouped by state: working, waiting and idle. Captains with their crew and the active background tasks are on the same page.",
    points: [
      {
        title: "Working first",
        body: "Running threads come first, then the ones that wait for an answer or an approval.",
      },
      {
        title: "Filters",
        body: "Narrow the list to working, waiting or idle.",
      },
      {
        title: "From the terminal",
        body: "ton fleet --attention lists the threads that wait for an answer or an approval.",
      },
    ],
    docs: "agent/fleet",
    useCases: ["Morning check-ins", "Running many repos"],
  },
  {
    id: "issues",
    title: "Issues your agents can update.",
    body: "A native tracker built for people and agents together. Issues have codes like TON-12, sub-issues, priorities, labels, due dates, comments and an activity timeline, and link to the threads and PRs doing the work.",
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
    docs: "agent/issues",
    useCases: ["Sprint planning", "Tracking crew work"],
  },
  {
    id: "pull-requests",
    title: "Review the diff. Ship the stack.",
    body: "Read uncommitted changes file by file next to the conversation that made them. Open a PR from a thread with its issue linked, stack PRs on each other, and rebase the whole chain in one command.",
    points: [
      {
        title: "Changes tab",
        body: "Split or unified diffs, per-file review state, changes made outside the app picked up live.",
      },
      {
        title: "Stacked PRs",
        body: "ton prs create --stack-on opens a PR on top of another one. A linked issue moves to in_review.",
      },
      {
        title: "One-command restack",
        body: "ton prs restack --push rebases every open PR in the stack, bottom up.",
      },
    ],
    docs: "agent/pull-requests",
    useCases: ["Large features in small PRs", "Code review"],
  },
  {
    id: "machines",
    page: "machines",
    title: "Run it where you want.",
    body: "Your own computer, an SSH host or a Cloud sandbox: you pick one per thread. A sandbox pauses when it is idle and wakes with the next message.",
    points: [
      {
        title: "Cloud sandboxes",
        body: "A Linux sandbox per thread, set up from .ton618/setup.json. A self-hosted server can use its own provider.",
      },
      {
        title: "SSH hosts",
        body: "Add a host with its address and a key. The key is stored encrypted, and the host key is checked on every connection.",
      },
      {
        title: "Your devices",
        body: "Add a Mac or a Linux computer with the desktop app or one command. It stays connected in the background.",
      },
    ],
    docs: "workspace/machines",
    useCases: ["Heavy builds", "Parallel work", "Work away from your computer"],
  },
  {
    id: "browser",
    title: "Agents can use a browser, too.",
    body: "The desktop app embeds Chromium, and agents can drive it with ton browser when the ton618 server runs on the same computer. They open a page, read the accessibility tree, click, fill, run JS and take screenshots.",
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
    body: "TON 618 drives the real Claude Code, Codex and OpenCode CLIs, so their tools and skills keep working. Models come from the subscriptions on your computer, your own API keys, or our Official models.",
    points: [
      {
        title: "Subscriptions",
        body: "The plans you are signed in to on your own computer, with 5h and 7d quota in the model picker. They are personal and do not run in Cloud.",
      },
      {
        title: "Your keys",
        body: "Anthropic, OpenAI, OpenRouter or any compatible endpoint, for you alone or for the workspace. The keys stay on the server.",
      },
      {
        title: "Official models",
        body: "GPT, DeepSeek, GLM and MiniMax without a key of your own. The hosted service has a small free amount each month.",
      },
    ],
    docs: "get-started/models",
    useCases: ["Mixing providers", "Cost control"],
  },
  {
    id: "connectors",
    title: "Work comes in from Lark and GitHub.",
    body: "A connector brings outside conversations to an agent and sends its answers back. Add a Lark or Feishu bot under Captains → Connectors by scanning a QR code.",
    points: [
      {
        title: "GitHub",
        body: "On a server you run for yourself, @ton618 mentions on issues and PRs reach an agent, read through your gh login.",
      },
      {
        title: "Lark / Feishu",
        body: "Direct messages, group mentions and topics. It needs no public address. A workstream can connect one group.",
      },
      {
        title: "MCP",
        body: "Workspace MCP servers are handed to Claude Code and OpenCode on every turn.",
      },
    ],
    docs: "integrations/lark",
    useCases: ["Triage from chat", "Issue bots"],
  },
  {
    id: "cli",
    title: "The same work, from a terminal.",
    body: "The ton CLI talks to the same API as the UI. Every thread gets its own identity in the environment, so agents can start, steer and check on each other, and you can script the rest. A few decisions, such as approving a budget, stay in the app.",
    points: [
      {
        title: "Built for agents",
        body: "--ai prints plain text, --json prints structured output.",
      },
      {
        title: "What it covers",
        body: "Threads, captains, issues, PRs, worktrees, devices, Cloud sandboxes, browser, models and billing.",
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
    body: "The same app ships as a desktop app for macOS and Linux, and as a web app. On Windows, use the web app. The layout fits a phone, so you can check the fleet and approve a plan on the go.",
    points: [
      {
        title: "Desktop",
        body: "Tabs, an embedded browser, and a background service that keeps your computer connected.",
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
