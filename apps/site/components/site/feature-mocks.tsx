import { cn } from "cn"

import {
  MiniBrowser,
  MiniBubble,
  MiniComposer,
  MiniCrewList,
  MiniDiff,
  MiniFleet,
  MiniGitHubComment,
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

/** A framed stage: the soft surface a mock UI sits on, like a product card. */
export function Stage({
  children,
  className,
}: {
  children: React.ReactNode
  className?: string
}) {
  return (
    <div
      aria-hidden
      className={cn(
        "relative flex items-center justify-center overflow-hidden rounded-[24px] bg-surface px-5 py-10 sm:px-10 sm:py-14",
        className
      )}
    >
      {children}
    </div>
  )
}

const CREW = [
  { title: "Migrate invoices table", meta: "Opus 5.5 · TON-12 · galaxia/ton-12", state: "done" as const, harness: "claude" as const },
  { title: "Backfill billing events", meta: "GPT-5.4 · TON-13 · galaxia/ton-13", state: "working" as const, harness: "codex" as const },
  { title: "Update the Stripe client", meta: "Opus 5.5 · TON-14 · galaxia/ton-14", state: "working" as const, harness: "claude" as const },
  { title: "Docs for the new plans", meta: "Sonnet 5.5 · TON-15", state: "waiting" as const, harness: "opencode" as const },
]

const MACHINES = [
  { name: "MacBook Pro", kind: "local" as const, detail: "This device · 3 repos", state: "busy" as const },
  { name: "devbox-cn-2", kind: "ssh" as const, detail: "SSH · ControlMaster · Kerberos", state: "online" as const },
  { name: "api (large)", kind: "cloud" as const, detail: "Docker · checkpoint 4m ago", state: "sleeping" as const },
]

/** The mock UI for each section on /features, keyed by FEATURES id. */
export function FeatureMock({ id }: { id: string }) {
  switch (id) {
    case "threads":
      return (
        <div className="grid w-full max-w-[720px] items-center gap-4 md:grid-cols-2">
          <MiniPlan />
          <div className="flex flex-col items-end gap-3">
            <MiniBubble>Skip the UI tests for now</MiniBubble>
            <MiniComposer className="w-full" placeholder="Send without interrupting" />
          </div>
        </div>
      )
    case "subagents":
      return <MiniSubagents className="w-full max-w-[420px]" />
    case "captains":
      return (
        <div className="grid w-full max-w-[720px] items-center gap-4 md:grid-cols-[1fr_1.1fr]">
          <MiniNeedsYou />
          <MiniCrewList rows={CREW} />
        </div>
      )
    case "fleet":
      return <MiniFleet className="w-full max-w-[380px]" />
    case "issues":
      return <MiniIssues className="w-full max-w-[460px]" />
    case "pull-requests":
      return (
        <div className="grid w-full max-w-[760px] items-center gap-4 md:grid-cols-2">
          <MiniDiff
            file="middleware/limit.go"
            lines={[
              { t: " ", s: "func limit(n int) Handler {" },
              { t: "-", s: "  return next" },
              { t: "+", s: "  b := bucket.New(n, time.Minute)" },
              { t: "+", s: "  return b.Wrap(next)" },
              { t: " ", s: "}" },
            ]}
          />
          <MiniPrStack />
        </div>
      )
    case "machines":
      return <MiniMachines rows={MACHINES} className="w-full max-w-[440px]" />
    case "browser":
      return <MiniBrowser className="w-full max-w-[380px]" />
    case "models":
      return <MiniModelPicker className="w-full max-w-[380px]" />
    case "connectors":
      return (
        <div className="grid w-full max-w-[760px] items-center gap-4 md:grid-cols-2">
          <MiniLarkChat />
          <MiniGitHubComment />
        </div>
      )
    case "cli":
      return (
        <MiniTerminal
          className="w-full max-w-[520px]"
          lines={[
            { cmd: "galaxia bots crew" },
            { out: "TH-41  working  Backfill billing events   galaxia/ton-13" },
            { out: "TH-42  waiting  Docs for the new plans    galaxia/ton-15" },
            { cmd: "galaxia prs restack --push" },
            { out: "restacked 2 layers onto main, pushed", dim: true },
          ]}
        />
      )
    case "apps":
      return (
        <div className="flex w-full max-w-[640px] items-end justify-center gap-6">
          <MiniComposer
            className="mb-10 hidden w-full max-w-[340px] sm:block"
            placeholder="Ask, plan or steer…"
          />
          <MiniPhone className="-mb-20" />
        </div>
      )
    default:
      return null
  }
}
