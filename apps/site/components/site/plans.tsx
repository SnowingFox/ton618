"use client"

import { Check } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Section, SectionHeader } from "@/components/site/primitives"
import { useWebHref } from "@/components/site/session-cta"
import { REPO_URL, docs } from "@/lib/site"

/**
 * Two ways to run it, with no invented prices: the MIT server on your own
 * hardware, or the hosted server on this domain with Cloud sandboxes and your own devices.
 */
export function Plans() {
  const webHref = useWebHref()
  const plans = [
    {
      name: "Self-host",
      price: "Free",
      unit: "MIT licensed",
      lede: "The whole stack on your hardware.",
      cta: { label: "Self-hosting guide", href: docs("get-started/self-host"), primary: false },
      groups: [
        {
          label: "Included",
          items: [
            "Go server, daemon, desktop and web apps, CLI",
            "Your PostgreSQL, your credentials",
            "Cloud sandboxes on a provider you choose",
            "One owner with no sign-in, or accounts for a team",
          ],
        },
      ],
    },
    {
      name: "Hosted",
      price: "Free",
      unit: "Free plan, in the browser",
      lede: "Our server, with Cloud sandboxes or your computers.",
      cta: { label: "Continue in web", href: webHref, primary: true },
      groups: [
        {
          label: "Included",
          items: [
            "Threads, captains, issues and PRs in any browser",
            "Cloud sandboxes, your own computers and SSH hosts",
            "Your subscriptions and API keys, and some Official models free each month",
            "Lark and Feishu connectors",
          ],
        },
      ],
    },
  ] as const

  return (
    <Section id="plans" aria-labelledby="plans-title">
      <SectionHeader
        id="plans-title"
        eyebrow="Ways to run it"
        title="Free to self-host. Or start in the browser."
        link={{ href: docs("account/billing"), label: "About billing" }}
      />
      <div className="mt-10 flex flex-col gap-2 border-b border-border pb-4 sm:flex-row sm:items-end sm:justify-between">
        <p className="text-[15px] leading-6 font-medium">Same app, same CLI, either way</p>
        <p className="text-[13px] leading-5 text-muted-foreground">
          Your own subscriptions and API keys are billed by their providers.
        </p>
      </div>
      <div className="grid gap-3 pt-4 md:grid-cols-2 xl:gap-5">
        {plans.map((p) => (
          <article
            key={p.name}
            aria-label={`${p.name} plan`}
            className="flex flex-col rounded-[24px] border border-border p-6 sm:p-7"
          >
            <header className="border-b border-border pb-6">
              <h3 className="text-[18px] font-medium">{p.name}</h3>
              <p className="mt-3 flex items-baseline gap-2">
                <span className="text-[34px] leading-none font-[550] tracking-[-0.03em]">{p.price}</span>
                <span className="text-[13px] text-muted-foreground">{p.unit}</span>
              </p>
              <p className="mt-3 text-[14.5px] text-muted-foreground">{p.lede}</p>
              <Button
                size="pill"
                variant={p.cta.primary ? "default" : "outline"}
                nativeButton={false}
                render={<a href={p.cta.href} />}
                className={
                  "mt-6 h-10 w-full text-[14px] " +
                  (p.cta.primary ? "" : "border-border-2 bg-transparent dark:bg-transparent")
                }
              >
                {p.cta.label}
              </Button>
            </header>
            {p.groups.map((g) => (
              <div key={g.label} className="pt-5">
                <p className="border-b border-border pb-2 text-[12px] text-muted-foreground">{g.label}</p>
                <ul className="mt-3 flex flex-col gap-2.5">
                  {g.items.map((item) => (
                    <li key={item} className="flex items-start gap-2 text-[14px] leading-5">
                      <Check aria-hidden className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                      {item}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </article>
        ))}
      </div>
      <p className="mt-4 text-[13px] text-faint">
        Source on{" "}
        <a href={REPO_URL} className="underline underline-offset-4 hover:text-foreground">
          GitHub
        </a>
        .
      </p>
    </Section>
  )
}
