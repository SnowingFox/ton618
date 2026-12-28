import { MiniDiff, MiniPlan, MiniPrStack } from "@/components/site/mini-ui"
import { Section, SectionHeader } from "@/components/site/primitives"
import { docs } from "@/lib/site"

const STEPS = [
  {
    n: "01",
    title: "Start a thread",
    body: "Pick an agent, a model and where it runs. Ask for a plan with /plan and approve it before a file changes. Messages you send mid-turn steer it.",
    ui: <MiniPlan />,
  },
  {
    n: "02",
    title: "Review the diff",
    body: "Read the changes file by file next to the conversation that made them, then send it back or move on.",
    ui: (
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
    ),
  },
  {
    n: "03",
    title: "Ship the stack",
    body: "Open a PR linked to its issue, stack the next one on top, and restack the whole chain with one command.",
    ui: <MiniPrStack />,
  },
] as const

export function HowItWorks() {
  return (
    <Section id="how-it-works" aria-labelledby="how-title">
      <SectionHeader
        id="how-title"
        eyebrow="How it works"
        title="From one prompt to a merged PR."
        muted="You decide, the crew does the rest."
        link={{ href: docs("get-started/quickstart"), label: "Read the quickstart" }}
      />
      <ol className="mt-10 grid gap-3 md:grid-cols-3 xl:gap-5">
        {STEPS.map((s) => (
          <li key={s.n} className="flex min-w-0 flex-col overflow-hidden rounded-[24px] border border-border">
            <div aria-hidden className="flex h-[260px] items-center bg-surface px-5 sm:px-6">
              <div className="w-full">{s.ui}</div>
            </div>
            <div className="p-6">
              <p className="font-mono text-[12px] text-faint">{s.n}</p>
              <h3 className="mt-1.5 text-[19px] font-[550] tracking-[-0.015em]">{s.title}</h3>
              <p className="mt-2 text-[14.5px] leading-[1.6] text-pretty text-muted-foreground">
                {s.body}
              </p>
            </div>
          </li>
        ))}
      </ol>
    </Section>
  )
}
