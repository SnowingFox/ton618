import {
  ArrowUp,
  Check,
  ChevronDown,
  GitBranch,
  Laptop,
  MessageSquare,
  Plus,
  Radar,
  Search,
  Server,
  SquarePen,
} from "lucide-react"
import { DotGridLoader } from "@ton618/ui/components/glass/dot-grid-loader"
import {
  AnthropicLogo,
  ClaudeCodeLogo,
  CodexLogo,
  OpenCodeLogo,
} from "@ton618/ui/icons/logos"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { LiveDuration } from "@/components/site/live-duration"

/**
 * A static, faithful-in-spirit rendering of the TON 618 app: project sidebar,
 * a Captain thread fanning work out to crew, and the composer.
 */
export function ProductWindow() {
  return (
    <div
      role="img"
      aria-label="TON 618 desktop app: a Captain splits a bug into three crew threads running on Claude Code, Codex and OpenCode"
      className="relative mx-auto flex h-[560px] max-w-[1040px] overflow-hidden rounded-t-2xl border border-b-0 border-border-2 bg-window text-left shadow-[0_40px_120px_-20px_oklch(0_0_0/0.7)] select-none sm:h-[600px] lg:h-[680px]"
    >
      <Sidebar />
      <main className="flex min-w-0 flex-1 flex-col">
        <ThreadTopBar />
        <div className="relative min-h-0 flex-1 overflow-hidden px-5 pt-5 sm:px-9">
          <div
            aria-hidden
            className="pointer-events-none absolute inset-x-0 bottom-0 z-10 h-16 bg-gradient-to-b from-transparent to-window"
          />
          <div className="mx-auto flex max-w-[620px] flex-col gap-4">
            <UserBubble>
              CSV export times out on workspaces with more than 50k rows. Fix
              it, add a regression test, and check the other exports for the
              same problem.
            </UserBubble>
            <p className="text-[12.5px] text-faint">Worked for 41s</p>
            <p className="text-[13.5px] leading-[1.65] text-foreground/90">
              The export buffers every row before writing. I split this into
              three crew threads, each in its own worktree:
            </p>
            <div className="flex flex-col gap-2">
              <CrewCard
                harness={<ClaudeCodeLogo size={13} />}
                title="Stream CSV rows instead of buffering"
                meta="Claude Code · claude-opus-5-5"
                status="running"
              />
              <CrewCard
                harness={<CodexLogo size={13} />}
                title="Add a 60k-row export regression test"
                meta="Codex · gpt-5.5"
                status="done"
              />
              <CrewCard
                harness={<OpenCodeLogo size={13} />}
                title="Audit the JSON and XLSX exports"
                meta="OpenCode · deepseek-v4.1-flash"
                status="needs-you"
              />
            </div>
          </div>
        </div>
        <Composer />
      </main>
    </div>
  )
}

function Sidebar() {
  return (
    <aside className="hidden w-[232px] shrink-0 flex-col border-r border-border bg-window-side md:flex">
      <div className="flex h-11 items-center gap-1.5 px-3.5">
        <span className="size-2.5 rounded-full bg-[oklch(0.68_0.17_25)]" />
        <span className="size-2.5 rounded-full bg-[oklch(0.8_0.14_85)]" />
        <span className="size-2.5 rounded-full bg-[oklch(0.72_0.15_145)]" />
      </div>
      <div className="flex items-center justify-between px-3.5 pb-2">
        <span className="flex items-center gap-2 text-[13px] font-semibold">
          <Ton618Mark size={15} />
          ton618
        </span>
        <Search className="size-3.5 text-faint" />
      </div>
      <div className="px-2.5">
        <div className="flex h-8 items-center gap-2 rounded-lg border border-border bg-surface px-2.5 text-[12.5px]">
          <SquarePen className="size-3.5 text-muted-foreground" />
          New thread
          <span className="ml-auto font-mono text-[10.5px] text-faint">⌘N</span>
        </div>
      </div>
      <nav className="mt-2 flex flex-col px-2.5 text-[12.5px] text-muted-foreground">
        <SideRow icon={<Radar className="size-3.5" />} label="Fleet" badge="3" />
        <SideRow icon={<Server className="size-3.5" />} label="Devboxes" />
      </nav>

      <SideHeading>Captains</SideHeading>
      <div className="flex flex-col gap-0.5 px-2.5">
        <CaptainRow
          tone="bg-[oklch(0.42_0.06_62)]"
          name="Atlas"
          preview="Split the export bug into 3 crew"
          time="now"
          active
        />
        <div className="ml-5 flex flex-col border-l border-border pl-2">
          <CrewRow label="Stream CSV rows" running />
          <CrewRow label="Export regression test" />
          <CrewRow label="Audit JSON and XLSX" attention />
        </div>
        <CaptainRow
          tone="bg-[oklch(0.35_0.03_250)]"
          name="Juno"
          preview="Nightly flaky-test triage, 2 fixed"
          time="2h"
        />
      </div>

      <SideHeading>acme-web</SideHeading>
      <div className="flex flex-col px-2.5 text-[12.5px]">
        <BranchRow name="main" />
        <ThreadRow label="Upgrade to React 19.3" time="18m" />
        <BranchRow name="feat/billing-v2" />
        <ThreadRow label="Proration preview API" time="1h" running />
      </div>

      <div className="mt-auto flex items-center gap-2 border-t border-border px-3.5 py-3">
        <span className="grid size-6 place-items-center rounded-full bg-surface-2 text-[10px] font-semibold">
          LO
        </span>
        <div className="flex flex-col leading-tight">
          <span className="text-[12px] font-medium">Local Owner</span>
          <span className="text-[10.5px] text-faint">Online · 3 targets</span>
        </div>
      </div>
    </aside>
  )
}

