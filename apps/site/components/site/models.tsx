import {
  AnthropicLogo,
  ClaudeCodeLogo,
  CodexLogo,
  DeepSeekLogo,
  GeminiLogo,
  KimiLogo,
  MagpieLogo,
  OpenAILogo,
  OpenCodeLogo,
  OpenRouterLogo,
  QwenLogo,
  ZaiLogo,
} from "@ton618/ui/icons/logos"

import { Section, SectionHeader } from "@/components/site/primitives"
import { docs } from "@/lib/site"

const HARNESSES = [
  { name: "Claude Code", note: "stream-json", Logo: ClaudeCodeLogo },
  { name: "Codex", note: "app-server", Logo: CodexLogo },
  { name: "OpenCode", note: "ACP", Logo: OpenCodeLogo },
] as const

const PROVIDERS = [
  { name: "Anthropic", Logo: AnthropicLogo },
  { name: "OpenAI", Logo: OpenAILogo },
  { name: "OpenRouter", Logo: OpenRouterLogo },
  { name: "Magpie", Logo: MagpieLogo },
  { name: "Gemini", Logo: GeminiLogo },
  { name: "DeepSeek", Logo: DeepSeekLogo },
  { name: "Qwen", Logo: QwenLogo },
  { name: "Kimi", Logo: KimiLogo },
  { name: "Z.ai", Logo: ZaiLogo },
] as const

const SOURCES = [
  {
    title: "Subscriptions",
    body: "Signed-in Claude Code and Codex plans are found on your machine, with 5h and 7d quota in the model picker.",
  },
  {
    title: "Your keys",
    body: "Anthropic, OpenAI, OpenRouter or any OpenAI-compatible endpoint.",
  },
  {
    title: "Gateways",
    body: "Relay through Magpie on your own machine, or use workspace credits.",
  },
] as const

export function Models() {
  return (
    <Section id="models">
      <SectionHeader
        eyebrow="Models"
        title="Bring your agents and your models."
        muted="Swap either per thread."
        lead="TON 618 doesn't rebuild the agent loop. It drives the real CLIs over their own streaming protocols, so your tools, skills and MCP servers keep working."
        link={{ href: docs("get-started/models"), label: "Set up models" }}
      />

      <div className="mt-12 grid gap-px overflow-hidden rounded-2xl border border-border bg-border sm:grid-cols-3">
        {HARNESSES.map(({ name, note, Logo }) => (
          <div key={name} className="flex items-center gap-4 bg-card px-6 py-7">
            <span className="grid size-11 place-items-center rounded-xl border border-border bg-surface">
              <Logo size={22} mono />
            </span>
            <span>
              <span className="block text-[16px] font-[500]">{name}</span>
              <span className="block font-mono text-[12px] text-faint">{note}</span>
            </span>
          </div>
        ))}
      </div>

      <div className="mt-4 grid gap-4 lg:grid-cols-[1fr_1.1fr]">
        <ul className="grid gap-px overflow-hidden rounded-2xl border border-border bg-border">
          {SOURCES.map((s) => (
            <li key={s.title} className="bg-card px-6 py-5">
              <h3 className="text-[15.5px] font-[500]">{s.title}</h3>
              <p className="mt-1 text-[14.5px] leading-[1.6] text-muted-foreground">
                {s.body}
              </p>
            </li>
          ))}
        </ul>
        <ul
          aria-label="Model providers"
          className="grid grid-cols-3 gap-px overflow-hidden rounded-2xl border border-border bg-border"
        >
          {PROVIDERS.map(({ name, Logo }) => (
            <li
              key={name}
              className="flex min-h-24 flex-col items-center justify-center gap-2.5 bg-card text-[13px] text-muted-foreground"
            >
              <Logo size={22} mono className="text-foreground" />
              {name}
            </li>
          ))}
        </ul>
      </div>
    </Section>
  )
}
