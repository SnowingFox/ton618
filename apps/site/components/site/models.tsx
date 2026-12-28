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
  ZaiLogo,
} from "@ton618/ui/icons/logos"

import { MiniModelPicker } from "@/components/site/mini-ui"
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
  { name: "Gemini", Logo: GeminiLogo },
  { name: "DeepSeek", Logo: DeepSeekLogo },
  { name: "Qwen", Logo: QwenLogo },
  { name: "Kimi", Logo: KimiLogo },
  { name: "Z.ai", Logo: ZaiLogo },
] as const

const SOURCES = [
  {
    title: "Subscriptions",
    body: "The Claude Code and Codex plans you are signed in to on your own computer, with 5h and 7d quota in the picker.",
  },
  {
    title: "Your keys",
    body: "Anthropic, OpenAI, OpenRouter or any compatible endpoint, for you alone or for the workspace.",
  },
  {
    title: "Official models",
    body: "GPT, DeepSeek, GLM and MiniMax without a key of your own. The hosted service has a small free amount each month, then credits pay.",
  },
] as const

export function Models() {
  return (
    <Section id="models" aria-labelledby="models-title">
      <SectionHeader
        id="models-title"
        eyebrow="Models"
        title="Bring your agents and your models."
        muted="Swap either per thread."
        lead="TON 618 doesn't rebuild the agent loop. It drives the real CLIs over their own protocols, so your tools, skills and MCP servers keep working."
        link={{ href: docs("get-started/models"), label: "Set up models" }}
      />

      <div className="mt-10 grid gap-3 lg:grid-cols-[1.1fr_1fr] xl:gap-5">
        <div className="flex flex-col overflow-hidden rounded-[24px] bg-surface">
          <div aria-hidden className="flex flex-1 items-center justify-center px-6 py-10">
            <MiniModelPicker className="w-full max-w-[360px]" />
          </div>
          <ul className="grid border-t border-border sm:grid-cols-3">
            {HARNESSES.map(({ name, note, Logo }) => (
              <li
                key={name}
                className="flex items-center gap-3 border-border px-6 py-5 not-last:border-b sm:not-last:border-r sm:not-last:border-b-0"
              >
                <Logo size={20} mono />
                <span>
                  <span className="block text-[14.5px] font-medium">{name}</span>
                  <span className="block font-mono text-[11.5px] text-faint">{note}</span>
                </span>
              </li>
            ))}
          </ul>
        </div>

        <div className="flex flex-col gap-3 xl:gap-5">
          <ul className="flex flex-col divide-y divide-border rounded-[24px] border border-border">
            {SOURCES.map((s) => (
              <li key={s.title} className="px-6 py-5">
                <h3 className="text-[15.5px] font-medium">{s.title}</h3>
                <p className="mt-1 text-[14px] leading-[1.6] text-muted-foreground">{s.body}</p>
              </li>
            ))}
          </ul>
          <ul
            aria-label="Model makers"
            className="grid flex-1 grid-cols-4 overflow-hidden rounded-[24px] border border-border"
          >
            {PROVIDERS.map(({ name, Logo }, i) => (
              <li
                key={name}
                className={
                  "flex min-h-20 flex-col items-center justify-center gap-2 border-border text-[12px] text-muted-foreground " +
                  (i % 4 !== 3 ? "border-r " : "") +
                  (i < 4 ? "border-b" : "")
                }
              >
                <Logo size={20} mono className="text-foreground" />
                {name}
              </li>
            ))}
          </ul>
        </div>
      </div>
    </Section>
  )
}
