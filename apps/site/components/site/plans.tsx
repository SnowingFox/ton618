import { BILLING_PLANS } from "@ton618/core/protocol"

import { Button } from "@/components/ui/button"
import { planPrice, planRows } from "@/lib/plan-rows"
import { docs } from "@/lib/site"
import { Section, SectionHeader } from "./primitives"
import { AppLink } from "./session-cta"

const CARD = "flex rounded-[20px] border border-border bg-card"
const OUTLINE = "border-border-2 bg-transparent dark:bg-transparent"

/** The plans of Settings → Billing. Payments aren't open, so only Free has a button that does something. */
export function Plans() {
  return (
    <Section id="plans" aria-labelledby="plans-title">
      <SectionHeader
        id="plans-title"
        eyebrow="Plans"
        title="Start free."
        lead="Payments aren't open yet, so the paid plans can't be bought today. Your own computers, subscriptions and API keys cost nothing here."
        link={{ href: docs("account/billing"), label: "How billing works" }}
      />
      <ul className="mt-10 grid gap-3 sm:mt-12 sm:grid-cols-2 lg:grid-cols-4">
        {BILLING_PLANS.map((plan) => (
          <li key={plan.id} className={`${CARD} flex-col p-5`}>
            <h3 className="text-[15px] leading-6 font-medium">{plan.name}</h3>
            <p className="mt-3 flex items-baseline gap-1.5 tabular-nums">
              <span className="text-[32px] leading-none font-[500] tracking-[-0.035em]">{planPrice(plan)}</span>
              <span className="text-[13px] text-muted-foreground">/ month</span>
            </p>
            {plan.monthlyPriceMicros === 0 ? (
              <Button size="pill" nativeButton={false} render={<AppLink to="/new" />} className="mt-5 h-9 w-full text-[14px]">Start free</Button>
            ) : (
              <p className="mt-5 flex h-9 items-center justify-center rounded-full bg-secondary text-[14px] text-muted-foreground">Not available yet</p>
            )}
            <dl className="mt-5 flex flex-col gap-2.5 border-t border-border pt-5 text-[13px] leading-5">
              {planRows(plan).map((row) => (
                <div key={row.label} className="flex justify-between gap-3">
                  <dt className="text-muted-foreground">{row.label}</dt>
                  <dd className="text-right tabular-nums">{row.value}</dd>
                </div>
              ))}
            </dl>
          </li>
        ))}
      </ul>
      <div className="mt-3 grid gap-3 lg:grid-cols-2">
        <WideCard title="Enterprise" body="Limits and a price for your company.">
          <Button size="pill" variant="outline" nativeButton={false} render={<AppLink to="/settings/billing" />} className={`h-9 text-[14px] ${OUTLINE}`}>Contact us</Button>
        </WideCard>
        <WideCard title="Self-host" body="The whole stack on your hardware, free, MIT licensed.">
          <Button size="pill" variant="outline" nativeButton={false} render={<a href={docs("get-started/self-host")} />} className={`h-9 text-[14px] ${OUTLINE}`}>Read the guide</Button>
        </WideCard>
      </div>
      <p className="mt-4 max-w-[110ch] text-[13px] leading-5 text-pretty text-muted-foreground">
        “Largest sandbox” is the limit of a plan; not every size is on offer yet. The contact form is in Settings → Billing, after you sign in.
      </p>
    </Section>
  )
}

function WideCard({ title, body, children }: { title: string; body: string; children: React.ReactNode }) {
  return (
    <div className={`${CARD} flex-wrap items-center justify-between gap-x-6 gap-y-4 p-5`}>
      <div className="min-w-0">
        <h3 className="text-[15px] leading-6 font-medium">{title}</h3>
        <p className="text-[13.5px] leading-5 text-muted-foreground">{body}</p>
      </div>
      {children}
    </div>
  )
}
