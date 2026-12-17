import {
  ArrowUp,
  Check,
  CircleDashed,
  CircleDot,
  Cloud,
  GitBranch,
  GitMerge,
  GitPullRequest,
  Globe,
  Laptop,
  Plus,
  Server,
  Terminal,
} from "lucide-react"
import { cn } from "cn"
import {
  ClaudeCodeLogo,
  CodexLogo,
  GitHubLogo,
  LarkLogo,
  OpenCodeLogo,
} from "@galaxia/ui/icons/logos"
import { ModelLogo, inferModelMaker } from "@galaxia/ui/icons/model-logo"
import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"

/*
 * Small product UIs drawn in HTML and CSS, not screenshots. They reuse the
 * app's shapes (thread rows, gate cards, diff lines, the composer) at card
 * scale, so they stay sharp, follow the theme and cost no image bytes. All of
 * them are decorative: the surrounding card carries the real text, so each
 * root is aria-hidden.
 */

/** A floating panel: the app's popover surface with a hairline and a soft drop. */
export function Panel({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "rounded-[14px] bg-background text-[12.5px] leading-[18px] shadow-[0_0_0_1px_var(--border-2),0_1px_2px_oklch(0_0_0/0.04),0_14px_34px_-14px_oklch(0_0_0/0.22)] dark:bg-card dark:shadow-[0_0_0_1px_var(--border-2),0_18px_40px_-16px_oklch(0_0_0/0.8)]",
        className
      )}
      {...props}
    />
  )
}

/** The pixel ink dot used for live state: pulsing when working. */
function StateDot({ state }: { state: "working" | "done" | "waiting" | "needs" | "idle" }) {
  if (state === "done")
    return (
      <span className="grid size-4 shrink-0 place-items-center rounded-full bg-foreground text-background">
        <Check className="size-2.5" strokeWidth={3} />
      </span>
    )
  if (state === "working")
    return (
      <span className="relative grid size-4 shrink-0 place-items-center">
        <span className="mini-ping absolute size-2.5 bg-foreground/30" />
        <span className="size-[7px] bg-foreground" />
      </span>
    )
  if (state === "needs")
    return (
      <span className="grid size-4 shrink-0 place-items-center">
        <span className="size-[9px] rotate-45 bg-attention" />
      </span>
    )
  if (state === "waiting")
    return <CircleDashed className="size-4 shrink-0 text-faint" />
  return <span className="mx-[5px] size-[6px] shrink-0 bg-faint/60" />
}

/** The composer, as a bar: placeholder text, a blinking caret and the send button. */
export function MiniComposer({
  text,
  placeholder,
  model = "Opus 5.5",
  className,
}: {
  text?: string
  placeholder?: string
  model?: string
  className?: string
}) {
  return (
    <Panel className={cn("px-3.5 pt-3 pb-2.5", className)}>
      <p className="truncate text-[13px] text-foreground">
        {text ? text : <span className="text-faint">{placeholder}</span>}
        <span className="terminal-caret ml-px inline-block h-[14px] w-[1.5px] translate-y-[2px] bg-foreground" />
      </p>
      <div className="mt-3 flex items-center gap-2 text-[11.5px] text-muted-foreground">
        <Plus className="size-3.5" />
        <span className="ml-auto flex items-center gap-1.5">
          <ModelLogo model={model} size={12} mono />
          {model}
        </span>
        <span className="grid size-6 place-items-center rounded-full bg-foreground text-background">
          <ArrowUp className="size-3.5" strokeWidth={2.5} />
        </span>
      </div>
    </Panel>
  )
}

