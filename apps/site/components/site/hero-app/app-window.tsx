"use client"

import * as React from "react"
import {
  ArrowUp,
  ChevronDown,
  ChevronsUpDown,
  CircleDashed,
  Cloud,
  Ellipsis,
  GitMerge,
  GitPullRequest,
  Layers,
  ListTodo,
  MessagesSquare,
  PanelLeft,
  PanelRight,
  Plus,
  Radar,
  Search,
  Settings,
  SquarePen,
} from "lucide-react"
import { cn } from "cn"
import { AnthropicLogo, ClaudeCodeLogo, CodexLogo } from "@galaxia/ui/icons/logos"
import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"

import { LiveText, useClockFrame, useStory } from "./clock"
import {
  DoneCheck,
  IssueChip,
  IssueRing,
  NeedsDot,
  PixelFace,
  PixelLoader,
  Pointer,
  PrChip,
  PriorityBars,
  ThreadChip,
  type FaceId,
  type IssueState,
  type ToneId,
} from "./glyphs"
import {
  CREW,
  REQUEST,
  STACK,
  T,
  countUp,
  crewStatus,
  crewStep,
  elapsed,
  formatCost,
  formatTokens,
  layerBase,
  layerRestacking,
  layerStatus,
  tokensAt,
  typedChars,
  type Crew,
} from "./timeline"

/*
 * The full galaxia window, drawn for the homepage. Everything on screen is a
 * pure function of `t`, the clock of the story (see ./timeline), but no
 * component takes `t` as a prop: each leaf subscribes to exactly the value it
 * shows (`useStory`, `Story`, `LiveText`), so a clock tick re-renders nothing
 * unless a beat changes what that leaf draws.
 */

/** Grows from zero height when `when(t)` turns true, so new rows slide in instead of popping. */
function Reveal({
  when,
  children,
  className,
}: {
  when: (t: number) => boolean
  children: React.ReactNode
  className?: string
}) {
  const open = useStory(when)
  return (
    <div className="ha-reveal" data-open={open}>
      <div className={cn("min-h-0 overflow-hidden", className)}>{children}</div>
    </div>
  )
}

/** Renders `children(value)` and re-renders only when `select(t)` changes. */
function Story<V extends string | number | boolean>({
  select,
  children,
}: {
  select: (t: number) => V
  children: (value: V) => React.ReactNode
}) {
  return <>{children(useStory(select))}</>
}

const ease = (x: number) => (x <= 0 ? 0 : x >= 1 ? 1 : 1 - Math.pow(1 - x, 3))

/* ── Sidebar ─────────────────────────────────────────────────────────────── */

const CAPTAINS: ReadonlyArray<{
  name: string
  face: FaceId
  tone: ToneId
  badge?: number
  busy?: boolean
}> = [
  { name: "API", face: "antenna", tone: "graphite", badge: 1 },
  { name: "Infra", face: "cyclops", tone: "sage", busy: true },
  { name: "Mobile", face: "grin", tone: "mustard" },
  { name: "Docs", face: "headset", tone: "plum", badge: 2 },
  { name: "Security", face: "bolt", tone: "lagoon" },
]

const issuesBadge = (t: number) => (t >= T.reply && t < T.landed ? 1 : 0)
const prsBadge = (t: number) => (t >= STACK[0]!.open && t < T.landed ? 3 : 0)
const crewCountAt = (t: number) => CREW.filter((c) => crewStatus(c, t) !== "hidden").length
const sentAt = (t: number) => t >= T.send

function NavRow({
  icon: Icon,
  label,
  badge,
}: {
  icon: React.ComponentType<{ className?: string; strokeWidth?: number }>
  label: string
  badge?: (t: number) => number
}) {
  return (
    <div className="flex h-[30px] items-center gap-2.5 rounded-[8px] px-2.5 text-[13px] text-[var(--ha-fg)]">
      <Icon className="size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      <span className="flex-1">{label}</span>
      {badge ? <Story select={badge}>{(n) => (n ? <Badge n={n} /> : null)}</Story> : null}
    </div>
  )
}

function Badge({ n }: { n: number }) {
  return (
    <span className="grid h-[17px] min-w-[17px] place-items-center rounded-full bg-[var(--ha-fg)] px-1 text-[10.5px] font-semibold text-[var(--ha-bg)] tabular-nums">
      {n}
    </span>
  )
}

