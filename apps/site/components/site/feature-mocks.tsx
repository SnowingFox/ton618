import { cn } from "cn"

import {
  MiniBrowser,
  MiniComposer,
  MiniDiff,
  MiniModelPicker,
  MiniPhone,
  MiniPrStack,
  MiniSubagents,
  MiniTerminal,
} from "@/components/site/mini-ui"

/** The plate that a small UI stands on. */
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
        "relative flex items-center justify-center overflow-hidden rounded-[20px] bg-[image:var(--plate)] px-4 py-10 ring-1 ring-border ring-inset sm:px-10 sm:py-14 md:rounded-[28px]",
        className
      )}
    >
      {children}
    </div>
  )
}

/** The small UI of a section on /features that has no window of its own, by FEATURES id. */
export function FeatureMock({ id }: { id: string }) {
  switch (id) {
    case "subagents":
      return <MiniSubagents className="w-full max-w-[420px]" />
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
    case "browser":
      return <MiniBrowser className="w-full max-w-[380px]" />
    case "models":
      return <MiniModelPicker className="w-full max-w-[380px]" />
    case "cli":
      return (
        <MiniTerminal
          className="w-full max-w-[520px]"
          lines={[
            { cmd: "ton bots crew" },
            { out: "3f2a91c7  running  Backfill events" },
            { out: "8d044b5e  idle     Docs for the new plans" },
            { cmd: "ton prs restack" },
            { out: "Restacked 2 of 2 layers", dim: true },
          ]}
        />
      )
    case "apps":
      return (
        <div className="flex w-full max-w-[640px] items-end justify-center gap-6">
          <MiniComposer
            className="mb-10 hidden w-full max-w-[340px] sm:block"
            placeholder="Ask anything, / for commands & skills, @ for files…"
          />
          <MiniPhone className="-mb-20" />
        </div>
      )
    default:
      return null
  }
}
