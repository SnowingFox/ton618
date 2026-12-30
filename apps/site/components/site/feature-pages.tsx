import {
  MiniBubble,
  MiniComposer,
  MiniCrewList,
  MiniDiff,
  MiniFleet,
  MiniIssues,
  MiniLarkChat,
  MiniMachines,
  MiniModelPicker,
  MiniNeedsYou,
  MiniPhone,
  MiniPlan,
  MiniPrStack,
  MiniSubagents,
  MiniTerminal,
} from "@/components/site/mini-ui"
import type { WindowName } from "@/components/site/product-windows"
import type { FeaturePageSlug } from "@/lib/site"

export type DetailCard = {
  title: string
  body: string
  mock: React.ReactNode
}

export type DetailSection = {
  id: string
  title: string
  body: string
  cards: DetailCard[]
}

export type FeaturePage = {
  slug: FeaturePageSlug
  eyebrow: string
  title: string
  lede: { strong: string; rest: string }
  description: string
  docs: string
  window: { name: WindowName; caption: string; note?: string }
  sections: DetailSection[]
}

const CREW = [
  { title: "Migrate invoices table", meta: "Opus 5.5 · TON-12", state: "done" as const, harness: "claude" as const },
  { title: "Backfill billing events", meta: "GPT-6.2 Sol · TON-13", state: "working" as const, harness: "codex" as const },
  { title: "Update the Stripe client", meta: "Opus 5.5 · TON-14", state: "working" as const, harness: "claude" as const },
]