const CrewRow = React.memo(function CrewRow({ c }: { c: Crew }) {
  const status = useStory((t) => crewStatus(c, t))
  const label = useStory((t) => crewStep(c, t).label)
  const Logo = c.harness === "codex" ? CodexLogo : ClaudeCodeLogo
  return (
    <Reveal when={(t) => crewStatus(c, t) !== "hidden"}>
      <div className="relative flex h-[40px] items-center gap-2 pr-2.5 pl-[34px]">
        <span className="absolute top-0 bottom-0 left-[19px] w-px bg-[var(--ha-border)]" />
        <Logo size={13} className="shrink-0 self-start mt-[5px]" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[12.5px] leading-[17px] text-[var(--ha-fg)]">{c.title}</span>
          <span className="flex items-center gap-1.5 text-[11px] leading-[15px] whitespace-nowrap">
            <span className="shrink-0 font-mono text-[10.5px] text-[var(--ha-muted-2)]">{c.issue}</span>
            <span
              className={cn(
                "min-w-0 truncate",
                status === "running" ? "ha-shimmer" : "text-[var(--ha-muted-2)]"
              )}
            >
              {status === "done" ? "Handed back" : status === "asking" ? "Asked the captain" : label}
            </span>
          </span>
        </span>
        <span className="grid size-[13px] shrink-0 place-items-center self-start mt-[3px]">
          {status === "done" ? (
            <DoneCheck />
          ) : status === "asking" ? (
            <NeedsDot />
          ) : (
            <PixelLoader className="text-[var(--ha-fg)]" />
          )}
        </span>
        <LiveText
          className="w-[30px] shrink-0 self-start text-right text-[11px] leading-[19px] text-[var(--ha-muted-2)] tabular-nums"
          text={(t) => elapsed(c.spawn, Math.min(t, c.done))}
        />
      </div>
    </Reveal>
  )
})

const ActiveCaptain = React.memo(function ActiveCaptain() {
  const sent = useStory(sentAt)
  const crewCount = useStory(crewCountAt)
  return (
    <div className="flex h-[46px] items-center gap-2.5 rounded-[9px] bg-[var(--ha-active)] px-2">
      <PixelFace face="visor" tone="ember" size={28} />
      <span className="min-w-0 flex-1">
        <span className="flex items-center text-[13px] leading-[18px] text-[var(--ha-fg)]">
          <span className="flex-1 font-medium">Web</span>
          <span className="text-[11px] text-[var(--ha-muted-2)] tabular-nums">{sent ? "now" : "2h"}</span>
        </span>
        <span className="flex items-center text-[11.5px] leading-[16px] text-[var(--ha-muted-2)]">
          <span className="flex-1 truncate">{sent ? "Sign-up form keeps input" : "Checkout copy pass"}</span>
          <span className="tabular-nums">{crewCount ? `${crewCount} crew` : "idle"}</span>
        </span>
      </span>
    </div>
  )
})

