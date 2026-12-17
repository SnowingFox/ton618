import type { Metadata } from "next"
import Link from "next/link"
import { ArrowRight } from "lucide-react"

import { Cta } from "@/components/site/cta"
import { FEATURE_SECTIONS, type FeatureSection } from "@/components/site/feature-sections"
import { FeatureMock, Stage } from "@/components/site/feature-mocks"
import { Container, Rule, SectionHeader, TextLink } from "@/components/site/primitives"
import { HeroActions } from "@/components/site/session-cta"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { StarfieldBackdrop } from "@/components/site/starfield-backdrop"
import { SteerGrid } from "@/components/site/steer-anywhere"
import { FEATURES, FEATURE_PAGES, docs } from "@/lib/site"

export const metadata: Metadata = {
  title: "Features",
  description:
    "Threads and plan mode, subagents, Captains and crew, the Fleet board, native issues, stacked PRs, cloud and SSH machines, an embedded browser, models, connectors, the galaxia CLI, and the desktop and phone apps.",
}

export default function FeaturesPage() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <header className="relative overflow-hidden">
          <StarfieldBackdrop />
          <Container className="relative pt-20 sm:pt-28">
            <p className="mb-7 font-mono text-[12px] tracking-[0.06em] text-foreground uppercase">
              Features
            </p>
            <div className="grid gap-6 lg:grid-cols-12 lg:gap-x-6">
              <h1 className="text-[44px] leading-[1.02] font-[550] tracking-[-0.045em] text-balance sm:text-[60px] lg:col-span-7 lg:text-[68px]">
                One workbench for every agent you run.
              </h1>
              <p className="max-w-[44ch] text-[18px] leading-[30px] text-pretty lg:col-span-4 lg:col-start-9 lg:pt-3">
                <span className="font-medium text-foreground">Twelve parts that work together.</span>{" "}
                <span className="text-muted-foreground">
                  Plan and steer a thread, hand a goal to a Captain, run it on
                  any machine, and ship it as a stacked PR.
                </span>
              </p>
            </div>
            <HeroActions className="mt-9" />

            <ul className="mt-16 grid gap-3 sm:grid-cols-3 xl:gap-5">
              {FEATURE_PAGES.map((p) => (
                <li key={p.slug}>
                  <Link
                    href={`/features/${p.slug}`}
                    className="group flex h-full flex-col rounded-[20px] border border-border bg-background/70 p-5 backdrop-blur transition-colors hover:border-border-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                  >
                    <span className="flex items-center justify-between text-[16px] font-medium">
                      {p.label}
                      <ArrowRight
                        aria-hidden
                        className="size-4 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-foreground"
                      />
                    </span>
                    <span className="mt-1 text-[13.5px] text-muted-foreground">{p.blurb}</span>
                  </Link>
                </li>
              ))}
            </ul>

            <nav aria-label="Features on this page" className="mt-8">
              <ul className="flex flex-wrap gap-2">
                {FEATURES.map((f) => (
                  <li key={f.id}>
                    <a
                      href={`#${f.id}`}
                      className="inline-flex h-8 items-center rounded-full px-3.5 text-[13.5px] text-muted-foreground ring-1 ring-border ring-inset transition-colors hover:text-foreground hover:ring-border-2"
                    >
                      {f.label}
                    </a>
                  </li>
                ))}
              </ul>
            </nav>
          </Container>
        </header>

        {FEATURE_SECTIONS.map((s, i) => (
          <FeatureBlock key={s.id} section={s} index={i} />
        ))}

        <section aria-labelledby="steer-title" className="mt-24 sm:mt-32">
          <Container>
            <Rule className="mb-6" />
            <SectionHeader
              id="steer-title"
              eyebrow="Steer from anywhere"
              title="Reach the fleet from wherever you are."
              lead="A message to a Captain reaches the same thread whether it came from the app, a chat, an issue or a shell."
            />
            <SteerGrid className="mt-10" />
          </Container>
        </section>

        <Cta />
      </main>
      <SiteFooter />
    </>
  )
}

function FeatureBlock({ section: s, index }: { section: FeatureSection; index: number }) {
  const label = FEATURES.find((f) => f.id === s.id)?.label ?? s.id
  const page = FEATURE_PAGES.find((p) => p.slug === s.page)
  return (
    <section id={s.id} aria-labelledby={`${s.id}-title`} className="mt-24 scroll-mt-20 sm:mt-32">
      <Container>
        <Rule className="mb-6" />
        <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-8">
          <p className="col-span-2 mb-4 flex items-center gap-3 text-[13px] font-medium text-muted-foreground">
            <span className="font-mono text-[12px] text-faint tabular-nums">
              {String(index + 1).padStart(2, "0")}
            </span>
            {label}
          </p>
          <h2
            id={`${s.id}-title`}
            className="col-start-1 max-w-[760px] text-[30px] leading-[1.08] font-[600] tracking-[-0.035em] text-balance sm:text-[44px]"
          >
            {s.title}
          </h2>
          <div className="col-start-2 hidden items-end gap-6 self-end pb-2 lg:flex">
            {page ? <TextLink href={`/features/${page.slug}`}>More on {page.label}</TextLink> : null}
            <TextLink href={docs(s.docs)} className="text-muted-foreground hover:text-foreground">
              Docs
            </TextLink>
          </div>
          <p className="col-span-2 mt-5 max-w-[62ch] text-[16px] leading-7 text-pretty text-muted-foreground">
            {s.body}
          </p>
        </div>

        <Stage className="mt-10 min-h-[320px]">
          <FeatureMock id={s.id} />
        </Stage>

        <ul className="mt-8 grid gap-x-8 gap-y-6 sm:grid-cols-3">
          {s.points.map((p) => (
            <li key={p.title} className="border-t border-border pt-4">
              <h3 className="text-[15px] font-medium">{p.title}</h3>
              <p className="mt-1.5 text-[14px] leading-[1.6] text-pretty text-muted-foreground">{p.body}</p>
            </li>
          ))}
        </ul>

        <div className="mt-6 flex flex-wrap items-center gap-x-6 gap-y-3 lg:hidden">
          {page ? <TextLink href={`/features/${page.slug}`}>More on {page.label}</TextLink> : null}
          <TextLink href={docs(s.docs)}>Docs</TextLink>
        </div>
        {s.useCases.length ? (
          <p className="mt-6 text-[13.5px] text-muted-foreground">
            <span className="text-faint">Good for: </span>
            {s.useCases.join(" · ")}
          </p>
        ) : null}
      </Container>
    </section>
  )
}