/** A few lines of a unified diff with a file header. */
export function MiniDiff({
  file = "server/router.go",
  lines,
  className,
}: {
  file?: string
  lines: { t: " " | "+" | "-"; s: string }[]
  className?: string
}) {
  const adds = lines.filter((l) => l.t === "+").length
  const dels = lines.filter((l) => l.t === "-").length
  return (
    <Panel className={cn("overflow-hidden", className)}>
      <div className="flex items-center gap-2 border-b border-border px-3.5 py-2 text-[11.5px]">
        <span className="font-mono text-muted-foreground">{file}</span>
        <span className="ml-auto font-mono text-diff-add">+{adds}</span>
        {dels ? <span className="font-mono text-diff-del">-{dels}</span> : null}
      </div>
      <div className="py-1.5 font-mono text-[11.5px] leading-[21px]">
        {lines.map((l, i) => (
          <div
            key={i}
            className={cn(
              "flex gap-2 px-3.5 whitespace-pre",
              l.t === "+" && "bg-diff-add/10 text-foreground",
              l.t === "-" && "bg-diff-del/10 text-muted-foreground line-through decoration-diff-del/40",
              l.t === " " && "text-muted-foreground"
            )}
          >
            <span
              className={cn(
                "w-2 shrink-0 select-none",
                l.t === "+" && "text-diff-add",
                l.t === "-" && "text-diff-del"
              )}
            >
              {l.t === " " ? "" : l.t}
            </span>
            {l.s}
          </div>
        ))}
      </div>
    </Panel>
  )
}

/** A "needs you" gate: what is blocked, on whom, and the two quick answers. */
export function MiniNeedsYou({
  code = "TON-12",
  title = "Merge the billing migration",
  detail = "Crew finished, checks green",
  primary = "Approve",
  secondary = "Reply",
  className,
}: {
  code?: string
  title?: string
  detail?: string
  primary?: string
  secondary?: string
  className?: string
}) {
  return (
    <Panel className={cn("px-3.5 py-3", className)}>
      <div className="flex items-center gap-2 text-[11.5px] text-muted-foreground">
        <StateDot state="needs" />
        Needs you
        <span className="ml-auto font-mono text-faint">{code}</span>
      </div>
      <p className="mt-1.5 text-[13.5px] font-medium text-foreground">{title}</p>
      <p className="text-[12px] text-muted-foreground">{detail}</p>
      <div className="mt-3 flex items-center gap-2">
        <span className="rounded-full bg-foreground px-3 py-1 text-[12px] font-medium text-background">
          {primary}
        </span>
        <span className="rounded-full px-2.5 py-1 text-[12px] text-muted-foreground ring-1 ring-border-2 ring-inset">
          {secondary}
        </span>
      </div>
    </Panel>
  )
}

export type CrewRow = {
  title: string
  meta: string
  state: "working" | "done" | "waiting" | "needs" | "idle"
  harness?: "claude" | "codex" | "opencode"
}

const HARNESS_LOGO = {
  claude: (p: { size: number }) => <ClaudeCodeLogo size={p.size} mono />,
  codex: (p: { size: number }) => <CodexLogo size={p.size} />,
  opencode: (p: { size: number }) => <OpenCodeLogo size={p.size} />,
} as const

