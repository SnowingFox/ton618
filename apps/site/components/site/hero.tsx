import { HeroLabel, PageHero } from "./page-hero"
import { ProductWindow } from "./product-window"
import { HeroActions } from "./session-cta"
import { REPO_URL } from "@/lib/site"

export function Hero() {
  return (
    <PageHero
      label={<HeroLabel name="TON 618"><a href={REPO_URL} className="transition-colors hover:text-foreground">Open source, MIT</a></HeroLabel>}
      title="Run a fleet of coding agents."
      strong="The workbench for Claude Code, Codex and OpenCode."
      rest="Give a captain the goal. It splits the work, checks what comes back and asks you only what is yours to decide."
      actions={<HeroActions />}
    >
      <ProductWindow first name="captain" className="mt-14 sm:mt-20" caption="Hand over a goal. Decide what is yours." note="Three pull requests are ready, two questions wait." />
    </PageHero>
  )
}
