import { Section, SectionHeader } from "@/components/site/primitives"
import { ShotCrop } from "@/components/site/screenshot"
import type { ShotName } from "@/components/site/shots"

const STEPS: {
  n: string
  title: string
  body: string
  shot: ShotName
  alt: string
  crop: { scale: number; x: number; y: number }
}[] = [
  {
    n: "01",
    title: "Start a thread",
    body: "Pick an agent, a model and a machine. Ask for a plan with /plan, then steer while it works. Messages land in the running turn instead of stopping it.",
    shot: "plan",
    alt: "A plan under the agent's proposed approach, with Request changes, View plan and Build",
    crop: { scale: 1.75, x: 60, y: 82 },
  },
  {
    n: "02",
    title: "Hand it to a Captain",
    body: "A Captain splits a goal into crew threads, each on its own branch. It checks what they hand back, keeps one issue per thread, and flags only what needs you.",
    shot: "captain",
    alt: "A Captain's panel listing the issue that needs you, the issues in progress, its crew threads and a pull request stack",
    crop: { scale: 3.3, x: 100, y: 20 },
  },
  {
    n: "03",
    title: "Review and ship",
    body: "Read the diff file by file next to the conversation that made it. Open a PR linked to its issue, and restack the whole chain in one command.",
    shot: "diffDark",
    alt: "The Changes view in dark mode: a file list and the diff of README.md and a Go test",
    crop: { scale: 1.6, x: 70, y: 25 },
  },
]

export function HowItWorks() {
  return (
    <Section id="how-it-works">
      <SectionHeader
        eyebrow="How it works"
        title="From one prompt to a merged PR."
        muted="You decide, the crew does the rest."
      />
      <ol className="mt-14 grid gap-10 md:grid-cols-3 md:gap-6">
        {STEPS.map((s) => (
          <li key={s.n} className="flex min-w-0 flex-col">
            <ShotCrop
              name={s.shot}
              alt={s.alt}
              aspect="5 / 4"
              sizes="(min-width: 768px) 360px, 100vw"
              {...s.crop}
            />
            <p className="mt-6 font-mono text-[12px] text-faint">{s.n}</p>
            <h3 className="mt-1.5 text-[19px] font-[500] tracking-[-0.015em]">
              {s.title}
            </h3>
            <p className="mt-2 text-[15px] leading-[1.6] text-muted-foreground">
              {s.body}
            </p>
          </li>
        ))}
      </ol>
    </Section>
  )
}
