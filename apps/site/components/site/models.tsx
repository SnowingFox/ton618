import { KeyRound, Network, Plug } from "lucide-react"
import {
  AnthropicLogo,
  DeepSeekLogo,
  GeminiLogo,
  KimiLogo,
  MagpieLogo,
  MinimaxLogo,
  MistralLogo,
  OpenAILogo,
  OpenRouterLogo,
  QwenLogo,
  XaiLogo,
  ZaiLogo,
} from "@ton618/ui/icons/logos"

import { Container, Inset, SectionHeader } from "@/components/site/primitives"

const PROVIDERS = [
  { name: "Anthropic", Logo: AnthropicLogo },
  { name: "OpenAI", Logo: OpenAILogo },
  { name: "Google", Logo: GeminiLogo },
  { name: "xAI", Logo: XaiLogo },
  { name: "DeepSeek", Logo: DeepSeekLogo },
  { name: "Qwen", Logo: QwenLogo },
  { name: "Kimi", Logo: KimiLogo },
  { name: "Z.ai", Logo: ZaiLogo },
  { name: "MiniMax", Logo: MinimaxLogo },
  { name: "Mistral", Logo: MistralLogo },
  { name: "OpenRouter", Logo: OpenRouterLogo },
  { name: "Magpie", Logo: MagpieLogo },
] as const

export function Models() {
  return (
    <section id="models" className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Bring your own models"
          title="Your subscriptions, your keys, no markup."
          lead="TON 618 finds the Claude, Codex and OpenCode logins already on your machine and routes through them. Add API keys or a gateway for everything else."
        />

        <div className="mt-12 grid gap-3 lg:grid-cols-3">
          <ModelCard
            icon={<Plug className="size-4" />}
            title="Subscriptions"
            body="Signed-in Claude Code, Codex and OpenCode CLIs are picked up automatically, quotas included."
          />
          <ModelCard
            icon={<KeyRound className="size-4" />}
            title="API keys"
            body="Anthropic- or OpenAI-compatible keys and base URLs. Each one is probed before you save it."
          />
          <ModelCard
            icon={<Network className="size-4" />}
            title="Gateways"
            body="Point at OpenRouter or a local Magpie gateway and pick from every model it serves."
          />
        </div>

        <Inset className="mt-3 grid grid-cols-3 gap-px overflow-hidden rounded-[28px] bg-border sm:grid-cols-4 lg:grid-cols-6">
          {PROVIDERS.map(({ name, Logo }) => (
            <div
              key={name}
              className="flex h-24 flex-col items-center justify-center gap-2.5 bg-card text-[13px] text-muted-foreground"
            >
              <Logo size={22} mono className="text-foreground/85" />
              {name}
            </div>
          ))}
        </Inset>
      </Container>
    </section>
  )
}

function ModelCard({
  icon,
  title,
  body,
}: {
  icon: React.ReactNode
  title: string
  body: string
}) {
  return (
    <div className="rounded-[28px] bg-card p-7">
      <span className="grid size-9 place-items-center rounded-xl bg-surface-2 text-muted-foreground">
        {icon}
      </span>
      <h3 className="mt-6 text-[20px] font-[500] tracking-[-0.01em]">{title}</h3>
      <p className="mt-2 text-[15px] leading-[1.6] text-muted-foreground">
        {body}
      </p>
    </div>
  )
}