const Sidebar = React.memo(function Sidebar() {
  return (
    <aside className="ha-side flex w-[248px] shrink-0 flex-col">
      <div className="flex h-[48px] items-center gap-2 px-4">
        <GalaxiaMark size={18} className="text-[var(--ha-fg)]" />
        <span className="flex-1 text-[14px] font-semibold tracking-[-0.02em] text-[var(--ha-fg)]">Galaxia</span>
        <Search className="size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
        <PanelLeft className="ml-2 size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      </div>
      <div className="px-2.5">
        <div className="mb-2 flex h-[32px] items-center gap-2.5 rounded-[9px] border border-[var(--ha-border-2)] bg-[var(--ha-card)] px-2.5 text-[13px] text-[var(--ha-fg)] shadow-[0_1px_1px_oklch(0_0_0/0.03)]">
          <SquarePen className="size-[14px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
          <span className="flex-1">New thread</span>
          <span className="text-[11px] text-[var(--ha-muted-3)]">⌘N</span>
        </div>
        <NavRow icon={MessagesSquare} label="Threads" />
        <NavRow icon={CircleDashed} label="Issues" badge={issuesBadge} />
        <NavRow icon={GitPullRequest} label="Pull requests" badge={prsBadge} />
        <NavRow icon={Radar} label="Fleet" badge={() => 3} />
      </div>
      <div className="mx-4 my-3 h-px bg-[var(--ha-border)]" />
      <div className="flex h-[26px] items-center px-4 text-[12px] text-[var(--ha-muted-2)]">
        <span className="flex-1">Captains</span>
        <Plus className="size-[14px]" strokeWidth={1.8} />
        <Ellipsis className="ml-2.5 size-[14px]" strokeWidth={1.8} />
      </div>
      <div className="min-h-0 flex-1 overflow-hidden px-2.5 pt-1">
        <ActiveCaptain />
        <div className="pb-1">
          {CREW.map((c) => (
            <CrewRow key={c.thread} c={c} />
          ))}
        </div>
        {CAPTAINS.map((cap) => (
          <div key={cap.name} className="flex h-[34px] items-center gap-2.5 px-2">
            <PixelFace face={cap.face} tone={cap.tone} size={20} />
            <span className="flex-1 text-[13px] text-[var(--ha-fg)]">{cap.name}</span>
            {cap.busy ? <PixelLoader className="text-[var(--ha-muted-1)]" /> : null}
            {cap.badge ? <Badge n={cap.badge} /> : null}
          </div>
        ))}
      </div>
      <div className="flex h-[56px] items-center gap-2.5 border-t border-[var(--ha-border)] px-4">
        <span className="relative grid size-[28px] place-items-center rounded-full bg-[var(--ha-fg)] text-[10.5px] font-semibold text-[var(--ha-bg)]">
          AK
          <span className="absolute -right-px -bottom-px size-[9px] rounded-full border-2 border-[var(--ha-side)] bg-[var(--ha-success)]" />
        </span>
        <span className="flex-1 leading-[16px]">
          <span className="block text-[12.5px] text-[var(--ha-fg)]">Ada Kim</span>
          <span className="block text-[11px] text-[var(--ha-muted-2)]">Acme</span>
        </span>
        <ChevronsUpDown className="size-[13px] text-[var(--ha-muted-2)]" strokeWidth={1.8} />
        <Settings className="ml-2 size-[14px] text-[var(--ha-muted-2)]" strokeWidth={1.8} />
      </div>
    </aside>
  )
})

/* ── Chat ────────────────────────────────────────────────────────────────── */

function MetaLine({ children, center = false }: { children: React.ReactNode; center?: boolean }) {
  return (
    <div
      className={cn(
        "flex items-center gap-2 py-[5px] text-[12.5px] leading-[18px] text-[var(--ha-muted-2)]",
        center && "justify-center"
      )}
    >
      {children}
    </div>
  )
}

const parentIssueState = (t: number): IssueState =>
  t >= T.landed ? "done" : t >= T.allDone ? "in_review" : "in_progress"
const landedAt = (t: number) => t >= T.landed
const answeredAt = (t: number) => t >= T.answerAt
const DONE_CREW = [...CREW].sort((a, b) => a.done - b.done)

