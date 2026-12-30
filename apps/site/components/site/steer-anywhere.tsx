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
 * Two columns: a plate with the mock on top, a title and one or two lines under it.
 */
export function SteerGrid({
  cards = STEER_CARDS,
  className,
}: {
  cards?: SteerCard[]
  className?: string
}) {
  return (
    <ul className={cn("grid gap-x-6 gap-y-10 md:grid-cols-2", className)}>
      {cards.map((c) => (
        <li key={c.id} className="min-w-0">
          <a
            href={c.href}
            className="group flex h-full flex-col rounded-[20px] focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-4 focus-visible:ring-offset-background focus-visible:outline-none md:rounded-[28px]"
          >
            <div
              aria-hidden
              className="flex h-[280px] items-center justify-center overflow-hidden rounded-[20px] bg-[image:var(--plate)] px-5 ring-1 ring-border ring-inset sm:h-[320px] md:rounded-[28px]"
            >
              <Stage id={c.id} />
            </div>
            <div className="flex flex-1 flex-col pt-4">
              <h3 className="text-[15px] leading-6 font-medium">{c.title}</h3>
              <p className="mt-0.5 max-w-[52ch] text-[14px] leading-[22px] text-pretty text-muted-foreground">
                {c.body}
              </p>
            </div>
          </a>
        </li>
      ))}
    </ul>
  )
}
