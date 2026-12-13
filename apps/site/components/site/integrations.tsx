import { MessageSquare, Plug } from "lucide-react"
import { GitHubLogo } from "@ton618/ui/icons/logos"

import { Section, SectionHeader } from "@/components/site/primitives"
import { docs } from "@/lib/site"

const ITEMS = [
  {
    icon: <GitHubLogo size={20} />,
    title: "GitHub",
    body: "Mention @ton618 on an issue or PR and the work lands in a Captain's thread. Runs through a GitHub App or your local gh login. Import issues and open stacked PRs.",
    href: docs("integrations/github"),
  },
  {
    icon: <MessageSquare aria-hidden className="size-5" />,
    title: "Lark / Feishu",
    body: "DMs, group mentions and thread replies reach a Captain over a long connection. Its replies go back to the same chat.",
    href: docs("integrations/lark"),
  },
  {
    icon: <Plug aria-hidden className="size-5" />,
    title: "MCP",
    body: "Add MCP servers once, or import the ones on your machine. They're passed to Claude Code and OpenCode on every turn.",
    href: docs("integrations/mcp"),
  },
] as const

export function Integrations() {
  return (
    <Section id="integrations">
      <SectionHeader
        eyebrow="Integrations"
        title="Work arrives where your team already talks."
        muted="Replies go back the same way."
      />
      <div className="mt-12 grid gap-4 md:grid-cols-3">
        {ITEMS.map((item) => (
          <a
            key={item.title}
            href={item.href}
            className="group flex flex-col rounded-2xl border border-border bg-card p-7 transition-colors hover:border-border-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          >
            <span className="grid size-11 place-items-center rounded-xl border border-border bg-surface text-foreground">
              {item.icon}
            </span>
            <h3 className="mt-6 text-[18px] font-[500] tracking-[-0.01em]">
              {item.title}
            </h3>
            <p className="mt-2 text-[14.5px] leading-[1.6] text-muted-foreground">
              {item.body}
            </p>
            <span className="mt-6 text-[14px] text-foreground underline-offset-4 group-hover:underline">
              Read the guide
            </span>
          </a>
        ))}
      </div>
    </Section>
  )
}