const Chat = React.memo(function Chat() {
  return (
    <div className="flex min-h-0 flex-1 flex-col justify-end overflow-hidden px-7 pb-3">
      <Reveal when={(t) => t < T.send}>
        <div className="pb-4">
          <MetaLine>
            <span>Worked for 41s</span>
            <span className="text-[var(--ha-muted-3)]">· 2h ago</span>
          </MetaLine>
          <p className="text-[13.5px] leading-[22px] text-[var(--ha-fg)]">
            Checkout copy is live. <IssueChip code="TON-121" state="done" /> is done and{" "}
            <PrChip n={349} merged /> merged into main.
          </p>
        </div>
      </Reveal>

      <Reveal when={sentAt}>
        <div className="flex justify-end pb-3">
          <div className="ha-bubble max-w-[400px] rounded-[16px] bg-[var(--ha-bubble)] px-4 py-2.5 text-[13.5px] leading-[21px] text-[var(--ha-fg)]">
            {REQUEST}
          </div>
        </div>
      </Reveal>

      <Reveal when={(t) => t >= T.send && t < T.reply}>
        <MetaLine>
          <PixelLoader className="text-[var(--ha-muted-1)]" />
          <span className="ha-shimmer">Filing the issue</span>
        </MetaLine>
      </Reveal>

      <Reveal when={(t) => t >= T.reply}>
        <div className="pb-1">
          <MetaLine>
            <span>Worked for 2s</span>
            <span className="text-[var(--ha-muted-3)]">· ↓ 1.9k tokens</span>
          </MetaLine>
          <p className="text-[13.5px] leading-[22px] text-[var(--ha-fg)]">
            Filed <Story select={parentIssueState}>{(state) => <IssueChip code="TON-128" state={state} />}</Story>{" "}
            and split it into 4 crew threads: <ThreadChip code="TH-41" /> keeps the payload in the API,{" "}
            <ThreadChip code="TH-42" /> preserves the inputs, <ThreadChip code="TH-43" /> adds the
            duplicate-email test and <ThreadChip code="TH-44" /> checks the other forms.
          </p>
        </div>
      </Reveal>

      <div className="pt-1">
        {DONE_CREW.map((c) => (
          <Reveal key={c.thread} when={(t) => t >= c.done}>
            <MetaLine>
              <DoneCheck />
              <span className="min-w-0 truncate">
                <ThreadChip code={c.thread} /> <span className="text-[var(--ha-muted-1)]">finished:</span>{" "}
                {c.handback}
              </span>
            </MetaLine>
          </Reveal>
        ))}
        <Reveal when={(t) => t >= T.askAt && t < 12700}>
          <Story select={answeredAt}>
            {(answered) => (
              <MetaLine>
                {answered ? <DoneCheck /> : <NeedsDot />}
                <span className="min-w-0 truncate">
                  <ThreadChip code="TH-42" /> <span className="text-[var(--ha-muted-1)]">asked:</span> keep the
                  password on error?
                  {answered ? <span className="text-[var(--ha-fg)]"> Captain: no, only the rest.</span> : null}
                </span>
              </MetaLine>
            )}
          </Story>
        </Reveal>
      </div>

      <Reveal when={(t) => t >= T.allDone}>
        <MetaLine center>
          <DoneCheck />
          <span>All 4 threads finished</span>
        </MetaLine>
      </Reveal>

      <Reveal when={(t) => t >= T.final}>
        <Story select={landedAt}>
          {(landed) => (
            <p className="pt-2 pb-1 text-[13.5px] leading-[22px] text-[var(--ha-fg)]">
              <IssueChip code="TON-128" state={landed ? "done" : "needs_you"} /> needs you: merge{" "}
              <PrChip n={357} merged={landed} /> (stack of 3). The form keeps what was typed, the new test
              passes, and no other form resets.
            </p>
          )}
        </Story>
      </Reveal>

      <Reveal when={landedAt}>
        <MetaLine>
          <GitMerge className="size-[13px] text-[var(--ha-complete)]" strokeWidth={2} />
          <span>
            Landed <span className="font-mono text-[12px]">#355 → #357</span> into main ·{" "}
            <span className="text-[var(--ha-fg)]">TON-128 done</span>
          </span>
        </MetaLine>
      </Reveal>
    </div>
  )
})

const typedText = (t: number) => REQUEST.slice(0, typedChars(t))

const Composer = React.memo(function Composer() {
  const typing = useStory((t) => typedChars(t) > 0)
  const sending = useStory((t) => t >= T.typeEnd && t < T.send)
  return (
    <div className="px-5 pb-3">
      <div className="rounded-[14px] border border-[var(--ha-border-2)] bg-[var(--ha-card)] shadow-[0_1px_2px_oklch(0_0_0/0.04)]">
        <div className="h-[62px] overflow-hidden px-4 pt-3 text-[13.5px] leading-[20px]">
          {typing ? (
            <span className="text-[var(--ha-fg)]">
              {/* One text node, written per character outside React. */}
              <LiveText text={typedText} />
              <span className="ha-caret ml-px inline-block h-[16px] w-[1.5px] translate-y-[3px] bg-[var(--ha-fg)]" />
            </span>
          ) : (
            <span className="text-[var(--ha-muted-3)]">Reply, / for commands & skills, or @file…</span>
          )}
        </div>
        <div className="flex h-[40px] items-center gap-2 px-2.5 pb-1">
          <Plus className="size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
          <span className="mx-1 h-4 w-px bg-[var(--ha-border)]" />
          <AnthropicLogo size={13} className="text-[var(--ha-fg)]" />
          <span className="text-[12.5px] font-medium text-[var(--ha-fg)]">Claude Opus 5.5</span>
          <span className="text-[12.5px] text-[var(--ha-muted-2)]">· High</span>
          <ChevronDown className="size-[12px] text-[var(--ha-muted-2)]" strokeWidth={2} />
          <span className="flex-1" />
          <span
            className={cn(
              "grid size-[28px] place-items-center rounded-full transition-[background-color,color,transform] duration-200",
              typing ? "bg-[var(--ha-fg)] text-[var(--ha-bg)]" : "bg-[var(--ha-soft)] text-[var(--ha-muted-2)]",
              sending && "scale-90"
            )}
          >
            <ArrowUp className="size-[14px]" strokeWidth={2.2} />
          </span>
        </div>
      </div>
      <div className="flex h-[28px] items-center gap-1.5 px-2 pt-1 text-[12px] text-[var(--ha-muted-1)]">
        <Cloud className="size-[13px]" strokeWidth={1.8} />
        <span className="text-[var(--ha-fg)]">Cloud</span>
        <span className="text-[var(--ha-muted-3)]">· acme/web</span>
        <span className="ml-0.5 size-[6px] rounded-full bg-[var(--ha-success)]" />
        <ChevronDown className="size-[11px]" strokeWidth={2} />
      </div>
    </div>
  )
})

