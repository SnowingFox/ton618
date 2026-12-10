"use client"

import { ArrowUp, Check, CornerDownRight, FileCode2, Pencil } from "lucide-react"
import { DotGridLoader } from "@ton618/ui/components/glass/dot-grid-loader"

import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Container, Inset, SectionHeader } from "@/components/site/primitives"

const TABS = [
  {
    value: "plan",
    label: "Plan",
    caption: "Agree on the plan before anything changes.",
  },
  {
    value: "steer",
    label: "Steer",
    caption: "Change course mid-turn, without stopping it.",
  },
  {
    value: "review",
    label: "Review",
    caption: "Read the diff next to the conversation that made it.",
  },
] as const

export function Workflow() {
  return (
    <section id="features" className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Workflow"
          title="Hand off the work. Stay in charge of it."
          lead="Every thread works the same way, whichever agent runs it: plan first if you want, steer while it runs, and review the change where it happened."
        />

        <Tabs defaultValue="plan" className="mt-10 min-w-0 gap-5">
          <TabsList className="h-11! rounded-full bg-card p-1">
            {TABS.map((t) => (
              <TabsTrigger
                key={t.value}
                value={t.value}
                className="h-9! rounded-full px-5 text-[15px] data-active:bg-secondary! data-active:shadow-none!"
              >
                {t.label}
              </TabsTrigger>
            ))}
          </TabsList>

          {TABS.map((t) => (
            <TabsContent key={t.value} value={t.value} className="flex min-w-0 flex-col gap-5">
              <div className="rounded-[28px] border border-border-2 p-2 sm:p-3">
                <div className="relative h-[520px] overflow-hidden rounded-[20px] bg-window sm:h-[500px]">
                  {t.value === "plan" ? (
                    <PlanPane />
                  ) : t.value === "steer" ? (
                    <SteerPane />
                  ) : (
                    <ReviewPane />
                  )}
                </div>
              </div>
              <p className="text-[17px] text-muted-foreground">
                <span className="text-foreground">{t.label}.</span> {t.caption}
              </p>
            </TabsContent>
          ))}
        </Tabs>
      </Container>
    </section>
  )
}

function Pane({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex h-full items-start justify-center overflow-hidden px-4 pt-8 sm:px-10 sm:pt-12">
      <div className="flex w-full max-w-[640px] flex-col gap-3">{children}</div>
    </div>
  )
}

function PlanPane() {
  const steps = [
    "Move rate limiting into middleware/limit.ts with a token bucket per API key",
    "Apply it to /v1/* only, keep internal routes unlimited",
    "Return 429 with Retry-After, and log the key id",
    "Add tests for burst, refill and the 429 response",
  ]

  return (
    <Pane>
      <div className="ml-auto rounded-2xl bg-surface-2 px-4 py-2.5 text-[14px]">
        <span className="mr-1.5 rounded bg-[oklch(0.75_0.13_263/0.18)] px-1 font-mono text-[12.5px] text-[oklch(0.8_0.11_263)]">
          /plan
        </span>
        Rate-limit the public API
      </div>
      <Inset className="p-5">
        <div className="flex items-center gap-2 text-[12.5px] text-faint">
          <FileCode2 className="size-3.5" />
          Proposed plan · read-only, nothing changed yet
        </div>
        <ol className="mt-3.5 flex flex-col gap-2.5">
          {steps.map((s, i) => (
            <li key={s} className="flex gap-3 text-[14px] leading-[1.55]">
              <span className="mt-px font-mono text-[12px] text-faint tabular-nums">
                {i + 1}.
              </span>
              {s}
            </li>
          ))}
        </ol>
        <div className="mt-5 flex flex-wrap gap-2">
          <span className="rounded-lg bg-foreground px-3 py-1.5 text-[13px] font-medium text-background">
            Approve &amp; implement
          </span>
          <span className="rounded-lg border border-border-2 px-3 py-1.5 text-[13px] text-muted-foreground">
            Request changes
          </span>
          <span className="flex items-center gap-1.5 px-2 py-1.5 text-[13px] text-muted-foreground">
            <Pencil className="size-3.5" />
            Edit
          </span>
        </div>
      </Inset>
    </Pane>
  )
}

