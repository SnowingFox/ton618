import type { Metadata } from "next"

import { FEATURE_SECTIONS, type FeatureSection } from "@/components/site/feature-sections"
import { FeatureMock, Stage } from "@/components/site/feature-mocks"
import { HeroLabel, PageHero } from "@/components/site/page-hero"
import { JumpLinks, PageLinks } from "@/components/site/page-links"
import { Section, SectionHeader, TextLink } from "@/components/site/primitives"
import { ProductWindow } from "@/components/site/product-window"
import { HeroActions } from "@/components/site/session-cta"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { SteerGrid } from "@/components/site/steer-anywhere"
import { FEATURES, FEATURE_PAGES, docs } from "@/lib/site"

export const metadata: Metadata = {
  title: "Features",
  description:
    "Threads and plan mode, subagents, captains and crew, the Fleet board, native issues, stacked PRs, your own computers and Cloud sandboxes, an embedded browser, models, connectors, the ton CLI, and the desktop and phone apps.",
}

export default function FeaturesPage() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <PageHero
          label={<HeroLabel name="Features" />}
          title="One workbench for every agent you run."
          strong="Twelve parts that work together."
          rest="Plan and steer a thread, hand a goal to a captain, run it on your computer or in Cloud, and ship it as a stacked PR."
          actions={<HeroActions />}
        >
          <JumpLinks label="Features on this page" parts={FEATURES} />
        </PageHero>

        {FEATURE_SECTIONS.map((s) => <FeatureBlock key={s.id} section={s} />)}

        <Section aria-labelledby="steer-title">
          <SectionHeader
            id="steer-title"
            eyebrow="Steer from anywhere"
            title="Reach the fleet from wherever you are."
            lead="Send a message from the app, a Lark chat, your phone or a shell."
          />
          <SteerGrid className="mt-10 sm:mt-14" />
        </Section>

        <Section aria-labelledby="more-title">
          <h2 id="more-title" className="mb-6 text-[13px] leading-5 text-muted-foreground">Read more</h2>
          <PageLinks pages={FEATURE_PAGES.map((p) => ({ href: `/features/${p.slug}`, label: p.label, blurb: p.blurb }))} />
        </Section>
      </main>
      <SiteFooter />
    </>
  )
}

function FeatureBlock({ section: s }: { section: FeatureSection }) {
  const label = FEATURES.find((f) => f.id === s.id)?.label ?? s.id
  const page = FEATURE_PAGES.find((p) => p.slug === s.page)
  return (
    <Section id={s.id} aria-labelledby={`${s.id}-title`}>
      <SectionHeader id={`${s.id}-title`} eyebrow={label} title={s.title} lead={s.body} link={page ? { href: `/features/${page.slug}`, label: page.label } : { href: docs(s.docs), label: "Docs" }} />
      {s.window ? (
        <ProductWindow name={s.window} className="mt-10 sm:mt-14" />
      ) : (
        <Stage className="mt-10 min-h-[320px] sm:mt-14 sm:min-h-[400px]">
          <FeatureMock id={s.id} />
        </Stage>
      )}
      <ul className="mt-8 grid gap-x-6 gap-y-6 sm:grid-cols-3">
        {s.points.map((p) => (
          <li key={p.title} className="border-t border-border pt-4">
            <h3 className="text-[15px] leading-6 font-medium">{p.title}</h3>
            <p className="mt-0.5 text-[14px] leading-[22px] text-pretty text-muted-foreground">{p.body}</p>
          </li>
        ))}
      </ul>
      {page ? <TextLink href={docs(s.docs)} className="mt-6">Docs</TextLink> : null}
    </Section>
  )
}