const CenterPane = React.memo(function CenterPane() {
  const crew = useStory(crewCountAt)
  return (
    <section className="flex min-w-0 flex-1 flex-col">
      <header className="flex h-[48px] shrink-0 items-center gap-2.5 border-b border-[var(--ha-border)] px-4">
        <PixelFace face="visor" tone="ember" size={20} />
        <span className="text-[14px] font-medium text-[var(--ha-fg)]">Web</span>
        <span
          className={cn(
            "rounded-full bg-[var(--ha-soft)] px-2 py-px text-[11.5px] text-[var(--ha-muted-1)] tabular-nums transition-opacity duration-300",
            crew ? "opacity-100" : "opacity-0"
          )}
        >
          {crew || 4} crew
        </span>
        <span className="flex-1" />
        <LiveText
          className="w-[52px] text-right text-[12.5px] text-[var(--ha-fg)] tabular-nums"
          text={(t) => formatTokens(tokensAt(t))}
        />
        <LiveText
          className="w-[38px] text-right text-[12.5px] text-[var(--ha-muted-2)] tabular-nums"
          text={(t) => formatCost(tokensAt(t))}
        />
        <Ellipsis className="ml-1.5 size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
        <PanelRight className="ml-1 size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      </header>
      <Chat />
      <Composer />
    </section>
  )
})

/* ── Overview panel ──────────────────────────────────────────────────────── */

function Group({
  label,
  count,
  children,
  action,
}: {
  label: string
  count: (t: number) => number
  children: React.ReactNode
  action?: React.ReactNode
}) {
  return (
    <div className="mb-2">
      <div className="flex h-[32px] items-center gap-1.5 rounded-[8px] bg-[var(--ha-soft)] px-2.5 text-[13px] text-[var(--ha-fg)]">
        <span className="font-medium">{label}</span>
        <span className="w-[14px] text-[12px] text-[var(--ha-muted-2)] tabular-nums">
          <Story select={count}>{(n) => n}</Story>
        </span>
        <ChevronDown className="size-[12px] text-[var(--ha-muted-2)]" strokeWidth={2} />
        <span className="flex-1" />
        {action}
      </div>
      {children}
    </div>
  )
}

function IssueRow({
  state,
  title,
  code,
  who,
  right,
}: {
  state: IssueState
  title: string
  code: string
  who: React.ReactNode
  right: React.ReactNode
}) {
  return (
    <div className="flex items-start gap-2.5 px-2.5 py-[7px]">
      <IssueRing state={state} className="mt-[2px]" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[12.5px] leading-[18px] text-[var(--ha-fg)]">{title}</span>
        <span className="flex items-center gap-1 truncate text-[11px] leading-[16px] text-[var(--ha-muted-2)]">
          <span className="font-mono text-[10.5px]">{code}</span>
          <span>with</span>
          {who}
        </span>
      </span>
      <span className="flex shrink-0 flex-col items-end gap-[3px] pt-[3px]">
        <PriorityBars filled={3} />
        <span className="text-[10.5px] text-[var(--ha-muted-2)] tabular-nums">{right}</span>
      </span>
    </div>
  )
}

