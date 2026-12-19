import { ArrowRight } from "lucide-react"
import {
  ClaudeCodeLogo,
  CodexLogo,
  OpenCodeLogo,
} from "@galaxia/ui/icons/logos"

import { HeroApp } from "@/components/site/hero-app/hero-app"
import { Container } from "@/components/site/primitives"
import { HeroActions } from "@/components/site/session-cta"
import { StarfieldBackdrop } from "@/components/site/starfield-backdrop"
import { GITHUB_URL } from "@/lib/site"

/**
 * A calm hero: a big two-line headline on the left, the supporting copy set
 * right on a 12-column grid, the two actions under the headline, the pixel
 * starfield behind it all, and then the first showcase: a full galaxia window
 * with a captain at work.
 */
export function Hero() {
  return (
    <header id="top" className="relative overflow-hidden">
      <StarfieldBackdrop />
      <Container className="relative pt-20 sm:pt-28">
        <div className="mb-7 flex flex-wrap items-center gap-x-2 gap-y-3 text-[13px]">
          <span className="font-mono text-[12px] tracking-[0.06em] text-foreground uppercase">
            Galaxia
          </span>
          <a
            href={GITHUB_URL}
            className="group ml-2 inline-flex items-center gap-1.5 border-l border-border-2 pl-4 text-muted-foreground transition-colors hover:text-foreground"
          >
            Open source, MIT, self-hostable
            <ArrowRight
              aria-hidden
              className="size-3 transition-transform group-hover:translate-x-0.5"
            />
          </a>
        </div>

        <div className="grid gap-6 lg:grid-cols-12 lg:grid-rows-[auto_1fr] lg:gap-x-6 lg:gap-y-0">
          <h1 className="text-[44px] leading-[1.02] font-[550] tracking-[-0.045em] text-balance sm:text-[60px] lg:col-span-7 lg:row-start-1 lg:pr-6 lg:text-[72px]">
            Run a fleet of coding agents.
          </h1>
          <p className="max-w-[44ch] text-[18px] leading-[30px] text-pretty lg:col-span-4 lg:col-start-9 lg:row-span-2 lg:row-start-1 lg:pt-3">
            <span className="font-medium text-foreground">
              The open-source workbench for Claude Code, Codex and OpenCode.
            </span>{" "}
            <span className="text-muted-foreground">
              Captains split the work across machines, track issues and stacked
              PRs, and only bring you what needs you.
            </span>
          </p>
          <div className="lg:col-span-7 lg:col-start-1 lg:row-start-2 lg:mt-9">
            <HeroActions />
            <p className="mt-5 flex flex-wrap items-center gap-x-5 gap-y-2 text-[13px] text-muted-foreground">
              <span className="text-faint">Drives the agents you already use</span>
              <span className="flex items-center gap-1.5 text-foreground">
                <ClaudeCodeLogo size={15} mono /> Claude Code
              </span>
              <span className="flex items-center gap-1.5 text-foreground">
                <CodexLogo size={15} /> Codex
              </span>
              <span className="flex items-center gap-1.5 text-foreground">
                <OpenCodeLogo size={15} /> OpenCode
              </span>
            </p>
          </div>
        </div>

        <HeroApp className="mt-16 pb-16 sm:mt-20 sm:pb-20" />
      </Container>
    </header>
  )
}
