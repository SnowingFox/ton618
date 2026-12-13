import Link from "next/link"
import { ArrowRight } from "lucide-react"
import {
  ClaudeCodeLogo,
  CodexLogo,
  OpenCodeLogo,
} from "@ton618/ui/icons/logos"

import { Button } from "@/components/ui/button"
import { Container } from "@/components/site/primitives"
import { ProductShowcase } from "@/components/site/product-showcase"
import { StarfieldBackdrop } from "@/components/site/starfield-backdrop"
import { GITHUB_URL, RELEASES_URL, docs } from "@/lib/site"

export function Hero() {
  return (
    <section id="top" className="relative overflow-hidden">
      <StarfieldBackdrop />
      <Container className="relative">
        <div className="border-border pt-16 pb-14 sm:pt-24 lg:border-x lg:px-12">
          <a
            href={GITHUB_URL}
            className="group inline-flex items-center gap-2 rounded-full border border-border bg-background/70 py-1 pr-3 pl-1 text-[13px] text-muted-foreground backdrop-blur transition-colors hover:text-foreground"
          >
            <span className="rounded-full bg-foreground px-2 py-0.5 font-mono text-[11px] font-medium text-background">
              MIT
            </span>
            Open source and self-hostable
            <ArrowRight
              aria-hidden
              className="size-3.5 transition-transform group-hover:translate-x-0.5"
            />
          </a>

          <h1 className="mt-7 max-w-[15ch] text-[42px] leading-[1.03] font-[500] tracking-[-0.04em] text-balance sm:text-[60px] lg:text-[72px]">
            The workbench for coding-agent fleets.
          </h1>

          <p className="mt-6 max-w-[560px] text-[17px] leading-[1.6] text-pretty text-muted-foreground sm:text-[19px]">
            Run Claude Code, Codex and OpenCode on cloud machines, SSH devboxes
            or your laptop. Captains split the work into crew, track issues and
            PRs, and only bring you what needs you.
          </p>

          <div className="mt-9 flex flex-wrap items-center gap-3">
            <Button
              size="pill-lg"
              nativeButton={false}
              render={<a href={docs("get-started/install")} />}
            >
              Get started
              <ArrowRight aria-hidden className="size-[18px]" />
            </Button>
            <Button
              size="pill-lg"
              variant="outline"
              nativeButton={false}
              render={<a href={RELEASES_URL} />}
              className="border-border-2 bg-background/60 backdrop-blur dark:bg-background/40"
            >
              Download the desktop app
            </Button>
          </div>
          <p className="mt-4 text-[13.5px] text-faint">
            macOS, Linux and Windows. Or{" "}
            <Link href="/#open-source" className="underline underline-offset-4 hover:text-foreground">
              run the server in Docker
            </Link>{" "}
            and use it from any browser.
          </p>

          <div className="mt-12">
            <ProductShowcase />
          </div>

          <div className="mt-10 flex flex-wrap items-center justify-center gap-x-8 gap-y-3 text-[14px] text-muted-foreground">
            <span>Drives the agents you already use</span>
            <span className="flex items-center gap-2 text-foreground">
              <ClaudeCodeLogo size={18} mono /> Claude Code
            </span>
            <span className="flex items-center gap-2 text-foreground">
              <CodexLogo size={18} /> Codex
            </span>
            <span className="flex items-center gap-2 text-foreground">
              <OpenCodeLogo size={18} /> OpenCode
            </span>
          </div>
        </div>
      </Container>
    </section>
  )
}