/** The pointer glides in, clicks, then leaves; written to the DOM per frame. */
function pointerStyleAt(t: number): { transform: string; opacity: string } {
  const inP = ease((t - T.cursorIn) / (T.press - 160 - T.cursorIn))
  const outP = ease((t - T.press - 500) / 500)
  const click = t >= T.press - 60 && t < T.press + 140
  return {
    transform: `translate(${(1 - inP) * 90 + 18}px, ${(1 - inP) * 70 + 10}px) scale(${click ? 0.88 : 1})`,
    opacity: String(t < T.cursorIn ? 0 : 1 - outP),
  }
}

const ApprovePointer = React.memo(function ApprovePointer() {
  const ref = React.useRef<SVGSVGElement>(null)
  useClockFrame((t) => {
    const el = ref.current
    if (!el) return
    const s = pointerStyleAt(t)
    if (el.style.transform !== s.transform) el.style.transform = s.transform
    if (el.style.opacity !== s.opacity) el.style.opacity = s.opacity
  })
  return <Pointer ref={ref} className="pointer-events-none absolute top-0 left-0 z-10 opacity-0" />
})

type ApprovePhase = "idle" | "landing-1" | "landing-2" | "landing-3" | "merged"

function approvePhase(t: number): ApprovePhase {
  if (t >= T.landed) return "merged"
  if (t < T.press) return "idle"
  const landed = Math.max(1, T.land.filter((at) => t >= at).length)
  return `landing-${landed}` as ApprovePhase
}

const ApproveCard = React.memo(function ApproveCard() {
  const phase = useStory(approvePhase)
  const click = useStory((t) => t >= T.press - 60 && t < T.press + 140)
  const pressed = phase !== "idle"
  const merged = phase === "merged"
  return (
    <div className="mx-0.5 my-1.5 rounded-[12px] border border-[var(--ha-border-2)] bg-[var(--ha-card)] p-3 shadow-[0_1px_2px_oklch(0_0_0/0.04),0_8px_20px_-12px_oklch(0_0_0/0.18)]">
      <div className="flex items-center gap-2">
        <IssueRing state={merged ? "done" : "needs_you"} />
        <span className="flex-1 text-[12.5px] font-medium text-[var(--ha-fg)]">Merge #357 (stack of 3)</span>
        <span className="font-mono text-[10.5px] text-[var(--ha-muted-2)]">TON-128</span>
      </div>
      <p className="mt-1 pl-[22px] text-[11.5px] leading-[17px] text-[var(--ha-muted-1)]">
        4 crew finished, checks green ·{" "}
        <span className="font-mono text-[var(--ha-diff-add)]">+123</span>{" "}
        <span className="font-mono text-[var(--ha-diff-del)]">−43</span>
      </p>
      <div className="mt-2.5 flex items-center gap-2 pl-[22px]">
        <span className="relative">
          <span
            className={cn(
              "flex h-[26px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium transition-[background-color,color,transform] duration-200",
              merged
                ? "bg-[color-mix(in_oklch,var(--ha-complete)_16%,transparent)] text-[var(--ha-complete)]"
                : "bg-[var(--ha-fg)] text-[var(--ha-bg)]",
              click && "scale-95"
            )}
          >
            {merged ? (
              <>
                <GitMerge className="size-[12px]" strokeWidth={2.2} /> Merged
              </>
            ) : pressed ? (
              <>
                <PixelLoader /> Landing <span className="tabular-nums">{phase.slice(-1)}/3</span>
              </>
            ) : (
              "Approve"
            )}
          </span>
          <ApprovePointer />
        </span>
        <span
          className={cn(
            "flex h-[26px] items-center rounded-full border border-[var(--ha-border-2)] px-3 text-[12px] text-[var(--ha-fg)] transition-opacity duration-300",
            pressed ? "opacity-0" : "opacity-100"
          )}
        >
          Reply
        </span>
      </div>
    </div>
  )
})

