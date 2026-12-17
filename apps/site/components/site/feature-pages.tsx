import {
  MiniBrowser,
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
  sections: DetailSection[]
}

const CREW = [
  { title: "Migrate invoices table", meta: "Opus 5.5 · TON-12", state: "done" as const, harness: "claude" as const },
  { title: "Backfill billing events", meta: "GPT-5.4 · TON-13", state: "working" as const, harness: "codex" as const },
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
      "Threads in Galaxia: plan mode, steering mid-turn, subagents, slash commands and skills, rewind, and reviewing changes file by file.",
    docs: "agent/threads",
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
                <MiniComposer className="w-full" placeholder="Send without interrupting" />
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
            body: "Stack a PR on another and rebase the whole chain bottom up with galaxia prs restack.",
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
      strong: "Give a Captain a goal.",
      rest: "It splits the work into crew threads on any agent or machine, checks what they hand back, and only brings you what needs you.",
    },
    description:
      "Captains in Galaxia: a long-lived lead agent with its own soul and memory that runs crew threads, tracks issues and PRs, and escalates only what needs you.",
    docs: "agent/bots",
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
            body: "Crew update status and comment with galaxia issues as they work, so the board stays current.",
            mock: <MiniIssues className="w-full max-w-[380px]" />,
          },
        ],
      },
      {
        id: "needs-you",
        title: "Only what needs you",
        body: "When the Captain is blocked on you, it sets the issue to needs_you and says exactly what it needs.",
        cards: [
          {
            title: "Needs you, not noise",
            body: "Decisions, approvals and merges rise to the top. Everything else keeps moving.",
            mock: <MiniNeedsYou className="w-full max-w-[320px]" />,
          },
          {
            title: "The whole fleet on one board",
            body: "Every thread grouped by what it needs: needs you, working, waiting and idle.",
            mock: <MiniFleet className="w-full max-w-[320px]" />,
          },
        ],
      },
      {
        id: "anywhere",
        title: "Steer from anywhere",
        body: "Message a Captain from the app, from Lark, from your phone's browser or from a shell.",
        cards: [
          {
            title: "From Lark",
            body: "A direct chat or a group @-mention reaches the Captain's thread, and it answers in the same chat.",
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
        body: "A Captain keeps a home folder that every turn reads, so it remembers how you like to work.",
        cards: [
          {
            title: "A home folder",
            body: "SOUL.md for who it is, MEMORY.md for durable facts, CREW.md for rules every crew thread reads, NOTES.md for drafts.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "ls ~/.galaxia/bots/release-bot-8ae5/" },
                  { out: "CREW.md  MEMORY.md  NOTES.md  SOUL.md" },
                  { cmd: "galaxia bot crew-rules --set-file ./CREW.md" },
                  { out: "updated crew rules", dim: true },
                ]}
              />
            ),
          },
          {
            title: "Crew on any machine",
            body: "Crew inherit the Captain's machine, model and project unless you pin them.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "devbox-cn-2", kind: "ssh", detail: "3 crew threads", state: "busy" },
                  { name: "api (large)", kind: "cloud", detail: "Docker · 1 crew thread", state: "online" },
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
    eyebrow: "Machines",
    title: "Agents run where the code is.",
    lede: {
      strong: "Your laptop, an SSH devbox, a paired computer or a cloud machine.",
      rest: "Every thread works the same on each, and cloud machines sleep when idle and wake on the next message.",
    },
    description:
      "Machines in Galaxia: your own computer, SSH devboxes, paired devices and cloud machines that sleep when idle, wake on the next message and keep checkpoints.",
    docs: "workspace/machines",
    sections: [
      {
        id: "where",
        title: "Your hardware or ours",
        body: "Pick the machine per thread, or let a Captain place all its crew on one.",
        cards: [
          {
            title: "Your own computers",
            body: "Pair any computer with galaxia-daemon and an approval code. SSH hosts come from ~/.ssh/config.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "MacBook Pro", kind: "local", detail: "This device · 3 repos", state: "busy" },
                  { name: "devbox-cn-2", kind: "ssh", detail: "SSH · ControlMaster · Kerberos", state: "online" },
                ]}
              />
            ),
          },
          {
            title: "Cloud machines",
            body: "Linux containers on Docker or Cloudflare, set up from the project's environment and prebuilt snapshots.",
            mock: (
              <MiniMachines
                className="w-full max-w-[380px]"
                rows={[
                  { name: "api (large)", kind: "cloud", detail: "Docker · snapshot v12", state: "online" },
                  { name: "web (medium)", kind: "cloud", detail: "Cloudflare · checkpoint 4m ago", state: "sleeping" },
                ]}
              />
            ),
          },
        ],
      },
      {
        id: "sleep",
        title: "Asleep costs nothing",
        body: "Cloud machines checkpoint and stop when idle, then wake automatically when a thread gets a message.",
        cards: [
          {
            title: "Wake on the next message",
            body: "Send to a thread on a sleeping machine and the turn starts once it's ready. Or hold it awake for a few hours.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "galaxia machines wake api --wait" },
                  { out: "api  waking… ready in 9s" },
                  { cmd: "galaxia machines keep-awake api --hours 2" },
                  { out: "held awake until 18:40", dim: true },
                ]}
              />
            ),
          },
          {
            title: "Portable checkpoints",
            body: "The branch, unpushed commits, diffs, untracked files and session history, taken before every sleep.",
            mock: (
              <MiniTerminal
                className="w-full max-w-[380px]"
                lines={[
                  { cmd: "galaxia machines checkpoint api" },
                  { out: "ckpt_7f2  branch galaxia/ton-12  +2 commits  38 MB" },
                  { cmd: "galaxia machines restore api ckpt_7f2" },
                  { out: "restoring on a fresh instance…", dim: true },
                ]}
              />
            ),
          },
        ],
      },
      {
        id: "safe",
        title: "Keys stay home",
        body: "Machines never hold provider keys or GitHub tokens. Model calls route through the gateway on the control plane.",
        cards: [
          {
            title: "Your models, anywhere",
            body: "Subscriptions, your own API keys or the official gateway, the same picker on every machine.",
            mock: <MiniModelPicker className="w-full max-w-[360px]" />,
          },
          {
            title: "A browser it can drive",
            body: "Threads on any machine can drive the desktop app's embedded Chromium with galaxia browser.",
            mock: <MiniBrowser className="w-full max-w-[340px]" />,
          },
        ],
      },
    ],
  },
}
