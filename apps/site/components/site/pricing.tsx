import { Check } from "lucide-react"
import { cn } from "cn"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Container, SectionHeader } from "@/components/site/primitives"
import { GITHUB_URL, RELEASES_URL } from "@/lib/site"

const PLANS = [
  {
    name: "Open source",
    blurb: "Everything, on machines you run.",
    price: "$0",
    period: "forever",
    cta: { label: "Download", href: RELEASES_URL },
    featured: true,
    items: [
      "Unlimited threads, Captains and crew",
      "Claude Code, Codex and OpenCode",
      "Local, SSH devbox and Docker targets",
      "Your subscriptions, keys and gateways",
      "Desktop, web and the ton CLI",
      "MIT licensed",
    ],
  },
  {
    name: "Team server",
    blurb: "One shared control plane for a team.",
    price: "Self-hosted",
    period: "on your infra",
    cta: { label: "Read the setup guide", href: GITHUB_URL },
    featured: false,
    items: [
      "Everything in open source",
      "One fleet board across every machine",
      "Edge daemons bridge each laptop in",
      "Docker image with Postgres",
      "Usage and cost by model",
    ],
  },
  {
    name: "Cloud machines",
    blurb: "Managed devboxes with agents preinstalled.",
    price: "Coming soon",
    period: "",
    cta: { label: "Follow on GitHub", href: GITHUB_URL },
    featured: false,
    soon: true,
    items: [
      "Provisioned machines per thread",
      "Claude Code and a base env ready",
      "Scheduling across machines",
    ],
  },
] as const

export function Pricing() {
  return (
    <section id="pricing" className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Pricing"
          title="Free on your own machines. Always."
          lead="TON 618 is open source. You pay your model providers directly and keep every limit you already have."
        />

        <div className="mt-12 grid gap-3 lg:grid-cols-3">
          {PLANS.map((plan) => (
            <div
              key={plan.name}
              className={cn(
                "flex flex-col rounded-[28px] p-7 sm:p-8",
                plan.featured
                  ? "bg-foreground text-background"
                  : "bg-card text-foreground"
              )}
            >
              <div className="flex items-center gap-2">
                <h3 className="text-[15px] font-semibold tracking-[0.06em] uppercase">
                  {plan.name}
                </h3>
                {"soon" in plan && plan.soon ? (
                  <Badge variant="outline" className="border-border-2 text-muted-foreground">
                    Soon
                  </Badge>
                ) : null}
              </div>
              <p
                className={cn(
                  "mt-1.5 min-h-[48px] text-[15px]",
                  plan.featured ? "text-background/65" : "text-muted-foreground"
                )}
              >
                {plan.blurb}
              </p>
              <p className="mt-8 flex items-baseline gap-2">
                <span className="text-[40px] leading-none font-[520] tracking-[-0.03em]">
                  {plan.price}
                </span>
                {plan.period ? (
                  <span
                    className={cn(
                      "text-[14px]",
                      plan.featured ? "text-background/60" : "text-faint"
                    )}
                  >
                    {plan.period}
                  </span>
                ) : null}
              </p>

              <ul className="mt-8 flex flex-col gap-3 text-[15px]">
                {plan.items.map((item) => (
                  <li key={item} className="flex gap-2.5">
                    <Check
                      className={cn(
                        "mt-0.5 size-4 shrink-0",
                        plan.featured ? "text-background/70" : "text-faint"
                      )}
                    />
                    {item}
                  </li>
                ))}
              </ul>

              <Button
                size="pill"
                variant={plan.featured ? "default" : "outline"}
                nativeButton={false}
                render={<a href={plan.cta.href} />}
                className={cn(
                  "mt-10 w-full",
                  plan.featured
                    ? "bg-background text-foreground hover:bg-background/85"
                    : "border-border-2 bg-transparent dark:bg-transparent"
                )}
              >
                {plan.cta.label}
              </Button>
            </div>
          ))}
        </div>
      </Container>
    </section>
  )
}
