import { ArrowRight, Download } from "lucide-react"
import {
  AnthropicLogo,
  ClaudeCodeLogo,
  CodexLogo,
  DeepSeekLogo,
  GeminiLogo,
  KimiLogo,
  OpenAILogo,
  OpenCodeLogo,
  OpenRouterLogo,
  QwenLogo,
} from "@ton618/ui/icons/logos"

import { Button } from "@/components/ui/button"
import { Container } from "@/components/site/primitives"
import { ProductWindow } from "@/components/site/product-window"
import { DitherField } from "@/components/site/dither-field"
import { GITHUB_URL, RELEASES_URL } from "@/lib/site"

const WORKS_WITH = [
  { name: "Claude Code", Logo: ClaudeCodeLogo },
  { name: "Codex", Logo: CodexLogo },
  { name: "OpenCode", Logo: OpenCodeLogo },
  { name: "Anthropic", Logo: AnthropicLogo },
  { name: "OpenAI", Logo: OpenAILogo },
  { name: "Gemini", Logo: GeminiLogo },
  { name: "DeepSeek", Logo: DeepSeekLogo },
  { name: "Qwen", Logo: QwenLogo },
  { name: "Kimi", Logo: KimiLogo },
  { name: "OpenRouter", Logo: OpenRouterLogo },
] as const

export function Hero() {
  return (
    <section id="top" className="relative pt-16 sm:pt-24">
      <Container>
        <div className="flex items-center gap-3 text-[14px]">
          <span className="font-semibold tracking-[0.06em] uppercase">
            TON 618
          </span>
          <span aria-hidden className="h-4 w-px bg-border-2" />
          <span className="text-muted-foreground">
            The workbench for coding-agent fleets
          </span>
        </div>

        <h1 className="mt-7 max-w-4xl text-[44px] leading-[1.02] font-[520] tracking-[-0.035em] text-balance sm:text-[64px] lg:text-[76px]">
          Put a whole fleet of agents to work.
        </h1>

        <p className="mt-6 max-w-2xl text-[18px] leading-[1.6] text-pretty text-muted-foreground sm:text-[20px]">
          <span className="text-foreground">
            Run Claude Code, Codex and OpenCode side by side.
          </span>{" "}
          On your laptop, your devboxes or in Docker, with Captains that keep
          the crew moving and only ask for you when it matters.
        </p>

        <div className="mt-9 flex flex-wrap items-center gap-3">
          <Button
            size="pill-lg"
            nativeButton={false}
            render={<a href={RELEASES_URL} />}
          >
            <Download className="size-[18px]" />
            Download for macOS
          </Button>
          <Button
            size="pill-lg"
            variant="outline"
            nativeButton={false}
            render={<a href={GITHUB_URL} />}
            className="border-border-2 bg-transparent dark:bg-transparent"
          >
            Self-host with Docker
            <ArrowRight className="size-[18px]" />
          </Button>
        </div>
        <p className="mt-4 text-[13.5px] text-faint">
          Free and open source. Also on Linux, Windows and the web.
        </p>
      </Container>

      <Container className="mt-16 sm:mt-20">
        <div className="relative overflow-hidden rounded-[28px] border border-border bg-[radial-gradient(120%_80%_at_50%_0%,oklch(0.34_0.045_62/0.75),transparent_62%),linear-gradient(180deg,oklch(0.22_0.008_62),oklch(0.17_0.003_67))] px-3 pt-10 sm:px-10 sm:pt-16">
          <DitherField className="absolute inset-0 size-full text-[oklch(0.86_0.06_70)] opacity-[0.16]" />
          <ProductWindow />
        </div>
      </Container>

      <Container className="mt-14">
        <p className="text-center text-[14px] text-muted-foreground">
          Works with the agents and models you already pay for
        </p>
        <ul className="mt-6 grid grid-cols-2 gap-2 sm:grid-cols-5">
          {WORKS_WITH.map(({ name, Logo }) => (
            <li
              key={name}
              className="flex h-[72px] items-center justify-center gap-2.5 rounded-2xl bg-card/70 text-[15px] font-medium text-muted-foreground"
            >
              <Logo size={20} mono className="text-foreground/85" />
              {name}
            </li>
          ))}
        </ul>
      </Container>
    </section>
  )
}
