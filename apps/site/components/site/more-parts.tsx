import Link from "next/link"
import { CircleDot, KeyRound, MonitorSmartphone, SquareTerminal } from "lucide-react"

import { Section, SectionHeader } from "./primitives"

const PARTS = [
  { id: "models", icon: KeyRound, title: "Models", body: "Your subscriptions, your own API keys or our Official models, chosen per thread." },
  { id: "issues", icon: CircleDot, title: "Issues and pull requests", body: "A tracker that agents keep up to date, and pull requests that stack." },
  { id: "cli", icon: SquareTerminal, title: "ton CLI", body: "The same work from a shell, for your scripts and for the agents themselves." },
  { id: "apps", icon: MonitorSmartphone, title: "Desktop and phone", body: "An app for macOS and Linux, and the web app in any browser." },
]

export function MoreParts() {
  return (
    <Section id="features" aria-labelledby="features-title">
      <SectionHeader id="features-title" eyebrow="Features" title="And the parts around it." link={{ href: "/features", label: "All features" }} />
      <ul className="mt-10 grid gap-x-6 gap-y-8 sm:mt-12 sm:grid-cols-2 lg:grid-cols-4">
        {PARTS.map(({ id, icon: Icon, title, body }) => (
          <li key={id} className="border-t border-border pt-5">
            <Icon aria-hidden strokeWidth={1.75} className="size-[18px]" />
            <h3 className="mt-5 text-[15px] leading-6 font-medium">
              <Link href={`/features#${id}`} className="hover:underline hover:underline-offset-4">{title}</Link>
            </h3>
            <p className="mt-0.5 text-[14px] leading-[22px] text-pretty text-muted-foreground">{body}</p>
          </li>
        ))}
      </ul>
    </Section>
  )
}