/** A Captain's crew: thread rows with state, harness and branch. */
export function MiniCrewList({
  captain = "Release Bot",
  rows,
  className,
}: {
  captain?: string
  rows: CrewRow[]
  className?: string
}) {
  return (
    <Panel className={cn("p-1.5", className)}>
      <div className="flex h-7 items-center gap-2 rounded-[9px] bg-accent px-2 text-[12px]">
        <GalaxiaMark size={14} />
        <span className="font-medium text-foreground">{captain}</span>
        <span className="text-faint tabular-nums">{rows.length} crew</span>
      </div>
      <ul className="mt-0.5">
        {rows.map((r) => {
          // The row's model leads its meta line: its maker logo goes first, else the harness.
          const HarnessIcon = r.harness ? HARNESS_LOGO[r.harness] : null
          const logo = inferModelMaker(r.meta) ? (
            <ModelLogo model={r.meta} size={11} mono />
          ) : HarnessIcon ? (
            <HarnessIcon size={11} />
          ) : null
          return (
            <li key={r.title} className="flex flex-col gap-0.5 rounded-[9px] px-2 py-1.5">
              <span className="flex min-w-0 items-center gap-2">
                <StateDot state={r.state} />
                <span
                  className={cn(
                    "min-w-0 flex-1 truncate text-[13px]",
                    r.state === "working" ? "text-shimmer" : "text-foreground",
                    r.state === "needs" && "font-medium"
                  )}
                >
                  {r.title}
                </span>
              </span>
              <span className="flex min-w-0 items-center gap-1.5 pl-6 text-[11.5px] whitespace-nowrap text-faint">
                {logo}
                <span className="truncate">{r.meta}</span>
              </span>
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}

export type MachineRow = {
  name: string
  kind: "local" | "ssh" | "cloud"
  detail: string
  state: "online" | "sleeping" | "busy"
}

const MACHINE_ICON = { local: Laptop, ssh: Server, cloud: Cloud } as const

/** The Machines list: where threads run and what each one is doing. */
export function MiniMachines({
  rows,
  className,
}: {
  rows: MachineRow[]
  className?: string
}) {
  return (
    <Panel className={cn("p-1.5", className)}>
      {rows.map((m) => {
        const Icon = MACHINE_ICON[m.kind]
        return (
          <div key={m.name} className="flex items-center gap-3 rounded-[9px] px-2 py-2">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg border border-border bg-surface text-foreground">
              <Icon className="size-4" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[13px] text-foreground">{m.name}</span>
              <span className="block truncate text-[11.5px] text-faint">{m.detail}</span>
            </span>
            <span
              className={cn(
                "flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px]",
                m.state === "sleeping"
                  ? "text-faint ring-1 ring-border ring-inset"
                  : "bg-accent text-foreground"
              )}
            >
              {m.state === "busy" ? (
                <span className="mini-pulse size-[6px] bg-success" />
              ) : m.state === "online" ? (
                <span className="size-[6px] bg-success" />
              ) : (
                <span className="size-[6px] bg-faint/60" />
              )}
              {m.state === "busy" ? "2 threads" : m.state === "online" ? "Online" : "Asleep"}
            </span>
          </div>
        )
      })}
    </Panel>
  )
}

/** A plan card: the steps the agent proposes and the three answers. */
export function MiniPlan({ className }: { className?: string }) {
  const steps = [
    "Add a token-bucket limiter in middleware/",
    "Wire it into the public router",
    "Cover 429s in router_test.go",
  ]
  return (
    <Panel className={cn("px-3.5 py-3", className)}>
      <div className="flex items-center gap-2 text-[11.5px] text-muted-foreground">
        <CircleDot className="size-3.5" />
        Plan ready
        <span className="ml-auto font-mono text-faint">/plan</span>
      </div>
      <ol className="mt-2 flex flex-col gap-1.5">
        {steps.map((s, i) => (
          <li key={s} className="flex gap-2 text-[12.5px] text-foreground">
            <span className="font-mono text-faint tabular-nums">{i + 1}.</span>
            {s}
          </li>
        ))}
      </ol>
      <div className="mt-3 flex items-center gap-2">
        <span className="rounded-full bg-foreground px-3 py-1 text-[12px] font-medium text-background">
          Build
        </span>
        <span className="rounded-full px-2.5 py-1 text-[12px] text-muted-foreground ring-1 ring-border-2 ring-inset">
          Request changes
        </span>
      </div>
    </Panel>
  )
}

/** Subagent cards as they appear in a transcript. */
export function MiniSubagents({ className }: { className?: string }) {
  const cards = [
    { type: "Explore", brief: "Map every caller of chargeCard", tokens: "41.2k", time: "1m 08s", state: "done" as const },
    { type: "Explore", brief: "Find webhook retries in billing/", tokens: "18.9k", time: "0m 52s", state: "working" as const },
  ]
  return (
    <div className={cn("flex flex-col gap-2", className)}>
      {cards.map((c) => (
        <Panel key={c.brief} className="flex items-center gap-3 px-3.5 py-2.5">
          <StateDot state={c.state} />
          <span className="min-w-0 flex-1">
            <span className="block text-[11.5px] text-faint">{c.type} subagent</span>
            <span
              className={cn(
                "block truncate text-[13px]",
                c.state === "working" ? "text-shimmer" : "text-foreground"
              )}
            >
              {c.brief}
            </span>
          </span>
          <span className="shrink-0 text-right font-mono text-[11px] leading-4 text-faint tabular-nums">
            {c.tokens}
            <br />
            {c.time}
          </span>
        </Panel>
      ))}
    </div>
  )
}

/** The Fleet board's state counters. */
export function MiniFleet({ className }: { className?: string }) {
  const counts = [
    { label: "Needs you", n: 3, state: "needs" as const },
    { label: "Working", n: 7, state: "working" as const },
    { label: "Waiting", n: 2, state: "waiting" as const },
    { label: "Idle", n: 12, state: "idle" as const },
  ]
  return (
    <Panel className={cn("grid grid-cols-2 gap-px overflow-hidden bg-border p-0", className)}>
      {counts.map((c) => (
        <div key={c.label} className="bg-background px-3.5 py-3 dark:bg-card">
          <span className="flex items-center gap-1.5 text-[11.5px] text-muted-foreground">
            <StateDot state={c.state} />
            {c.label}
          </span>
          <span className="mt-1 block text-[24px] leading-none font-[550] tracking-[-0.02em] text-foreground tabular-nums">
            {c.n}
          </span>
        </div>
      ))}
    </Panel>
  )
}

/** A few issues grouped by status, with codes and linked PRs. */
export function MiniIssues({ className }: { className?: string }) {
  const groups = [
    {
      label: "Needs you",
      rows: [{ code: "TON-31", title: "Pick A or B for the onboarding copy", state: "needs" as const, pr: "" }],
    },
    {
      label: "In progress",
      rows: [
        { code: "TON-28", title: "Rate-limit the public API", state: "working" as const, pr: "#212" },
        { code: "TON-29", title: "Retry failed webhooks", state: "working" as const, pr: "" },
      ],
    },
    {
      label: "In review",
      rows: [{ code: "TON-24", title: "Stripe portal link in Billing", state: "done" as const, pr: "#208" }],
    },
  ]
  return (
    <Panel className={cn("p-1.5", className)}>
      {groups.map((g) => (
        <div key={g.label}>
          <div className="flex h-7 items-center gap-1.5 rounded-[9px] bg-accent px-2 text-[11.5px] text-muted-foreground">
            {g.label}
            <span className="text-faint tabular-nums">{g.rows.length}</span>
          </div>
          {g.rows.map((r) => (
            <div key={r.code} className="flex items-center gap-2 px-2 py-1.5 text-[12.5px]">
              <StateDot state={r.state} />
              <span className="font-mono text-[11px] text-faint">{r.code}</span>
              <span className="min-w-0 flex-1 truncate text-foreground">{r.title}</span>
              {r.pr ? (
                <span className="flex items-center gap-1 font-mono text-[11px] text-faint">
                  <GitPullRequest className="size-3" />
                  {r.pr}
                </span>
              ) : null}
            </div>
          ))}
        </div>
      ))}
    </Panel>
  )
}

/** A stack of PRs, bottom up, with their state. */
export function MiniPrStack({ className }: { className?: string }) {
  const prs = [
    { n: "#214", title: "feat(api): 429 headers and docs", base: "rate-limit", state: "open" as const, diff: "+38 −4" },
    { n: "#212", title: "feat(api): token-bucket limiter", base: "main", state: "open" as const, diff: "+122 −9" },
    { n: "#208", title: "fix(billing): portal link", base: "main", state: "merged" as const, diff: "+17 −35" },
  ]
  return (
    <Panel className={cn("p-1.5", className)}>
      {prs.map((p, i) => (
        <div key={p.n} className="relative flex items-start gap-2.5 px-2 py-2">
          {i < prs.length - 1 ? (
            <span className="absolute top-7 bottom-[-6px] left-[15px] w-px bg-border-2" />
          ) : null}
          <span className="relative grid size-4 shrink-0 place-items-center bg-background text-foreground dark:bg-card">
            {p.state === "merged" ? <GitMerge className="size-3.5" /> : <GitPullRequest className="size-3.5" />}
          </span>
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-1.5 text-[12.5px]">
              <span className="font-mono text-[11px] text-faint">{p.n}</span>
              <span className="truncate text-foreground">{p.title}</span>
            </span>
            <span className="flex items-center gap-1.5 font-mono text-[11px] text-faint">
              <GitBranch className="size-3" />
              {p.base}
              <span className="ml-1">{p.diff}</span>
              {p.state === "merged" ? <span className="ml-auto text-muted-foreground">merged</span> : null}
            </span>
          </span>
        </div>
      ))}
    </Panel>
  )
}

/** A terminal running the galaxia CLI. */
export function MiniTerminal({
  lines,
  className,
}: {
  lines: { cmd?: string; out?: string; dim?: boolean }[]
  className?: string
}) {
  return (
    <Panel className={cn("overflow-hidden", className)}>
      <div className="flex items-center gap-1.5 border-b border-border px-3 py-2">
        <span className="size-2 rounded-full bg-border-2" />
        <span className="size-2 rounded-full bg-border-2" />
        <span className="size-2 rounded-full bg-border-2" />
        <span className="ml-2 flex items-center gap-1 text-[11px] text-faint">
          <Terminal className="size-3" /> zsh
        </span>
      </div>
      <div className="px-3.5 py-2.5 font-mono text-[11.5px] leading-[20px]">
        {lines.map((l, i) =>
          l.cmd ? (
            <p key={i} className="whitespace-pre text-foreground">
              <span className="text-faint">$ </span>
              {l.cmd}
            </p>
          ) : (
            <p key={i} className={cn("whitespace-pre", l.dim ? "text-faint" : "text-muted-foreground")}>
              {l.out}
            </p>
          )
        )}
        <p>
          <span className="text-faint">$ </span>
          <span className="terminal-caret inline-block h-[13px] w-[7px] translate-y-[2px] bg-foreground" />
        </p>
      </div>
    </Panel>
  )
}

/** A browser window an agent is driving, with the ref it is about to click. */
export function MiniBrowser({ className }: { className?: string }) {
  return (
    <Panel className={cn("overflow-hidden", className)}>
      <div className="flex items-center gap-2 border-b border-border px-3 py-2">
        <Globe className="size-3.5 text-faint" />
        <span className="flex-1 truncate rounded-md bg-accent px-2 py-0.5 font-mono text-[11px] text-muted-foreground">
          localhost:3000/signup
        </span>
      </div>
      <div className="flex flex-col gap-2 p-4">
        <span className="text-[13px] font-medium text-foreground">Create your account</span>
        <span className="h-7 rounded-md px-2 text-[12px] leading-7 text-muted-foreground ring-1 ring-border-2 ring-inset">
          ada@example.com
        </span>
        <span className="relative h-7 rounded-md bg-foreground text-center text-[12px] leading-7 font-medium text-background">
          Continue
          <span className="absolute -inset-1 rounded-[9px] ring-2 ring-attention/80" />
          <span className="absolute -top-3 -right-2 rounded bg-attention px-1 font-mono text-[10px] leading-4 text-black">
            e14
          </span>
        </span>
      </div>
      <div className="border-t border-border px-3 py-1.5 font-mono text-[11px] text-faint">
        galaxia browser click e14
      </div>
    </Panel>
  )
}

/** The model picker: harnesses and where each model comes from. */
export function MiniModelPicker({ className }: { className?: string }) {
  const rows = [
    { name: "Claude Opus 5.5", src: "Claude subscription", quota: 0.62 },
    { name: "GPT-5.4", src: "Codex subscription", quota: 0.28 },
    { name: "Sonnet 5.5", src: "Your API key", quota: null },
  ]
  return (
    <Panel className={cn("p-1.5", className)}>
      {rows.map((r, i) => (
        <div
          key={r.name}
          className={cn(
            "flex items-center gap-2.5 rounded-[9px] px-2 py-2",
            i === 0 && "bg-accent"
          )}
        >
          <span className="grid size-6 place-items-center rounded-md border border-border bg-surface text-foreground">
            <ModelLogo model={r.name} size={14} mono />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[12.5px] text-foreground">{r.name}</span>
            <span className="block text-[11px] text-faint">{r.src}</span>
          </span>
          {r.quota !== null ? (
            <span className="flex items-center gap-1.5 font-mono text-[10.5px] text-faint">
              5h
              <span className="flex gap-[2px]">
                {Array.from({ length: 8 }, (_, k) => (
                  <span
                    key={k}
                    className={cn("h-2.5 w-[3px]", k / 8 < r.quota! ? "bg-foreground/70" : "bg-border-2")}
                  />
                ))}
              </span>
            </span>
          ) : null}
          {i === 0 ? <Check className="size-3.5 text-foreground" /> : null}
        </div>
      ))}
    </Panel>
  )
}

/** A chat message in Lark and the bot's reply. */
export function MiniLarkChat({ className }: { className?: string }) {
  return (
    <Panel className={cn("overflow-hidden", className)}>
      <div className="flex items-center gap-2 border-b border-border px-3.5 py-2 text-[11.5px] text-muted-foreground">
        <LarkLogo size={14} />
        Release room
      </div>
      <div className="flex flex-col gap-3 px-3.5 py-3">
        <div className="flex gap-2.5">
          <span className="grid size-6 shrink-0 place-items-center rounded-full bg-accent text-[10px] font-medium text-foreground">
            AL
          </span>
          <div className="min-w-0">
            <p className="text-[11.5px] text-faint">
              <span className="font-medium text-foreground">Ada</span> 14:02
            </p>
            <p className="text-[12.5px] text-foreground">
              <span className="rounded bg-accent px-1 font-medium">@Release Bot</span> why is the deploy red?
            </p>
          </div>
        </div>
        <div className="flex gap-2.5">
          <span className="grid size-6 shrink-0 place-items-center rounded-full bg-foreground text-background">
            <GalaxiaMark size={14} />
          </span>
          <div className="min-w-0">
            <p className="text-[11.5px] text-faint">
              <span className="font-medium text-foreground">Release Bot</span> 14:03
            </p>
            <p className="text-[12.5px] text-foreground">
              A migration timed out. I started TON-41 to fix it and will reply here.
            </p>
          </div>
        </div>
      </div>
    </Panel>
  )
}

/** A GitHub issue comment mentioning the bot, and its answer. */
export function MiniGitHubComment({ className }: { className?: string }) {
  return (
    <Panel className={cn("overflow-hidden", className)}>
      <div className="flex items-center gap-2 border-b border-border px-3.5 py-2 text-[11.5px] text-muted-foreground">
        <GitHubLogo size={13} />
        <span className="font-mono">acme/web#311</span>
      </div>
      <div className="flex flex-col gap-2.5 px-3.5 py-3 text-[12.5px]">
        <p className="text-foreground">
          <span className="font-medium">@galaxia</span> the signup form wipes on a taken email
        </p>
        <div className="flex items-center gap-2 rounded-lg bg-accent px-2.5 py-1.5 text-[12px] text-muted-foreground">
          <GalaxiaMark size={14} />
          Picked up by <span className="font-medium text-foreground">Web Bot</span>
          <span className="ml-auto font-mono text-[11px] text-faint">TON-52</span>
        </div>
      </div>
    </Panel>
  )
}

/** A phone frame around a tiny Fleet view. */
export function MiniPhone({ className }: { className?: string }) {
  return (
    <div
      className={cn(
        "w-[200px] rounded-[30px] bg-background p-2 shadow-[0_0_0_1px_var(--border-2),0_18px_40px_-16px_oklch(0_0_0/0.35)] dark:bg-card",
        className
      )}
    >
      <div className="relative overflow-hidden rounded-[23px] bg-surface px-3 pt-7 pb-4">
        <span className="absolute top-2 left-1/2 h-4 w-16 -translate-x-1/2 rounded-full bg-foreground" />
        <p className="flex items-center gap-1.5 text-[11px] font-medium text-foreground">
          <GalaxiaMark size={12} /> Fleet
        </p>
        <MiniNeedsYou
          className="mt-2 px-2.5 py-2 text-[11px] [&_p]:text-[11.5px]"
          code="TON-31"
          title="Pick A or B"
          detail="Onboarding copy"
          primary="A"
          secondary="B"
        />
        <div className="mt-2 flex flex-col gap-1.5">
          {["Rate-limit the API", "Retry webhooks"].map((t) => (
            <div key={t} className="flex items-center gap-1.5 rounded-lg bg-background px-2 py-1.5 text-[11px] dark:bg-card">
              <StateDot state="working" />
              <span className="text-shimmer truncate">{t}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

/** A user bubble, right-aligned. */
export function MiniBubble({ children, className }: { children: React.ReactNode; className?: string }) {
  return (
    <span
      className={cn(
        "block w-fit max-w-[85%] rounded-[18px] bg-foreground/[0.06] px-3.5 py-2 text-[13.5px] leading-5 text-foreground",
        className
      )}
    >
      {children}
    </span>
  )
}
