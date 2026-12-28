import { cn } from "cn"

import {
  MiniGitHubComment,
  MiniLarkChat,
  MiniPhone,
  MiniTerminal,
} from "@/components/site/mini-ui"
import { docs } from "@/lib/site"

export type SteerCard = {
  id: "lark" | "github" | "phone" | "cli"
  title: string
  body: string
  href: string
}

/** Every place work can come in from, each with a framed mock of that surface. */
export const STEER_CARDS: SteerCard[] = [
  {
    id: "lark",
    title: "From Lark",
    body: "Add a bot under Captains → Connectors. Message it in a direct chat or @-mention it in a group, and it answers there.",
    href: docs("integrations/lark"),
  },
  {
    id: "github",
    title: "From GitHub",
    body: "On a server you run for yourself, mention @ton618 on an issue or a pull request and an agent picks it up.",
    href: docs("integrations/github"),
  },
  {
    id: "phone",
    title: "From your phone",
    body: "The web app fits a phone. Read a thread, answer a question or approve a plan away from your desk.",
    href: docs("get-started/install"),
  },
  {
    id: "cli",
    title: "From a terminal",
    body: "ton threads steer, send and create work from any shell, script or another agent.",
    href: docs("cli/threads"),
  },
]

function Stage({ id }: { id: SteerCard["id"] }) {
  switch (id) {
    case "lark":
      return <MiniLarkChat className="w-full max-w-[380px]" />
    case "github":
      return <MiniGitHubComment className="w-full max-w-[380px]" />
    case "phone":
      return <MiniPhone className="translate-y-10" />
    case "cli":
      return (
        <MiniTerminal
          className="w-full max-w-[400px]"
          lines={[
            { cmd: "ton threads steer TH-41 \"skip e2e\"" },
            { out: "Steered active turn on thread 3f2a91c7.", dim: true },
            { cmd: "ton issues list --status needs_you" },
            { out: "TON-31  needs_you  high  Pick A or B" },
          ]}
        />
      )
  }
}

/**
 * Framed cards in two columns: a soft stage with the mock on top, a bold
 * title and one or two lines under it.
 */
export function SteerGrid({
  cards = STEER_CARDS,
  className,
}: {
  cards?: SteerCard[]
  className?: string
}) {
  return (
    <ul className={cn("grid gap-3 md:grid-cols-2 xl:gap-5", className)}>
      {cards.map((c) => (
        <li key={c.id} className="min-w-0">
          <a
            href={c.href}
            className="group flex h-full flex-col overflow-hidden rounded-[24px] border border-border bg-background transition-colors hover:border-border-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none dark:bg-card"
          >
            <div
              aria-hidden
              className="flex h-[280px] items-center justify-center overflow-hidden bg-surface px-6 sm:h-[300px] dark:bg-background/50"
            >
              <Stage id={c.id} />
            </div>
            <div className="flex flex-1 flex-col border-t border-border p-6 sm:p-7">
              <h3 className="text-[21px] leading-tight font-[550] tracking-[-0.02em]">{c.title}</h3>
              <p className="mt-2 max-w-[46ch] text-[14.5px] leading-[1.6] text-pretty text-muted-foreground">
                {c.body}
              </p>
            </div>
          </a>
        </li>
      ))}
    </ul>
  )
}