function SteerPane() {
  return (
    <Pane>
      <div className="ml-auto rounded-2xl bg-surface-2 px-4 py-2.5 text-[14px]">
        Migrate the settings page to the new form components
      </div>
      <div className="flex flex-col gap-1.5 text-[13px] text-muted-foreground">
        <span className="flex items-center gap-2">
          <Check className="size-3.5 text-faint" />
          Read 6 files, 2 searches
        </span>
        <span className="flex items-center gap-2">
          <Check className="size-3.5 text-faint" />
          Edited settings/profile.tsx +48 −61
        </span>
        <span className="flex items-center gap-2">
          <DotGridLoader size={12} label="Running" className="text-foreground" />
          <span className="text-shimmer">Editing settings/billing.tsx</span>
        </span>
      </div>
      <Inset className="mt-3 border-dashed px-4 py-3">
        <div className="flex items-center gap-2 text-[12px] text-faint">
          <CornerDownRight className="size-3.5" />
          Steer · lands at the next step, the turn keeps running
        </div>
        <p className="mt-1.5 text-[14px]">
          Keep the old billing form behind the <code className="font-mono text-[13px]">legacyBilling</code> flag for now
        </p>
      </Inset>
      <div className="mt-auto rounded-2xl border border-border-2 bg-surface px-4 py-3">
        <p className="text-[13px] text-faint">Message the running turn…</p>
        <div className="mt-2.5 flex justify-end">
          <span className="grid size-7 place-items-center rounded-full bg-foreground text-background">
            <ArrowUp className="size-3.5" />
          </span>
        </div>
      </div>
    </Pane>
  )
}

function ReviewPane() {
  const lines: Array<[" " | "+" | "-", string]> = [
    [" ", "export async function exportCsv(ws: Workspace, out: Writable) {"],
    ["-", "  const rows = await db.rows(ws.id).all()"],
    ["-", "  out.write(toCsv(rows))"],
    ["+", "  for await (const batch of db.rows(ws.id).batches(5_000)) {"],
    ["+", "    out.write(toCsv(batch))"],
    ["+", "  }"],
    [" ", "  out.end()"],
    [" ", "}"],
  ]

  return (
    <div className="flex h-full">
      <div className="hidden w-[38%] flex-col gap-3 border-r border-border p-6 md:flex">
        <div className="rounded-2xl bg-surface-2 px-3.5 py-2.5 text-[13px]">
          CSV export times out past 50k rows
        </div>
        <p className="text-[13px] leading-[1.6] text-foreground/90">
          Rows now stream in batches of 5,000, so memory stays flat. The 60k
          regression test passes in 1.8s.
        </p>
        <div className="mt-auto flex flex-col gap-1 rounded-xl border border-border bg-surface/80 p-3 text-[12.5px]">
          <span className="flex justify-between">
            <span className="font-mono">src/export/csv.ts</span>
            <span className="font-mono">
              <span className="text-diff-add">+3</span>{" "}
              <span className="text-diff-del">−2</span>
            </span>
          </span>
          <span className="flex justify-between text-muted-foreground">
            <span className="font-mono">test/export.test.ts</span>
            <span className="font-mono">
              <span className="text-diff-add">+38</span>
            </span>
          </span>
        </div>
      </div>
      <div className="min-w-0 flex-1 p-4 sm:p-6">
        <div className="flex items-center justify-between text-[12.5px]">
          <span className="font-mono text-muted-foreground">src/export/csv.ts</span>
          <span className="text-faint">fix/export-timeouts</span>
        </div>
        <div className="mt-3 overflow-x-auto rounded-xl border border-border bg-background/50 py-2 font-mono text-[12.5px] leading-[1.9]">
          {lines.map(([sign, text], i) => (
            <div
              key={i}
              className={`flex min-w-max gap-3 px-3 ${sign === "+" ? "bg-diff-add/10" : sign === "-" ? "bg-diff-del/10" : ""}`}
            >
              <span className="w-5 text-right text-faint tabular-nums">{i + 12}</span>
              <span
                className={
                  sign === "+"
                    ? "text-diff-add"
                    : sign === "-"
                      ? "text-diff-del"
                      : "text-faint"
                }
              >
                {sign}
              </span>
              <span className={`whitespace-pre ${sign === " " ? "text-muted-foreground" : ""}`}>{text}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
