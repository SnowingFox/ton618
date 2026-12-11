import {
  Bug,
  FlaskConical,
  GitCompareArrows,
  ListChecks,
  PackageOpen,
  Telescope,
} from "lucide-react"

import { Container, SectionHeader } from "@/components/site/primitives"

const USE_CASES = [
  {
    icon: Bug,
    title: "Bug triage and fixes",
    body: "Paste the report. A Captain reproduces it, assigns the fix and comes back with a branch that passes.",
  },
  {
    icon: PackageOpen,
    title: "Migrations and upgrades",
    body: "Split a framework upgrade across crew threads, one package and one worktree each.",
  },
  {
    icon: FlaskConical,
    title: "Flaky tests",
    body: "Point a Captain at the CI history. It hunts the flakes overnight and reports what it fixed.",
  },
  {
    icon: ListChecks,
    title: "Plan-first refactors",
    body: "Start in plan mode, agree on the steps, then let it implement with the plan pinned to the thread.",
  },
  {
    icon: GitCompareArrows,
    title: "Agent bake-offs",
    body: "Run the same task on Claude Code, Codex and OpenCode at once and keep the best diff.",
  },
  {
    icon: Telescope,
    title: "Codebase questions",
    body: "Ask a side question with /btw while the main turn keeps working, then drop it when you are done.",
  },
] as const

export function UseCases() {
  return (
    <section className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Use cases"
          title="What people hand to their fleet."
        />
        <div className="mt-12 grid gap-px overflow-hidden rounded-[28px] border border-border bg-border sm:grid-cols-2 lg:grid-cols-3">
          {USE_CASES.map(({ icon: Icon, title, body }) => (
            <div key={title} className="flex flex-col bg-background p-7 sm:p-8">
              <Icon className="size-5 text-muted-foreground" strokeWidth={1.6} />
              <h3 className="mt-8 text-[19px] font-[500] tracking-[-0.01em]">
                {title}
              </h3>
              <p className="mt-2 text-[15px] leading-[1.6] text-muted-foreground">
                {body}
              </p>
            </div>
          ))}
        </div>
      </Container>
    </section>
  )
}
