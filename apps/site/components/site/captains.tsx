import { Check } from "lucide-react"
import { DotGridLoader } from "@ton618/ui/components/glass/dot-grid-loader"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Container, Inset, SectionHeader } from "@/components/site/primitives"
import { DOCS_URL } from "@/lib/site"

export function Captains() {
  return (
    <section id="captains" className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Captains"
          title="One Captain, a whole crew, and far fewer interruptions."
          lead="A Captain is a long-lived thread that plans the work, recruits crew threads, checks what they hand back and only brings you the decisions."
          link={{ href: DOCS_URL, label: "How Captains work" }}
        />

        <div className="mt-12 flex flex-col gap-3">
          <Feature
            title="Captains break the work down"
            body="Give a Captain a goal. It splits it into crew threads, one worktree each, and keeps them moving while you do something else."
          >
            <SplitMock />
          </Feature>

          <div className="grid gap-3 lg:grid-cols-2">
            <Feature
              title="Only what needs you comes up"
              body="Approvals, questions and plans wait in one place. Everything else keeps running."
              compact
            >
              <FleetMock />
            </Feature>
            <Feature
              title="Crew report back through the CLI"
              body="Every thread gets the ton CLI and its own identity, so agents can spawn, steer and check on each other."
              compact
            >
              <CrewCliMock />
            </Feature>
          </div>
        </div>
      </Container>
    </section>
  )
}

function Feature({
  title,
  body,
  children,
  compact = false,
}: {
  title: string
  body: string
  children: React.ReactNode
  compact?: boolean
}) {
  return (
    <div className="min-w-0 overflow-hidden rounded-[28px] bg-card p-7 sm:p-8">
      <h3 className="text-[26px] leading-tight font-[500] tracking-[-0.02em]">
        {title}
      </h3>
      <p
        className={`mt-3 text-[15.5px] leading-[1.6] text-pretty text-muted-foreground ${compact ? "max-w-md" : "max-w-xl"}`}
      >
        {body}
      </p>
      <div className="mt-10">{children}</div>
    </div>
  )
}

function SplitMock() {
  const crew = [
    { label: "Upgrade packages/web to React 19.3", state: "done", time: "6m 2s" },
    { label: "Upgrade packages/admin", state: "done", time: "4m 47s" },
    { label: "Replace deprecated forwardRef calls", state: "running", time: "2m 31s" },
    { label: "Fix type errors in packages/ui", state: "queued", time: "queued" },
  ] as const

  return (
    <div className="mx-auto max-w-[620px]">
      <Inset className="px-4 py-3">
        <div className="flex items-center gap-2 text-[13px]">
          <span className="grid size-5 place-items-center rounded-md bg-[oklch(0.42_0.06_62)]">
            <Ton618Mark size={11} />
          </span>
          <span className="font-medium">Atlas</span>
          <span className="text-faint">8:02 AM</span>
        </div>
        <p className="mt-2 text-[14px] leading-[1.6] text-foreground/90">
          The React upgrade touches four packages. I gave each one its own crew
          thread and worktree, and I&apos;ll merge them in order once each one
          builds.
        </p>
      </Inset>
      <Inset className="mt-2 divide-y divide-border">
        {crew.map((c) => (
          <div key={c.label} className="flex items-center gap-3 px-4 py-2.5">
            <span className="grid size-4 place-items-center">
              {c.state === "done" ? (
                <span className="grid size-4 place-items-center rounded-full bg-success/90">
                  <Check className="size-2.5 text-background" strokeWidth={3} />
                </span>
              ) : c.state === "running" ? (
                <DotGridLoader size={12} label="Running" className="text-foreground" />
              ) : (
                <span className="size-1.5 rounded-full bg-faint/60" />
              )}
            </span>
            <span
              className={`truncate text-[14px] ${c.state === "queued" ? "text-muted-foreground" : ""}`}
            >
              {c.label}
            </span>
            <span className="ml-auto shrink-0 font-mono text-[11.5px] text-faint tabular-nums">
              {c.time}
            </span>
          </div>
        ))}
      </Inset>
    </div>
  )
}

function FleetMock() {
  const stats = [
    { label: "Working", value: 7, dot: <DotGridLoader size={9} label="Working" className="text-foreground/70" /> },
    { label: "Needs you", value: 1, dot: <span className="size-1.5 rounded-full bg-attention" /> },
    { label: "Waiting", value: 2, dot: <span className="size-1.5 rounded-full bg-foreground/50" /> },
    { label: "Idle", value: 12, dot: <span className="size-1.5 rounded-full bg-faint/60" /> },
  ]

  return (
    <div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {stats.map((s) => (
          <Inset key={s.label} className="px-3.5 py-3">
            <span className="flex items-center gap-1.5 text-[12px] text-muted-foreground">
              {s.dot}
              {s.label}
            </span>
            <span className="mt-1 block text-[24px] leading-none font-[500] tabular-nums">
              {s.value}
            </span>
          </Inset>
        ))}
      </div>
      <Inset className="mt-2 flex items-center gap-3 px-4 py-3">
        <span className="size-2 rounded-full bg-attention" />
        <span className="flex min-w-0 flex-col leading-tight">
          <span className="truncate text-[14px] font-medium">
            Audit the JSON and XLSX exports
          </span>
          <span className="truncate text-[12px] text-faint">
            Wants to run bun test export · crew of Atlas
          </span>
        </span>
        <span className="ml-auto text-[12px] text-faint">now</span>
      </Inset>
    </div>
  )
}

function CrewCliMock() {
  return (
    <Inset className="overflow-x-auto p-4 font-mono text-[12px] leading-[1.8]">
      <p>
        <span className="text-faint">$ </span>ton captains crew
      </p>
      <div className="mt-1 grid min-w-[420px] grid-cols-[1fr_auto_auto] gap-x-5 text-muted-foreground">
        <span className="text-faint">THREAD</span>
        <span className="text-faint">STATUS</span>
        <span className="text-faint">HARNESS</span>
        <span className="text-foreground">Stream CSV rows</span>
        <span>running</span>
        <span>claude-code</span>
        <span className="text-foreground">Export regression test</span>
        <span className="text-success">idle ✓</span>
        <span>codex</span>
        <span className="text-foreground">Audit JSON and XLSX</span>
        <span className="text-attention">awaiting_approval</span>
        <span>opencode</span>
      </div>
      <p className="mt-2">
        <span className="text-faint">$ </span>ton threads steer 8f3c &quot;also
        cover the gzip path&quot;
      </p>
      <p className="text-muted-foreground">✓ Steer queued on the running turn</p>
    </Inset>
  )
}