function SideHeading({ children }: { children: React.ReactNode }) {
  return (
    <p className="mt-4 mb-1 px-4 text-[11px] font-medium text-faint">
      {children}
    </p>
  )
}

function SideRow({
  icon,
  label,
  badge,
}: {
  icon: React.ReactNode
  label: string
  badge?: string
}) {
  return (
    <div className="flex h-7 items-center gap-2 rounded-md px-2">
      {icon}
      {label}
      {badge ? (
        <span className="ml-auto rounded-full bg-surface-2 px-1.5 text-[10.5px] text-foreground/80 tabular-nums">
          {badge}
        </span>
      ) : null}
    </div>
  )
}

function CaptainRow({
  tone,
  name,
  preview,
  time,
  active = false,
}: {
  tone: string
  name: string
  preview: string
  time: string
  active?: boolean
}) {
  return (
    <div
      className={`flex items-center gap-2 rounded-md px-1.5 py-1.5 ${active ? "bg-foreground/[0.07]" : ""}`}
    >
      <span className={`grid size-7 shrink-0 place-items-center rounded-md ${tone}`}>
        <Ton618Mark size={13} className="text-foreground/90" />
      </span>
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="flex items-center justify-between gap-2 text-[12.5px] font-medium">
          {name}
          <span className="text-[10.5px] font-normal text-faint">{time}</span>
        </span>
        <span className="truncate text-[11px] text-faint">{preview}</span>
      </span>
    </div>
  )
}

function CrewRow({
  label,
  running = false,
  attention = false,
}: {
  label: string
  running?: boolean
  attention?: boolean
}) {
  return (
    <div className="flex h-6 items-center gap-2 text-[11.5px] text-muted-foreground">
      <span className="grid size-3 place-items-center">
        {running ? (
          <DotGridLoader size={10} label="Running" className="text-foreground" />
        ) : attention ? (
          <span className="size-1.5 rounded-full bg-attention" />
        ) : (
          <span className="size-1.5 rounded-full bg-faint/60" />
        )}
      </span>
      <span className="truncate">{label}</span>
    </div>
  )
}

function BranchRow({ name }: { name: string }) {
  return (
    <div className="flex h-6 items-center gap-1.5 px-1.5 font-mono text-[11px] text-faint">
      <GitBranch className="size-3" />
      {name}
    </div>
  )
}

function ThreadRow({
  label,
  time,
  running = false,
}: {
  label: string
  time: string
  running?: boolean
}) {
  return (
    <div className="flex h-7 items-center gap-2 rounded-md px-2 text-muted-foreground">
      <span className="grid size-3.5 place-items-center">
        {running ? (
          <DotGridLoader size={11} label="Running" className="text-foreground" />
        ) : (
          <MessageSquare className="size-3" />
        )}
      </span>
      <span className="truncate">{label}</span>
      <span className="ml-auto text-[10.5px] text-faint">{time}</span>
    </div>
  )
}