const StackRow = React.memo(function StackRow({ i }: { i: number }) {
  const l = STACK[i]!
  const status = useStory((t) => layerStatus(l, t))
  const restacking = useStory((t) => layerRestacking(l, t))
  const base = layerBase(l, 0)
  const merged = status === "merged"
  return (
    <Reveal when={(t) => layerStatus(l, t) !== "hidden"}>
      <div
        className={cn(
          "flex items-start gap-2 border-t border-[var(--ha-border)] px-2.5 py-[7px] transition-colors duration-500",
          restacking && "bg-[color-mix(in_oklch,var(--ha-link)_8%,transparent)]"
        )}
      >
        {merged ? (
          <GitMerge className="mt-[2px] size-[14px] shrink-0 text-[var(--ha-complete)]" strokeWidth={2} />
        ) : (
          <GitPullRequest className="mt-[2px] size-[14px] shrink-0 text-[var(--ha-success)]" strokeWidth={2} />
        )}
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-1.5 text-[12px] leading-[18px]">
            <span className="rounded-[4px] border border-[var(--ha-border-2)] px-1 font-mono text-[10px] leading-[14px] text-[var(--ha-muted-1)]">
              {l.n}/3
            </span>
            <span className="font-mono text-[10.5px] text-[var(--ha-muted-2)]">#{l.pr}</span>
            <span className={cn("truncate", merged ? "text-[var(--ha-muted-1)]" : "text-[var(--ha-fg)]")}>
              {l.title}
            </span>
          </span>
          <span className="flex items-center gap-1 font-mono text-[10.5px] leading-[16px] text-[var(--ha-muted-2)]">
            <span className={cn("transition-colors duration-500", restacking && "text-[var(--ha-link)]")}>{base}</span>
            <span>←</span>
            <span className="truncate">{l.head}</span>
            {restacking ? (
              <span className="ha-pop ml-1 rounded-full bg-[color-mix(in_oklch,var(--ha-link)_14%,transparent)] px-1.5 font-sans text-[10px] text-[var(--ha-link)]">
                restacked
              </span>
            ) : null}
          </span>
        </span>
        <span className="flex shrink-0 flex-col items-end gap-0.5 font-mono text-[11px] leading-[18px] tabular-nums">
          {merged ? (
            <span className="font-sans text-[10.5px] text-[var(--ha-complete)]">merged</span>
          ) : (
            <span className="size-[6px] translate-y-[6px] rounded-full bg-[var(--ha-success)]" />
          )}
          <span className="mt-[2px] flex gap-1.5 leading-[16px]">
            <LiveText
              className="w-[26px] text-right text-[var(--ha-diff-add)]"
              text={(t) => `+${countUp(l.add, l.open, t)}`}
            />
            <LiveText
              className="w-[22px] text-right text-[var(--ha-diff-del)]"
              text={(t) => `−${countUp(l.del, l.open, t)}`}
            />
          </span>
        </span>
      </div>
    </Reveal>
  )
})

const showParentAt = (t: number) => t >= T.reply && t < T.landed + 900
const askingAt = (t: number) => t >= T.askAt && t < T.answerAt
const showCardAt = (t: number) => t >= T.card
const needsAt = (t: number) => (askingAt(t) ? 1 : 0) + (t >= T.card && t < T.landed ? 1 : 0)
// A crew issue stays in the group a beat after it finishes, then moves out.
const crewVisible = (c: Crew, t: number) => t >= c.spawn && t < c.done + 1400
const inProgressAt = (t: number) => CREW.filter((c) => crewVisible(c, t)).length + (showParentAt(t) ? 1 : 0)
const openPrsAt = (t: number) => STACK.filter((l) => layerStatus(l, t) === "open").length
const issueCountAt = (t: number) => (t >= T.fanout ? 9 : t >= T.reply ? 5 : 4)

const CrewIssueRow = React.memo(function CrewIssueRow({ c }: { c: Crew }) {
  const st = useStory((t) => crewStatus(c, t))
  const index = useStory((t) => crewStep(c, t).index)
  return (
    <Reveal when={(t) => crewVisible(c, t)}>
      <IssueRow
        state={st === "done" ? "done" : st === "asking" ? "needs_you" : "in_progress"}
        title={c.title}
        code={c.issue}
        who={<span className="text-[var(--ha-muted-1)]">{c.thread}</span>}
        right={st === "done" ? "done" : `${index + 1}/${c.steps.length + 1}`}
      />
    </Reveal>
  )
})

const ParentIssueRow = React.memo(function ParentIssueRow() {
  const state = useStory(parentIssueState)
  return (
    <Reveal when={showParentAt}>
      <IssueRow
        state={state}
        title="Sign-up form wipes on a taken email"
        code="TON-128"
        who={
          <span className="inline-flex items-center gap-1 text-[var(--ha-muted-1)]">
            <PixelFace face="visor" tone="ember" size={12} /> Web
          </span>
        }
        right={state === "in_progress" ? "now" : "review"}
      />
    </Reveal>
  )
})