/** Content for /features/<slug>. Every claim here is in the docs. */
export const FEATURE_PAGE_CONTENT: Record<FeaturePageSlug, FeaturePage> = {
  threads: {
    slug: "threads",
    eyebrow: "Threads",
    title: "One agent, one task, fully in view.",
    lede: {
      strong: "A thread is a conversation with one coding agent.",
      rest: "Plan before a file changes, steer while it runs, and read the diff next to the turn that made it.",
    },
    description:
      "Threads in TON 618: plan mode, steering mid-turn, subagents, slash commands and skills, rewind, and reviewing changes file by file.",
    docs: "agent/threads",
    window: { name: "plan", caption: "The plan waits for your yes.", note: "Build it, ask for changes, or open it and edit the steps." },
    sections: [
      {
        id: "plan",
        title: "Plan first",
        body: "Ask for a plan with /plan. The agent explores read-only and comes back with steps you can build, change or edit.",
        cards: [
          {
            title: "A plan card",
            body: "Build it as written, request changes in a sentence, or open it and edit the steps yourself.",
            mock: <MiniPlan className="w-full max-w-[360px]" />,
          },
          {
            title: "Commands and skills",
            body: "/plan, /side for a side chat, /compact and every SKILL.md in your repo or home folder.",
            mock: (
              <MiniComposer
                className="w-full max-w-[360px]"
                text="/plan rate-limit the public API"
              />
            ),
          },
        ],
      },
      {
        id: "steer",
        title: "Steer, don't stop",
        body: "A message sent while the agent works never cancels the turn. It reaches the agent at its next step.",
        cards: [
          {
            title: "Send without interrupting",
            body: "The steer waits above the composer until the harness picks it up, so you can still edit or remove it.",
            mock: (
              <div className="flex w-full max-w-[360px] flex-col items-end gap-3">
                <MiniBubble>Skip the UI tests for now</MiniBubble>
                <MiniComposer className="w-full" placeholder="Steer without interrupting" />
              </div>
            ),
          },
          {
            title: "Subagents you can open",
            body: "Each Task the agent spawns is a card with tokens and time. Open it to read the whole run.",
            mock: <MiniSubagents className="w-full max-w-[360px]" />,
          },
        ],
      },
      {
        id: "review",
        title: "Review and ship",
        body: "Read the changes file by file, then open a PR with its issue linked and stack the next one on top.",
        cards: [
          {
            title: "The Changes tab",
            body: "Split or unified diffs, per-file review state, and edits made outside the app picked up live.",
            mock: (
              <MiniDiff
                className="w-full max-w-[380px]"
                file="middleware/limit.go"
                lines={[
                  { t: " ", s: "func limit(n int) Handler {" },
                  { t: "-", s: "  return next" },
                  { t: "+", s: "  b := bucket.New(n, time.Minute)" },
                  { t: "+", s: "  return b.Wrap(next)" },
                  { t: " ", s: "}" },
                ]}
              />
            ),
          },
          {
            title: "Stacked PRs",
            body: "Stack a PR on another and rebase the whole chain bottom up with ton prs restack.",
            mock: <MiniPrStack className="w-full max-w-[380px]" />,
          },
        ],
      },
    ],
  },

  captains: {
    slug: "captains",
    eyebrow: "Captains & crew",
    title: "A lead agent runs the crew for you.",
    lede: {
      strong: "Give a captain a goal.",
      rest: "It splits the work into crew threads, checks what they hand back, and asks you when a decision is yours.",
    },
    description:
      "Captains in TON 618: a long-lived lead agent with its own soul and memory that runs crew threads, tracks issues and PRs, and escalates only what needs you.",
    docs: "agent/bots",
    window: { name: "captain", caption: "Three pull requests are ready, two questions wait.", note: "What needs you is one button above the message box." },
    sections: [
      {
        id: "crew",
        title: "One agent runs the crew",
        body: "Each crew thread gets its own issue and, when asked, its own worktree and branch.",
        cards: [
          {
            title: "Splits the work",
            body: "A goal becomes crew threads on Claude Code, Codex or OpenCode, each with an issue like TON-12.",
            mock: <MiniCrewList className="w-full max-w-[360px]" rows={CREW} />,
          },
          {
            title: "Tracks it as issues",
            body: "Crew update status and comment with ton issues as they work, so the board stays current.",
            mock: <MiniIssues className="w-full max-w-[380px]" />,
          },
        ],
      },
      {
        id: "needs-you",
        title: "Only what needs you",
        body: "When the captain needs a decision, it asks a question on the issue and sets it to needs_you.",
        cards: [
          {
            title: "Needs you, not noise",
            body: "The Needs you button above the message box collects the open questions of the whole crew.",
            mock: <MiniNeedsYou className="w-full max-w-[320px]" />,
          },
          {
            title: "The whole fleet on one board",
            body: "Every thread grouped by state: working, waiting and idle.",
            mock: <MiniFleet className="w-full max-w-[320px]" />,
          },
        ],
      },
      {
        id: "anywhere",
        title: "Steer from anywhere",
        body: "Write from the app, from Lark, from your phone's browser or from a shell.",
        cards: [
          {
            title: "From Lark",
            body: "Under Captains → Connectors, a bot gets an agent of its own. It answers direct messages and group @-mentions in the same chat.",
            mock: <MiniLarkChat className="w-full max-w-[360px]" />,
          },
          {
            title: "From any screen",
            body: "The web app fits a phone: read what needs you and answer it away from your desk.",
            mock: <MiniPhone className="translate-y-12" />,
          },
        ],
      },
      {
        id: "lasting",
        title: "Built to last",
        body: "A captain keeps a home folder and a memory, so it remembers how you like to work.",
        cards: [
          {
            title: "A home folder",
            body: "SOUL.md for who it is, MEMORY.md for durable facts, CREW.md for rules every crew thread reads, NOTES.md for drafts.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "ls ~/.ton618/bots/release-8ae5/" },
                  { out: "CREW.md  MEMORY.md  NOTES.md  SOUL.md" },
                  { cmd: "ton bot crew-rules --set-file CREW.md" },
                  { out: "Saved CREW.md (412 bytes)", dim: true },
                ]}
              />
            ),
          },
          {
            title: "Choose where crew run",
            body: "The captain's settings hold the place, the agent and the model for new crew.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "build-box", kind: "ssh", detail: "2 crew threads", state: "busy" },
                  { name: "Cloud sandbox", kind: "cloud", detail: "1 crew thread", state: "online" },
                ]}
              />
            ),
          },
        ],
      },
    ],
  },

  machines: {
    slug: "machines",
    eyebrow: "Devices & Cloud",
    title: "Agents run where you choose.",
    lede: {
      strong: "Your own computer, an SSH host or a Cloud sandbox.",
      rest: "You pick the place for each thread. A sandbox pauses when it is idle and wakes with the next message.",
    },
    description:
      "Where agents run in TON 618: your own computers, SSH hosts with their own key, and Cloud sandboxes that pause when idle and wake with the next message.",
    docs: "workspace/machines",
    window: { name: "snapshot", caption: "One snapshot per project, for the whole workspace.", note: "New sandboxes start from it." },
    sections: [
      {
        id: "where",
        title: "Your computer or Cloud",
        body: "Pick the place per thread, and tell a captain where its crew should run.",
        cards: [
          {
            title: "Your own computers",
            body: "Add a Mac or a Linux computer with the desktop app or one command. An SSH host needs its address and a key, and the server connects to it.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "MacBook Pro", kind: "local", detail: "This computer", state: "busy" },
                  { name: "build-box", kind: "ssh", detail: "SSH · dev@build.example.com", state: "online" },
                ]}
              />
            ),
          },
          {
            title: "Cloud sandboxes",
            body: "A Cloud thread gets a Linux sandbox with your repository. The project's .ton618/setup.json says how it gets ready.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "Rate-limit the public API", kind: "cloud", detail: "acme/api · TH-12", state: "online" },
                  { name: "Retry failed webhooks", kind: "cloud", detail: "acme/api · TH-15", state: "sleeping" },
                ]}
              />
            ),
          },
        ],
      },
      {
        id: "sleep",
        title: "Paused when idle",
        body: "A sandbox pauses when nothing runs in it. Paused time costs nothing.",
        cards: [
          {
            title: "Wake on the next message",
            body: "Send a message to the thread and its sandbox wakes. You can also keep it up for longer.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "ton cloud wake TH-12" },
                  { out: "Sandbox sbx_7f2 is awake." },
                  { cmd: "ton cloud extend TH-12 --minutes 90" },
                  { out: "Sandbox sbx_7f2 stays up for 90m.", dim: true },
                ]}
              />
            ),
          },
          {
            title: "Work goes to your branch",
            body: "Before a pause, uncommitted work is committed to the thread's branch and pushed. Files that look like secrets are left out and named.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "ton cloud show TH-12" },
                  { out: "Sandbox sbx_7f2 (thread TH-12)" },
                  { out: "  state:     paused" },
                  { out: "  size:      small" },
                ]}
              />
            ),
          },
        ],
      },
      {
        id: "control",
        title: "Under your control",
        body: "API keys stay on the server. If you run your own server, you also choose where the sandboxes run.",
        cards: [
          {
            title: "Models in each place",
            body: "Your subscriptions work on your own computer. API keys and Official models also work in Cloud, where the agent gets a token for its turn instead of the key.",
            mock: <MiniModelPicker className="w-full max-w-[360px]" />,
          },
          {
            title: "Your own infrastructure",
            body: "Your server can use an E2B-compatible service, or any service that answers our open HTTP protocol. The repository has a provider for Docker.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "cd sandbox/docker-provider" },
                  { cmd: "go build -o docker-provider ." },
                  { cmd: "./docker-provider" },
                ]}
              />
            ),
          },
        ],
      },
    ],
  },
}