function ThreadTopBar() {
  return (
    <div className="flex h-11 shrink-0 items-center gap-2 border-b border-border px-5 text-[12.5px]">
      <span className="size-1.5 rounded-full bg-success" />
      <span className="font-medium">Atlas</span>
      <span className="text-faint">· Captain</span>
      <span className="ml-auto hidden items-center gap-3 text-faint tabular-nums sm:flex">
        <span>412k tok</span>
        <span>$3.18</span>
      </span>
    </div>
  )
}

function UserBubble({ children }: { children: React.ReactNode }) {
  return (
    <div className="ml-auto max-w-[88%] rounded-2xl bg-surface-2 px-4 py-3 text-[13.5px] leading-[1.6] text-foreground/95">
      {children}
    </div>
  )
}

function CrewCard({
  harness,
  title,
  meta,
  status,
}: {
  harness: React.ReactNode
  title: string
  meta: string
  status: "running" | "done" | "needs-you"
}) {
  return (
    <div className="rounded-xl border border-border bg-surface/80 px-3.5 py-3">
      <div className="flex items-center gap-2.5">
        <span className="grid size-4 shrink-0 place-items-center">
          {status === "running" ? (
            <DotGridLoader size={12} label="Running" className="text-foreground" />
          ) : status === "done" ? (
            <Check className="size-3.5 text-success" />
          ) : (
            <span className="size-2 rounded-full bg-attention" />
          )}
        </span>
        <span className="min-w-0 truncate text-[13px] font-medium">{title}</span>
        <span className="ml-auto shrink-0 font-mono text-[11px] text-faint">
          {status === "running" ? (
            <LiveDuration startMs={127_000} />
          ) : status === "done" ? (
            "4m 12s"
          ) : (
            "waiting"
          )}
        </span>
      </div>
      <div className="mt-1.5 flex items-center gap-1.5 pl-[26px] text-[11.5px] text-faint">
        {harness}
        <span className="truncate">{meta}</span>
      </div>
      {status === "running" ? (
        <p className="mt-2 pl-[26px] font-mono text-[11.5px]">
          <span className="text-shimmer">
            Editing src/export/csv.ts · +86 −41
          </span>
        </p>
      ) : null}
      {status === "needs-you" ? (
        <div className="mt-2.5 ml-[26px] flex flex-wrap items-center gap-2 rounded-lg border border-border bg-background/60 px-3 py-2">
          <span className="text-[12px] text-muted-foreground">
            Wants to run{" "}
            <code className="font-mono text-foreground">bun test export</code>
          </span>
          <span className="ml-auto flex gap-1.5">
            <span className="rounded-md bg-foreground px-2 py-0.5 text-[11.5px] font-medium text-background">
              Approve
            </span>
            <span className="rounded-md border border-border-2 px-2 py-0.5 text-[11.5px] text-muted-foreground">
              Deny
            </span>
          </span>
        </div>
      ) : null}
    </div>
  )
}

function Composer() {
  return (
    <div className="shrink-0 px-5 pb-4 sm:px-9">
      <div className="mx-auto max-w-[620px]">
        <div className="rounded-2xl border border-border-2 bg-surface px-4 pt-3 pb-2.5 shadow-[0_10px_30px_-12px_oklch(0_0_0/0.6)]">
          <p className="text-[13px] text-faint">
            Reply, / for commands and skills, or @file
            <span className="terminal-caret ml-0.5 inline-block h-3.5 w-px translate-y-0.5 bg-foreground/70" />
          </p>
          <div className="mt-3 flex items-center gap-3 text-[12px] text-muted-foreground">
            <Plus className="size-4" />
            <span className="flex items-center gap-1.5 text-foreground/90">
              <AnthropicLogo size={12} />
              Claude Opus 5.5
              <span className="text-faint">· XHigh</span>
              <ChevronDown className="size-3 text-faint" />
            </span>
            <span className="ml-auto grid size-7 place-items-center rounded-full bg-foreground text-background">
              <ArrowUp className="size-3.5" />
            </span>
          </div>
        </div>
        <div className="mt-2 flex items-center gap-3 px-1 text-[11.5px] text-faint">
          <span className="flex items-center gap-1.5">
            <Laptop className="size-3.5" />
            devbox-sg-02
          </span>
          <span className="flex items-center gap-1 font-mono">
            <GitBranch className="size-3" />
            fix/export-timeouts
            <span className="ml-1 size-1.5 rounded-full bg-success" />
          </span>
        </div>
      </div>
    </div>
  )
}