const Overview = React.memo(function Overview() {
  return (
    <aside className="ha-panel flex w-[336px] shrink-0 flex-col border-l border-[var(--ha-border)]">
      <header className="flex h-[48px] shrink-0 items-center gap-1 border-b border-[var(--ha-border)] px-3">
        <span className="flex h-[28px] items-center gap-1.5 rounded-[8px] bg-[var(--ha-soft)] px-2.5 text-[12.5px] font-medium text-[var(--ha-fg)]">
          <ListTodo className="size-[13px]" strokeWidth={1.9} /> Overview
        </span>
        <span className="flex h-[28px] items-center gap-1.5 px-2.5 text-[12.5px] text-[var(--ha-muted-1)]">
          Issues{" "}
          <span className="text-[11.5px] text-[var(--ha-muted-2)] tabular-nums">
            <Story select={issueCountAt}>{(n) => n}</Story>
          </span>
        </span>
        <Plus className="size-[14px] text-[var(--ha-muted-2)]" strokeWidth={1.8} />
        <span className="flex-1" />
        <PanelRight className="size-[15px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      </header>
      <div className="min-h-0 flex-1 overflow-hidden p-2.5">
        <Group label="Needs you" count={needsAt}>
          <Reveal when={(t) => needsAt(t) === 0 && !showCardAt(t)}>
            <p className="px-2.5 py-2 text-[12px] text-[var(--ha-muted-3)]">Nothing needs you right now.</p>
          </Reveal>
          <Reveal when={askingAt}>
            <IssueRow
              state="needs_you"
              title="Keep the password on error?"
              code="TON-130"
              who={<span className="text-[var(--ha-muted-1)]">TH-42</span>}
              right="now"
            />
          </Reveal>
          <Reveal when={showCardAt}>
            <ApproveCard />
          </Reveal>
        </Group>

        <Group label="In progress" count={inProgressAt}>
          <Reveal when={(t) => inProgressAt(t) === 0}>
            <p className="px-2.5 py-2 text-[12px] text-[var(--ha-muted-3)]">The crew is idle.</p>
          </Reveal>
          <ParentIssueRow />
          {CREW.map((c) => (
            <CrewIssueRow key={c.issue} c={c} />
          ))}
        </Group>

        <Group
          label="Pull requests"
          count={openPrsAt}
          action={<Layers className="size-[13px] text-[var(--ha-muted-2)]" strokeWidth={1.8} />}
        >
          <Reveal when={(t) => t < STACK[0]!.open}>
            <p className="px-2.5 py-2 text-[12px] text-[var(--ha-muted-3)]">No open pull requests.</p>
          </Reveal>
          <Reveal when={(t) => t >= STACK[0]!.open}>
            <div className="mx-0.5 mt-1.5 overflow-hidden rounded-[10px] border border-[var(--ha-border-2)] bg-[var(--ha-card)]">
              <div className="flex h-[28px] items-center gap-1.5 px-2.5 text-[11.5px] text-[var(--ha-muted-1)]">
                <Layers className="size-[12px]" strokeWidth={1.9} />
                <span className="flex-1">Stack · 3 PRs</span>
                <span className="font-mono text-[10.5px] text-[var(--ha-muted-2)]">acme/web</span>
              </div>
              {STACK.map((l, i) => (
                <StackRow key={l.pr} i={i} />
              ))}
            </div>
          </Reveal>
        </Group>
      </div>
    </aside>
  )
})

/* ── Window ──────────────────────────────────────────────────────────────── */

/**
 * Static shell: renders once; the leaves inside subscribe to the story clock.
 * On narrow columns CSS hides the sidebar and the panel (see .ha-stage).
 */
export const AppWindow = React.memo(function AppWindow() {
  return (
    <div className="ha-window-inner flex size-full bg-[var(--ha-side)]">
      <Sidebar />
      <div className="ha-main my-2 mr-2 flex min-w-0 flex-1 overflow-hidden rounded-[12px] border border-[var(--ha-border)] bg-[var(--ha-bg)] shadow-[0_1px_2px_oklch(0_0_0/0.03)]">
        <CenterPane />
        <Overview />
      </div>
    </div>
  )
})
